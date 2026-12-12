package asakatest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
)

// ContractTB is the reporting surface used by CheckContract. A *testing.T also runs named subtests.
type ContractTB interface {
	Helper()
	Errorf(string, ...any)
	Fatalf(string, ...any)
	Logf(string, ...any)
}

type ContractOption func(*contractOptions)
type contractOptions struct {
	writes  bool
	role    string
	prepare func(*http.Request)
}

// ContractAs applies the identity to every request. The role labels failures and subtests only.
func ContractAs(role string, prepare func(*http.Request)) ContractOption {
	return func(o *contractOptions) { o.role, o.prepare = role, prepare }
}

// ContractWrites opts into update requests that test read-only fields on sample records.
func ContractWrites() ContractOption {
	return func(o *contractOptions) { o.writes = true }
}

type contractField struct {
	Name, Type, Selector         string
	Required, Editable, Multiple bool
	NotEditable                  bool               `json:"not_editable"`
	VisibleWhen                  []*asaka.Condition `json:"visible_when"`
	RequiredWhen                 *asaka.Condition   `json:"required_when"`
	DisabledWhen                 *asaka.Condition   `json:"disabled_when"`
	Options                      []string
	Min, Max                     *int64
}
type contractRoute struct {
	Name, Path, Kind, Resource string
	ExpectStatus               int `json:"expect_status"`
	FieldValidation            []struct {
		Field, Status string
		Cases         json.RawMessage
	} `json:"field_validation"`
	Form *struct {
		Fields      []contractField
		Unsupported []struct{ Field, Reason string }
	} `json:"asaka_form"`
}

// CheckContract checks definitions, invalid create/edit/page requests, role-filtered
// page props and record history. Without ContractWrites it sends only form
// submissions that are invalid under the contract and never writes. ContractWrites opts into
// saving sample records to check that not_editable values remain unchanged.
// serve runs one request against the app that mounts the panel.
func CheckContract(t ContractTB, panel *asaka.Panel, serve func(*http.Request) *httptest.ResponseRecorder, opts ...ContractOption) {
	t.Helper()
	o := contractOptions{role: "default"}
	for _, opt := range opts {
		opt(&o)
	}
	inertiaVersion := ""
	var request func(method, path string, payload map[string]any, inertia bool) *httptest.ResponseRecorder
	request = func(method, path string, payload map[string]any, inertia bool) *httptest.ResponseRecorder {
		var body bytes.Buffer
		if payload != nil {
			if err := json.NewEncoder(&body).Encode(payload); err != nil {
				t.Fatalf("contract %s: encode request: %v", o.role, err)
			}
		}
		req := httptest.NewRequest(method, path, &body)
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if inertia {
			req.Header.Set("X-Inertia", "true")
			req.Header.Set("X-Inertia-Version", inertiaVersion)
		}
		if o.prepare != nil {
			o.prepare(req)
		}
		rec := serve(req)
		// A 409 names the asset version the app expects; an Inertia client reloads, the check asks again.
		if v := rec.Header().Get("X-Inertia-Version"); inertia && rec.Code == http.StatusConflict && v != inertiaVersion {
			inertiaVersion = v
			return request(method, path, payload, inertia)
		}
		return rec
	}
	rec := request(http.MethodGet, panel.Prefix+"/_contract/manifest.json", nil, false)
	if rec.Code == http.StatusNotFound {
		t.Fatalf("contract %s manifest: HTTP 404; call panel.WithContract(asaka.ContractConfig{Enabled: true}) before mounting (production also needs AllowInProduction)", o.role)
		return
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("contract %s manifest: expected HTTP 200, got %d", o.role, rec.Code)
		return
	}
	var manifest struct {
		Version string
		Routes  []contractRoute
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil || manifest.Version != "1" {
		t.Fatalf("contract %s manifest: invalid version 1 JSON: %v", o.role, err)
		return
	}
	run := func(name string, check func(ContractTB)) {
		if runner, ok := t.(interface {
			Run(string, func(*testing.T)) bool
		}); ok {
			runner.Run(o.role+"/"+name, func(st *testing.T) { check(st) })
		} else {
			check(t)
		}
	}
	for _, route := range manifest.Routes {
		if route.Kind == "form_scenario" {
			continue
		}
		run(route.Name+"/definition", func(t ContractTB) {
			if route.Form != nil {
				for _, u := range route.Form.Unsupported {
					switch u.Reason {
					case "unknown_condition_op", "condition_unavailable", "duplicate_wizard_key", "duplicate_tabs_key":
						t.Errorf("%s route %s field %s: %s", o.role, route.Name, u.Field, u.Reason)
					default:
						t.Logf("%s route %s field %s: coverage gap: %s", o.role, route.Name, u.Field, u.Reason)
					}
				}
			}
			for _, f := range route.FieldValidation {
				if f.Status == "FAIL" {
					t.Errorf("%s route %s field %s: field_validation FAIL cases=%s", o.role, route.Name, f.Field, f.Cases)
				}
			}
		})
		if route.Kind == "resource_create" || ((route.Kind == "resource_edit" || route.Kind == "page") && route.Form != nil) {
			run(route.Name+"/server", func(t ContractTB) { contractInvalidRequests(t, o.role, route, request) })
		}
		if route.Kind == "resource_edit" && route.Form != nil && o.writes {
			run(route.Name+"/readonly", func(t ContractTB) { contractReadOnly(t, o.role, route, request) })
		}
		if (route.Form != nil && (route.Kind == "resource_create" || route.Kind == "resource_edit" || route.Kind == "page")) || route.Kind == "resource_view" {
			run(route.Name+"/hidden", func(t ContractTB) {
				var own []asaka.Field
				for _, res := range panel.Resources {
					if res.Slug == route.Resource {
						own = res.EffectiveFields()
					}
				}
				if route.Kind == "page" {
					for _, page := range panel.Pages {
						if "page-"+page.Slug == route.Name {
							own = (&asaka.Resource{FormSchema: page.FormSchema}).EffectiveFields()
						}
					}
				}
				form := route.Form
				if route.Kind == "resource_view" {
					for _, kind := range []string{"resource_edit", "resource_create"} {
						for _, candidate := range manifest.Routes {
							if candidate.Resource == route.Resource && candidate.Kind == kind && candidate.Form != nil {
								form = candidate.Form
								break
							}
						}
						if form != nil {
							break
						}
					}
				}
				if form == nil {
					t.Logf("%s route %s field <props>: coverage gap: no create or edit contract for resource %s", o.role, route.Name, route.Resource)
					return
				}
				allowed := map[string]bool{}
				for _, f := range form.Fields {
					allowed[f.Name] = true
				}
				response := request(http.MethodGet, route.Path, nil, true)
				var page struct {
					Props struct {
						Resource struct {
							Fields   []asaka.Field
							Schema   []asaka.SchemaNode   `json:"form_schema"`
							Infolist []asaka.InfolistNode `json:"infolist_schema"`
						}
						Page struct {
							Schema []asaka.SchemaNode `json:"form_schema"`
						}
						Record  map[string]any
						State   map[string]any
						Initial map[string]any `json:"initial_values"`
					}
				}
				if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil {
					t.Errorf("%s route %s field <props>: expected Inertia JSON HTTP 200, got %d", o.role, route.Name, response.Code)
					return
				}
				exposed := map[string]bool{}
				var entryNames func(asaka.InfolistEntry)
				entryNames = func(entry asaka.InfolistEntry) {
					exposed[entry.Name] = true
					for _, sub := range entry.SubEntries {
						entryNames(sub)
					}
				}
				var entries func([]asaka.InfolistNode)
				entries = func(nodes []asaka.InfolistNode) {
					for _, n := range nodes {
						if n.Entry != nil {
							entryNames(*n.Entry)
						}
						entries(n.Children)
					}
				}
				entries(page.Props.Resource.Infolist)
				for _, f := range page.Props.Resource.Fields {
					exposed[f.Name] = true
				}
				for _, nodes := range [][]asaka.SchemaNode{page.Props.Resource.Schema, page.Props.Page.Schema} {
					for _, f := range (&asaka.Resource{FormSchema: nodes}).EffectiveFields() {
						exposed[f.Name] = true
					}
				}
				hidden := map[string]bool{}
				for _, f := range own {
					if f.Type == "hidden" || allowed[f.Name] {
						continue
					}
					hidden[f.Name] = true
					_, record := page.Props.Record[f.Name]
					_, state := page.Props.State[f.Name]
					_, initial := page.Props.Initial[f.Name]
					if exposed[f.Name] || record || state || initial {
						t.Errorf("%s route %s field %s: hidden name leaked in form/infolist schema or record/state; GET %s response=%s", o.role, route.Name, f.Name, route.Path, response.Body.String())
					}
				}
				if route.Kind == "resource_view" {
					run(route.Name+"/history", func(t ContractTB) { contractHistory(t, o.role, route, hidden, request) })
				}
			})
		}
	}
}

func (h *Harness) CheckContract(opts ...ContractOption) {
	h.t.Helper()
	CheckContract(h.t, h.panel, h.Serve, opts...)
}
func conditionDriver(c *asaka.Condition) string {
	if c == nil {
		return ""
	}
	return c.Field
}

func contractConditionValues(fields []contractField, c *asaka.Condition) (string, string, string, bool) {
	for _, f := range fields {
		if f.Name != c.Field {
			continue
		}
		if f.Selector == "" || f.NotEditable || f.DisabledWhen != nil || len(f.VisibleWhen) > 0 || (!f.Editable && !(f.Type == "select" && !f.Multiple)) {
			return "", "", "", false
		}
		candidates := append([]string{c.Value, "Example", "", "0", "1", "false", "true", "other"}, c.Values...)
		if f.Type == "number" {
			if n, err := strconv.ParseFloat(c.Value, 64); err == nil {
				candidates = append(candidates, fmt.Sprint(n-1), fmt.Sprint(n+1))
			}
		}
		if f.Type == "select" {
			candidates = f.Options
		}
		var yes, no string
		hasYes, hasNo := false, false
		for _, v := range candidates {
			if f.Type == "number" && v != "" {
				if _, err := strconv.ParseFloat(v, 64); err != nil {
					continue
				}
			}
			if c.Matches(map[string]any{c.Field: v}) {
				yes, hasYes = v, true
			} else {
				no, hasNo = v, true
			}
		}
		return f.Name, yes, no, hasYes && hasNo
	}
	return "", "", "", false
}

type contractRequest func(string, string, map[string]any, bool) *httptest.ResponseRecorder

func contractSubmit(route contractRoute) (string, string) {
	switch route.Kind {
	case "resource_create":
		return strings.TrimSuffix(route.Path, "/create"), http.MethodPost
	case "resource_edit":
		return strings.TrimSuffix(route.Path, "/edit"), http.MethodPut
	default:
		return route.Path, http.MethodPost
	}
}

func contractHistory(t ContractTB, role string, route contractRoute, hidden map[string]bool, request contractRequest) {
	for page := 1; ; page++ {
		path := route.Path + "/history?page=" + strconv.Itoa(page)
		response := request(http.MethodGet, path, nil, false)
		if response.Code == http.StatusNotFound {
			t.Logf("%s route %s field <history>: coverage gap: GET %s returned 404", role, route.Name, path)
			return
		}
		var result struct {
			Data    []struct{ Changes json.RawMessage }
			HasMore bool `json:"has_more"`
		}
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Data == nil {
			t.Errorf("%s route %s field <history>: expected HTTP 200 history JSON; GET %s response HTTP %d %s", role, route.Name, path, response.Code, response.Body.String())
			return
		}
		for _, entry := range result.Data {
			var changes []struct{ Column, Key string }
			if json.Unmarshal(entry.Changes, &changes) == nil {
				for _, change := range changes {
					for _, name := range []string{change.Column, change.Key} {
						if hidden[name] {
							t.Errorf("%s route %s field %s: hidden changed column leaked; GET %s response=%s", role, route.Name, name, path, response.Body.String())
						}
					}
				}
			} else {
				var keyed map[string]json.RawMessage
				if json.Unmarshal(entry.Changes, &keyed) != nil {
					t.Errorf("%s route %s field <history>: invalid changes; GET %s response=%s", role, route.Name, path, response.Body.String())
					return
				}
				for name := range keyed {
					if hidden[name] {
						t.Errorf("%s route %s field %s: hidden changed key leaked; GET %s response=%s", role, route.Name, name, path, response.Body.String())
					}
				}
			}
		}
		if !result.HasMore {
			return
		}
		if len(result.Data) == 0 || page >= 1000000 {
			t.Errorf("%s route %s field <history>: invalid history pagination at %s", role, route.Name, path)
			return
		}
	}
}

func contractReadOnly(t ContractTB, role string, route contractRoute, request contractRequest) {
	read := func() (map[string]any, string, bool) {
		response := request(http.MethodGet, route.Path, nil, true)
		var page struct {
			Props struct {
				Record  map[string]any
				Version string `json:"recordVersion"`
			}
		}
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Props.Record == nil {
			t.Errorf("%s route %s field <readonly>: expected edit record; GET %s response HTTP %d %s", role, route.Name, route.Path, response.Code, response.Body.String())
			return nil, "", false
		}
		return page.Props.Record, page.Props.Version, true
	}
	old, version, ok := read()
	if !ok {
		return
	}
	payload, before := map[string]any{}, map[string]any{}
	for _, f := range route.Form.Fields {
		value, exists := old[f.Name]
		if exists {
			payload[f.Name] = value
		}
		if !f.NotEditable {
			continue
		}
		var different any
		switch v := value.(type) {
		case string:
			different = v + "_contract"
		case float64:
			different = v + 1
			if different == v {
				different = float64(0)
				if v == 0 {
					different = float64(1)
				}
			}
		case bool:
			different = !v
		default:
			t.Logf("%s route %s field %s: coverage gap: read-only value is absent, null or non-scalar", role, route.Name, f.Name)
			continue
		}
		before[f.Name], payload[f.Name] = value, different
	}
	if len(before) == 0 {
		t.Logf("%s route %s field <readonly>: coverage gap: no read-only scalar field", role, route.Name)
		return
	}
	if version != "" {
		payload["_version"], payload["_original"] = version, old
	}
	path, method := contractSubmit(route)
	response := request(method, path, payload, false)
	accepted := response.Code >= 200 && response.Code < 300 || ((response.Code == 301 || response.Code == 302 || response.Code == 303 || response.Code == 307 || response.Code == 308) && response.Header().Get("Location") == strings.TrimSuffix(path, "/"+fmt.Sprint(old["id"])))
	if !accepted {
		for name := range before {
			t.Logf("%s route %s field %s: coverage gap: existing-record save refused; request %s %s payload=%v response HTTP %d %s", role, route.Name, name, method, path, payload, response.Code, response.Body.String())
		}
		return
	}
	after, _, ok := read()
	if !ok {
		return
	}
	for name, value := range before {
		current, exists := after[name]
		if !exists || !reflect.DeepEqual(value, current) {
			t.Errorf("%s route %s field %s: read-only value changed from %v to %v (present=%v); request %s %s payload=%v response HTTP %d %s", role, route.Name, name, value, current, exists, method, path, payload, response.Code, response.Body.String())
		}
	}
}

func contractInvalidRequests(t ContractTB, role string, route contractRoute, request contractRequest) {
	store, method := contractSubmit(route)
	if route.ExpectStatus == http.StatusForbidden {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			path := route.Path
			var payload map[string]any
			if method == http.MethodPost {
				path, payload = store, map[string]any{}
			}
			if got := request(method, path, payload, false).Code; got != http.StatusForbidden {
				t.Errorf("%s route %s field <permission>: %s expected 403, got %d", role, route.Name, method, got)
			}
		}
		return
	}
	if route.Form == nil {
		return
	}
	fields := route.Form.Fields
	// Every probe must remain invalid even when the field under test is optional.
	probe := func(f contractField, payload map[string]any, want bool, invalid bool, label string) {
		if !invalid {
			for _, guard := range fields {
				if guard.Name != f.Name && guard.Required && !guard.NotEditable && len(guard.VisibleWhen) == 0 && guard.Name != conditionDriver(f.RequiredWhen) {
					if _, supplied := payload[guard.Name]; !supplied {
						payload[guard.Name] = ""
						invalid = true
						break
					}
				}
			}
		}
		if !invalid {
			t.Logf("%s route %s field %s: coverage gap: %s has no independent invalid field; no request sent", role, route.Name, f.Name, label)
			return
		}
		response := request(method, store, payload, false)
		var result struct{ Errors map[string]json.RawMessage }
		if response.Code != http.StatusUnprocessableEntity || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Errors) == 0 {
			t.Errorf("%s route %s field %s (%s): expected 422 JSON errors, got HTTP %d; request %s %s payload=%v response=%s; hooks/relations may need the database before validation", role, route.Name, f.Name, label, response.Code, method, store, payload, response.Body.String())
			return
		}
		raw, exists := result.Errors[f.Name]
		has := exists && string(raw) != "null" && string(raw) != `""` && string(raw) != "[]"
		if has != want {
			t.Errorf("%s route %s field %s (%s): error present=%v, want %v; request %s %s payload=%v response=%s", role, route.Name, f.Name, label, has, want, method, store, payload, response.Body.String())
		}
	}
	for _, f := range fields {
		if f.NotEditable {
			continue
		}
		if f.Required && len(f.VisibleWhen) == 0 {
			probe(f, map[string]any{f.Name: ""}, true, true, "empty") // sent empty, not left out: a missing key takes the field's default on the server
		}
		if f.RequiredWhen != nil && !f.Required {
			driver, yes, no, ok := contractConditionValues(fields, f.RequiredWhen)
			if ok && driver != f.Name {
				for _, tc := range []struct {
					value string
					want  bool
				}{{yes, true}, {no, false}} {
					payload := map[string]any{driver: tc.value, f.Name: ""}
					visible := true
					for _, c := range f.VisibleWhen {
						if !c.Matches(payload) {
							visible = false
						}
					}
					if visible {
						probe(f, payload, tc.want, tc.want, "required_when")
					} else {
						t.Logf("%s route %s field %s: coverage gap: required_when target is hidden", role, route.Name, f.Name)
					}
				}
			} else {
				t.Logf("%s route %s field %s: coverage gap: required_when driver cannot be set", role, route.Name, f.Name)
			}
		}
		for _, c := range f.VisibleWhen {
			driver, _, no, ok := contractConditionValues(fields, c)
			if ok && driver != f.Name {
				probe(f, map[string]any{driver: no, f.Name: ""}, false, false, "hidden required")
			}
		}
		if f.Type == "number" {
			visible := true
			for _, c := range f.VisibleWhen {
				if !c.Matches(map[string]any{}) {
					visible = false
				}
			}
			if !visible {
				t.Logf("%s route %s field %s: coverage gap: numeric bounds target is hidden", role, route.Name, f.Name)
				continue
			}
			if f.Min != nil && *f.Min > math.MinInt64 {
				probe(f, map[string]any{f.Name: *f.Min - 1}, true, true, "min-1")
			}
			if f.Max != nil && *f.Max < math.MaxInt64 {
				probe(f, map[string]any{f.Name: *f.Max + 1}, true, true, "max+1")
			}
		}
	}
}

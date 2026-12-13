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
	"time"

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
	skipDoctor bool
	savedViews bool
	actions    bool
	skip       map[string]bool
	other      func(*http.Request)
	writes     bool
	role       string
	prepare    func(*http.Request)
}

// ContractAs applies the identity to every request. The role labels failures and subtests only.
func ContractAs(role string, prepare func(*http.Request)) ContractOption {
	return func(o *contractOptions) { o.role, o.prepare = role, prepare }
}

// ContractWrites opts into valid creates, hidden action probes and read-only record saves.
func ContractWrites() ContractOption {
	return func(o *contractOptions) { o.writes = true }
}

// ContractActions runs offered actions last. Mail, HTTP and other external effects are not rolled back.
func ContractActions(skip ...string) ContractOption {
	return func(o *contractOptions) {
		o.actions = true
		o.skip = map[string]bool{}
		for _, name := range skip {
			o.skip[name] = true
		}
	}
}

// ContractSavedViews checks ownership using requests prepared as a second identity.
func ContractSavedViews(other func(*http.Request)) ContractOption {
	return func(o *contractOptions) { o.savedViews, o.other = true, other }
}

type contractForm struct {
	LiveEndpoint string `json:"live_endpoint"`
	Fields       []contractField
	Initial      map[string]any
	Unsupported  []struct{ Field, Reason string }
}
type contractAction struct {
	Name, Scope, Endpoint string
	Offered               bool
	Form                  *contractForm
}

type contractField struct {
	SearchEndpoint string                                `json:"search_endpoint"`
	SearchSample   *struct{ Query, Value, Label string } `json:"search_sample"`
	OptionsFrom    string                                `json:"options_from"`
	LiveUpdate     bool                                  `json:"live_update"`
	Children       []contractField
	BlockType      string         `json:"block_type"`
	RowSample      map[string]any `json:"row_sample"`

	UploadEndpoint               string `json:"upload_endpoint"`
	Accept                       string
	MaxSizeKB                    int                 `json:"max_size_kb"`
	UploadRejectFile             *contractUploadFile `json:"upload_reject_file"`
	UploadOversizeFile           *contractUploadFile `json:"upload_oversize_file"`
	UploadFile                   *contractUploadFile `json:"upload_file"`
	UploadGap                    string              `json:"upload_gap"`
	Sample                       any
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
	Actions                    []contractAction
	SampleID                   string `json:"sample_id"`
	ViewsEndpoint              string `json:"views_endpoint"`
	Name, Path, Kind, Resource string
	ExpectStatus               int `json:"expect_status"`
	FieldValidation            []struct {
		Field, Status string
		Cases         json.RawMessage
	} `json:"field_validation"`
	Form *contractForm `json:"asaka_form"`
}

// CheckContract checks definitions, invalid create/edit/page requests, role-filtered
// page props and record history. Writes, actions and saved view checks are opt-in.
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
	if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil || (manifest.Version != "1" && manifest.Version != "2" && manifest.Version != "3") {
		t.Fatalf("contract %s manifest: invalid version 1, 2 or 3 JSON: %v", o.role, err)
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
			run(route.Name+"/server", func(t ContractTB) {
				contractInvalidRequests(t, o.role, route, request)
				contractReactiveRequests(t, o.role, route, request)
			})
		}
		if route.Kind == "resource_create" && route.Form != nil && route.ExpectStatus == 0 && o.writes {
			run(route.Name+"/create", func(t ContractTB) {
				path, method := contractSubmit(route)
				contractUploads(t, o.role, route, func(req *http.Request) *httptest.ResponseRecorder {
					if o.prepare != nil {
						o.prepare(req)
					}
					return serve(req)
				})
				sample := contractSamples(route.Form)
				contractRelations(t, o.role, route, request, sample)
				created := request(method, path, sample, false)
				contractWriteResult(t, o.role, route.Name, "<create>", sample, created)
				if created.Code < 200 || created.Code >= 400 {
					return
				}
				contractUploadProbes(t, o.role, route, request, func(req *http.Request) *httptest.ResponseRecorder {
					if o.prepare != nil {
						o.prepare(req)
					}
					return serve(req)
				})
			})
		}
		if route.Kind == "resource_index" {
			if o.writes {
				run(route.Name+"/actions-hidden", func(t ContractTB) { contractActions(t, o.role, route, request, false, nil) })
			}
			if o.savedViews && route.ViewsEndpoint != "" {
				run(route.Name+"/saved-views", func(t ContractTB) {
					other := func(method, path string, body map[string]any, inertia bool) *httptest.ResponseRecorder {
						original := o.prepare
						o.prepare = o.other
						defer func() { o.prepare = original }()
						return request(method, path, body, inertia)
					}
					contractSavedViews(t, o.role, route, request, other)
				})
			}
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
	if o.actions {
		for _, route := range manifest.Routes {
			if route.Kind == "resource_index" {
				run(route.Name+"/actions", func(t ContractTB) { contractActions(t, o.role, route, request, true, o.skip) })
			}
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
				Version string `json:"record_version"`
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

func contractSamples(form *contractForm) map[string]any {
	payload := map[string]any{}
	if form == nil {
		return payload
	}
	state := map[string]any{}
	for k, v := range form.Initial {
		state[k] = v
	}
	for pass := 0; pass <= len(form.Fields); pass++ {
		next := map[string]any{}
		for name, value := range form.Initial {
			if value != nil {
				next[name] = value
			}
		}
		for _, f := range form.Fields {
			delete(next, f.Name)
		}
		for _, f := range form.Fields {
			if f.NotEditable || ((f.Type == "belongs_to" || f.Type == "file_upload") && !f.Editable) {
				continue
			}
			scalar := !f.Multiple || f.Type == "file_upload" || f.Type == "belongs_to"
			switch f.Type {
			case "belongs_to", "file_upload", "text", "email", "textarea", "url", "tel", "number", "select", "date", "datetime", "time", "hidden", "toggle", "checkbox", "password", "color", "radio", "toggle_buttons", "slider", "rich_editor", "markdown_editor", "code_editor":
			default:
				scalar = false
			}
			// No sample can be made for the other types, so they go as the form first shows them, as a browser sends them.
			if !scalar {
				if value := form.Initial[f.Name]; value != nil {
					next[f.Name] = value
				}
				continue
			}
			visible := true
			for _, c := range f.VisibleWhen {
				if c != nil && !c.Matches(state) {
					visible = false
				}
			}
			if !visible || (f.DisabledWhen != nil && f.DisabledWhen.Matches(state)) {
				continue
			}
			required := f.Required || (f.RequiredWhen != nil && f.RequiredWhen.Matches(state))
			value, exists := form.Initial[f.Name]
			if !exists || (required && (value == nil || value == "")) {
				value = f.Sample
				if f.Type == "toggle" || f.Type == "checkbox" {
					value = required
				}
			}
			if f.Type == "file_upload" && f.Sample != nil {
				value = f.Sample
			}
			if f.Type == "select" && len(f.Options) > 0 {
				listed := false
				for _, option := range f.Options {
					if value == option {
						listed = true
					}
				}
				if !listed {
					value = f.Sample
				}
			}
			if value != nil {
				next[f.Name] = value
			}
		}
		if reflect.DeepEqual(payload, next) {
			return next
		}
		payload = next
		state = map[string]any{}
		for k, v := range form.Initial {
			state[k] = v
		}
		for k, v := range payload {
			state[k] = v
		}
	}
	for _, f := range form.Fields {
		for _, c := range f.VisibleWhen {
			if c != nil && !c.Matches(state) {
				delete(payload, f.Name)
			}
		}
	}
	return payload
}

func contractWriteResult(t ContractTB, role, route, field string, payload map[string]any, response *httptest.ResponseRecorder) {
	if response.Code == http.StatusUnprocessableEntity {
		t.Logf("%s route %s field %s: coverage gap: sample refused HTTP 422: %s", role, route, field, response.Body.String())
		return
	}
	if response.Code < 200 || response.Code >= 400 {
		t.Errorf("%s route %s field %s: expected 2xx or redirect, got HTTP %d %s; payload=%v", role, route, field, response.Code, response.Body.String(), payload)
	}
}

func contractActions(t ContractTB, role string, route contractRoute, request contractRequest, offered bool, skip map[string]bool) {
	for _, a := range route.Actions {
		if a.Offered != offered || (offered && skip[a.Name]) {
			continue
		}
		if a.Scope != "header" && route.SampleID == "" {
			t.Logf("%s route %s field %s: coverage gap: %s action has no sample record", role, route.Name, a.Name, a.Scope)
			continue
		}
		payload := map[string]any{"data": contractSamples(a.Form)}
		if a.Scope != "header" {
			payload["ids"] = []any{contractID(route.SampleID)}
		}
		response := request(http.MethodPost, a.Endpoint, payload, false)
		if offered {
			contractWriteResult(t, role, route.Name, a.Name, payload, response)
		} else if response.Code != http.StatusForbidden && response.Code != http.StatusNotFound && !contractRefusedEveryRecord(response) {
			t.Errorf("%s route %s field %s: hidden %s action expected 403, 404 or a redirect with X-Asaka-Done: 0, got HTTP %d %s; request POST %s payload=%v", role, route.Name, a.Name, a.Scope, response.Code, response.Body.String(), a.Endpoint, payload)
		}
	}
}

func contractSavedViews(t ContractTB, role string, route contractRoute, owner, other contractRequest) {
	endpoint := route.ViewsEndpoint
	list := func(request contractRequest) ([]map[string]any, bool) {
		response := request(http.MethodGet, endpoint, nil, false)
		var views []map[string]any
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &views) != nil {
			t.Errorf("%s route %s field <saved-views>: expected list HTTP 200 JSON, got HTTP %d %s", role, route.Name, response.Code, response.Body.String())
			return nil, false
		}
		return views, true
	}
	find := func(views []map[string]any, id any) map[string]any {
		for _, view := range views {
			if reflect.DeepEqual(view["id"], id) {
				return view
			}
		}
		return nil
	}
	for _, shared := range []bool{false, true} {
		payload := map[string]any{"name": fmt.Sprintf("Contract %d shared=%v", time.Now().UnixNano(), shared), "shared": shared, "query": map[string]string{"search": "contract"}}
		response := owner(http.MethodPost, endpoint, payload, false)
		var created map[string]any
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &created) != nil || created["id"] == nil {
			t.Errorf("%s route %s field <saved-views>: expected create HTTP 201 with id, got HTTP %d %s", role, route.Name, response.Code, response.Body.String())
			return
		}
		path := endpoint + "/" + fmt.Sprint(created["id"])
		defer func() {
			response := owner(http.MethodDelete, path, nil, false)
			if response.Code != http.StatusNoContent {
				t.Errorf("%s route %s field <saved-views>: owner delete expected 204, got HTTP %d %s", role, route.Name, response.Code, response.Body.String())
			}
		}()
		before, ok := list(owner)
		if !ok {
			return
		}
		original := find(before, created["id"])
		if original == nil {
			t.Errorf("%s route %s field <saved-views>: owner's created view missing", role, route.Name)
			return
		}
		views, ok := list(other)
		if !ok {
			return
		}
		seen := find(views, created["id"])
		if seen != nil && seen["mine"] == true {
			t.Errorf("%s route %s field <saved-views>: panel's SavedViewsConfig.Owner does not tell the two identities apart", role, route.Name)
			return
		}
		if (seen != nil) != shared {
			t.Errorf("%s route %s field <saved-views>: other identity sees view=%v, shared=%v", role, route.Name, seen != nil, shared)
		}
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			response := other(method, path, map[string]any{"name": "Changed by other", "shared": shared, "query": map[string]string{"search": "changed"}}, false)
			if response.Code != http.StatusForbidden && response.Code != http.StatusNotFound {
				t.Errorf("%s route %s field <saved-views>: other identity %s expected 403 or 404, got HTTP %d %s", role, route.Name, method, response.Code, response.Body.String())
			}
			after, ok := list(owner)
			if !ok {
				return
			}
			if !reflect.DeepEqual(original, find(after, created["id"])) {
				t.Errorf("%s route %s field <saved-views>: owner's view changed after other identity %s", role, route.Name, method)
			}
		}
	}
}

// The screen sends a numeric id as a number.
func contractID(id string) any {
	if n, err := strconv.ParseInt(id, 10, 64); err == nil {
		return n
	}
	return id
}

// A row or bulk action answers a web request with a redirect to the list and says how many records it ran on.
func contractRefusedEveryRecord(response *httptest.ResponseRecorder) bool {
	return response.Code >= 300 && response.Code < 400 && response.Header().Get("X-Asaka-Done") == "0"
}

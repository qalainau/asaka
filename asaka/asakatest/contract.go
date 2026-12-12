package asakatest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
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
	role    string
	prepare func(*http.Request)
}

// ContractAs applies the identity to every request. The role labels failures and subtests only.
func ContractAs(role string, prepare func(*http.Request)) ContractOption {
	return func(o *contractOptions) { o.role, o.prepare = role, prepare }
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

// CheckContract checks definitions, invalid create requests and role-filtered page props.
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
		if method == http.MethodPost {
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
		if route.Kind == "resource_create" {
			run(route.Name+"/server", func(t ContractTB) {
				store := strings.TrimSuffix(route.Path, "/create")
				if route.ExpectStatus == http.StatusForbidden {
					for _, method := range []string{http.MethodGet, http.MethodPost} {
						path := route.Path
						var payload map[string]any
						if method == http.MethodPost {
							path, payload = store, map[string]any{}
						}
						if got := request(method, path, payload, false).Code; got != http.StatusForbidden {
							t.Errorf("%s route %s field <permission>: %s expected 403, got %d", o.role, route.Name, method, got)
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
						t.Logf("%s route %s field %s: coverage gap: %s has no independent invalid field; no POST sent", o.role, route.Name, f.Name, label)
						return
					}
					response := request(http.MethodPost, store, payload, false)
					var result struct{ Errors map[string]json.RawMessage }
					if response.Code != http.StatusUnprocessableEntity || json.Unmarshal(response.Body.Bytes(), &result) != nil || len(result.Errors) == 0 {
						t.Errorf("%s route %s field %s (%s): expected 422 JSON errors, got HTTP %d; hooks/relations may need the database before validation", o.role, route.Name, f.Name, label, response.Code)
						return
					}
					raw, exists := result.Errors[f.Name]
					has := exists && string(raw) != "null" && string(raw) != `""` && string(raw) != "[]"
					if has != want {
						t.Errorf("%s route %s field %s (%s): error present=%v, want %v; errors=%v", o.role, route.Name, f.Name, label, has, want, result.Errors)
					}
				}
				for _, f := range fields {
					if f.NotEditable {
						continue
					}
					if f.Required && len(f.VisibleWhen) == 0 {
						probe(f, map[string]any{}, true, true, "empty")
					}
					if f.RequiredWhen != nil && !f.Required {
						driver, yes, no, ok := contractConditionValues(fields, f.RequiredWhen)
						if ok && driver != f.Name {
							for _, tc := range []struct {
								value string
								want  bool
							}{{yes, true}, {no, false}} {
								payload := map[string]any{driver: tc.value}
								visible := true
								for _, c := range f.VisibleWhen {
									if !c.Matches(payload) {
										visible = false
									}
								}
								if visible {
									probe(f, payload, tc.want, tc.want, "required_when")
								} else {
									t.Logf("%s route %s field %s: coverage gap: required_when target is hidden", o.role, route.Name, f.Name)
								}
							}
						} else {
							t.Logf("%s route %s field %s: coverage gap: required_when driver cannot be set", o.role, route.Name, f.Name)
						}
					}
					for _, c := range f.VisibleWhen {
						driver, _, no, ok := contractConditionValues(fields, c)
						if ok && driver != f.Name {
							probe(f, map[string]any{driver: no}, false, false, "hidden required")
						}
					}
					if f.Type == "number" {
						if f.Min != nil && *f.Min > math.MinInt64 {
							probe(f, map[string]any{f.Name: *f.Min - 1}, true, true, "min-1")
						}
						if f.Max != nil && *f.Max < math.MaxInt64 {
							probe(f, map[string]any{f.Name: *f.Max + 1}, true, true, "max+1")
						}
					}
				}
			})
		}
		if route.Form != nil && (route.Kind == "resource_create" || route.Kind == "resource_edit" || route.Kind == "page") {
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
				allowed := map[string]bool{}
				for _, f := range route.Form.Fields {
					allowed[f.Name] = true
				}
				response := request(http.MethodGet, route.Path, nil, true)
				var page struct {
					Props struct {
						Resource struct {
							Fields []asaka.Field
							Schema []asaka.SchemaNode `json:"form_schema"`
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
				for _, f := range page.Props.Resource.Fields {
					exposed[f.Name] = true
				}
				for _, nodes := range [][]asaka.SchemaNode{page.Props.Resource.Schema, page.Props.Page.Schema} {
					for _, f := range (&asaka.Resource{FormSchema: nodes}).EffectiveFields() {
						exposed[f.Name] = true
					}
				}
				for _, f := range own {
					if f.Type == "hidden" || allowed[f.Name] {
						continue
					}
					_, record := page.Props.Record[f.Name]
					_, state := page.Props.State[f.Name]
					_, initial := page.Props.Initial[f.Name]
					if exposed[f.Name] || record || state || initial {
						t.Errorf("%s route %s field %s: hidden name leaked in form schema or record/state", o.role, route.Name, f.Name)
					}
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

package asakatest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/asaka/asakatest"
	"go.laravel.com/web"
)

type contractReport struct{ errors, logs []string }

func (*contractReport) Helper() {}
func (r *contractReport) Errorf(f string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(f, args...))
}
func (r *contractReport) Fatalf(f string, args ...any) { r.Errorf(f, args...) }
func (r *contractReport) Logf(f string, args ...any) {
	r.logs = append(r.logs, fmt.Sprintf(f, args...))
}

func contractPanel() *asaka.Panel {
	lo, hi := int64(2), int64(10)
	amount := asaka.NumberInput("amount", "Amount")
	amount.Min = &lo
	amount.Max = &hi
	secret := asaka.TextInput("secret", "Secret").VisibleFor(func(r *web.Request) bool { return r.Header.Get("X-Role") == "manager" })
	return asaka.New("Contract", "/admin").WithoutAuth().Register(&asaka.Resource{
		Slug: "forms", Label: "Forms", SingularLabel: "Form",
		FormSchema: asaka.Schema(
			asaka.TextInput("title", "Title").MakeRequired().Node(),
			asaka.TextInput("guard", "Guard").MakeRequired().Node(),
			asaka.Field{Name: "status", Type: "select", Options: []asaka.Option{{Value: "yes"}, {Value: "no"}}}.Node(),
			asaka.TextInput("detail", "Detail").Node().RequiredWhen("status", "==", "yes"),
			asaka.TextInput("conditional", "Conditional").MakeRequired().Node().VisibleWhen("status", "==", "yes"),
			amount.Node(), secret.Node(),
		),
	})
}

func TestCheckContract(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	p := contractPanel()
	h := asakatest.New(t, p)
	prepare := asakatest.ContractAs("clerk", func(req *http.Request) { req.Header.Set("X-Role", "clerk") })
	h.CheckContract(prepare)
	// A caller can mount the app itself and pass its request transport.
	asakatest.CheckContract(t, p, h.Serve, prepare)
}

func TestCheckContractDetectsBrokenResponses(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	for _, tc := range []struct{ name, want string }{
		{"definition", "unknown_condition_op"},
		{"validation_case", "field_validation FAIL"},
		{"required", "field title"},
		{"conditional", "field detail"},
		{"hidden_required", "field conditional"},
		{"number", "field amount"},
		{"schema_leak", "field secret"},
		{"state_leak", "field secret"},
		{"disabled", "panel.WithContract"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := contractPanel()
			h := asakatest.New(t, p)
			report := &contractReport{}
			serve := func(req *http.Request) *httptest.ResponseRecorder {
				rec := h.Serve(req)
				if strings.Contains(req.URL.Path, "/_contract/") {
					if tc.name == "disabled" {
						rec.Code = 404
						return rec
					}
					var m map[string]any
					if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
						t.Fatal(err)
					}
					for _, raw := range m["routes"].([]any) {
						route := raw.(map[string]any)
						if route["kind"] != "resource_create" {
							continue
						}
						if tc.name == "definition" {
							route["asaka_form"].(map[string]any)["unsupported"] = []any{map[string]any{"field": "title", "reason": "unknown_condition_op"}}
						}
						if tc.name == "validation_case" {
							route["field_validation"] = []any{map[string]any{"field": "title", "status": "FAIL", "cases": []any{map[string]any{"case": "empty"}}}}
						}
					}
					rec.Body.Reset()
					_ = json.NewEncoder(rec.Body).Encode(m)
				} else if req.Method == http.MethodPost && rec.Code == 422 {
					var m map[string]any
					_ = json.Unmarshal(rec.Body.Bytes(), &m)
					errs := m["errors"].(map[string]any)
					switch tc.name {
					case "required":
						delete(errs, "title")
					case "conditional":
						delete(errs, "detail")
					case "hidden_required":
						errs["conditional"] = "required"
					case "number":
						delete(errs, "amount")
					}
					rec.Body.Reset()
					_ = json.NewEncoder(rec.Body).Encode(m)
				} else if req.Header.Get("X-Inertia") == "true" && rec.Code == 200 {
					var m map[string]any
					if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
						t.Fatal(err)
					}
					props := m["props"].(map[string]any)
					if tc.name == "schema_leak" {
						props["resource"].(map[string]any)["fields"] = []any{map[string]any{"name": "secret", "type": "text"}}
					}
					if tc.name == "state_leak" {
						props["initial_values"] = map[string]any{"secret": "private"}
					}
					rec.Body.Reset()
					_ = json.NewEncoder(rec.Body).Encode(m)
				}
				return rec
			}
			asakatest.CheckContract(report, p, serve, asakatest.ContractAs("clerk", func(req *http.Request) { req.Header.Set("X-Role", "clerk") }))
			if !strings.Contains(strings.Join(report.errors, "\n"), tc.want) {
				t.Fatalf("want failure %q; got %v", tc.want, report.errors)
			}
		})
	}
}

func TestCheckContractDeniedCreateAndExplicitConfig(t *testing.T) {
	p := contractPanel().WithContract(asaka.ContractConfig{Enabled: true})
	p.Resources[0].Policy = asaka.Policy{CanCreate: func(*web.Request) bool { return false }}
	h := asakatest.New(t, p)
	h.CheckContract()
	report := &contractReport{}
	asakatest.CheckContract(report, p, func(req *http.Request) *httptest.ResponseRecorder {
		rec := h.Serve(req)
		if req.Method == http.MethodPost {
			rec.Code = 200
		}
		return rec
	})
	if !strings.Contains(strings.Join(report.errors, "\n"), "POST expected 403") {
		t.Fatal(report.errors)
	}
	p = contractPanel().WithContract(asaka.ContractConfig{Enabled: false})
	h = asakatest.New(t, p)
	report = &contractReport{}
	asakatest.CheckContract(report, p, h.Serve)
	if !strings.Contains(strings.Join(report.errors, "\n"), "panel.WithContract") {
		t.Fatal(report.errors)
	}
}

// Fixtures exercise edit/view/history without record loading or a database.
func TestCheckContractRecordFixtures(t *testing.T) {
	for _, kind := range []string{"resource_edit", "page", "resource_view", "history", "readonly"} {
		for _, broken := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/broken=%v", kind, broken), func(t *testing.T) {
				p := contractPanel()
				report := &contractReport{}
				readonly := "old"
				writes, probes, histories := 0, 0, 0
				fields := []any{
					map[string]any{"name": "title", "type": "text", "required": true},
					map[string]any{"name": "guard", "type": "text", "required": true},
					map[string]any{"name": "locked", "type": "text", "not_editable": true},
					map[string]any{"name": "status", "type": "select", "selector": "select", "options": []string{"yes", "no"}},
					map[string]any{"name": "detail", "type": "text", "required_when": map[string]any{"field": "status", "op": "==", "value": "yes"}},
					map[string]any{"name": "conditional", "type": "text", "required": true, "visible_when": []any{map[string]any{"field": "status", "op": "==", "value": "yes"}}},
					map[string]any{"name": "amount", "type": "number", "min": 2, "max": 10},
				}
				p.Resources[0].FormSchema = append(p.Resources[0].FormSchema, asaka.TextInput("locked", "Locked").Node())
				p.RegisterPages(&asaka.Page{Slug: "settings", FormSchema: p.Resources[0].FormSchema})
				serve := func(req *http.Request) *httptest.ResponseRecorder {
					rec := httptest.NewRecorder()
					respond := func(code int, body any) *httptest.ResponseRecorder {
						rec.WriteHeader(code)
						_ = json.NewEncoder(rec).Encode(body)
						return rec
					}
					if strings.HasSuffix(req.URL.Path, "manifest.json") {
						route := map[string]any{"name": "forms-edit", "kind": "resource_edit", "resource": "forms", "path": "/admin/forms/1/edit", "asaka_form": map[string]any{"fields": fields}}
						if kind == "page" {
							route["name"], route["kind"], route["path"] = "page-settings", "page", "/admin/pages/settings"
						}
						routes := []any{route}
						if kind == "resource_view" || kind == "history" {
							routes = append(routes, map[string]any{"name": "forms-view", "kind": "resource_view", "resource": "forms", "path": "/admin/forms/1"})
						}
						return respond(200, map[string]any{"version": "1", "routes": routes})
					}
					if strings.HasSuffix(req.URL.Path, "/history") {
						histories++
						column := "title"
						if broken && kind == "history" {
							column = "secret"
						}
						return respond(200, map[string]any{"data": []any{map[string]any{"changes": []any{map[string]any{"column": column, "old": "secret", "new": "example"}}}}, "has_more": false})
					}
					if req.Method != "GET" {
						expectedMethod, expectedPath := "PUT", "/admin/forms/1"
						if kind == "page" {
							expectedMethod, expectedPath = "POST", "/admin/pages/settings"
						}
						if req.Method != expectedMethod || req.URL.Path != expectedPath {
							t.Fatalf("unexpected submission %s %s", req.Method, req.URL.Path)
						}
						var payload map[string]any
						_ = json.NewDecoder(req.Body).Decode(&payload)
						if payload["locked"] != nil {
							writes++
							if broken {
								readonly = fmt.Sprint(payload["locked"])
							}
							rec.Header().Set("Location", "/admin/forms")
							return respond(302, nil)
						}
						probes++
						errors := map[string]any{"guard": "required"}
						if payload["status"] == "yes" {
							errors["detail"], errors["conditional"] = "required", "required"
						}
						if n, ok := payload["amount"].(float64); ok && (n < 2 || n > 10) {
							errors["amount"] = "bounds"
						}
						if !broken || kind != "resource_edit" && kind != "page" {
							errors["title"] = "required"
						}
						return respond(422, map[string]any{"errors": errors})
					}
					record := map[string]any{"id": 1, "title": "Example", "guard": "Example", "locked": readonly}
					schemaFields := []any{}
					for _, raw := range fields {
						field := raw.(map[string]any)
						schemaFields = append(schemaFields, map[string]any{"name": field["name"], "type": field["type"]})
					}
					resource := map[string]any{"fields": schemaFields, "form_schema": []any{}, "infolist_schema": []any{}}
					if broken && kind == "resource_view" && req.URL.Path == "/admin/forms/1" {
						resource["infolist_schema"] = []any{map[string]any{"kind": "section", "children": []any{map[string]any{"kind": "entry", "entry": map[string]any{"name": "secret"}}}}}
					}
					return respond(200, map[string]any{"props": map[string]any{"resource": resource, "record": record, "state": map[string]any{}, "page": map[string]any{"form_schema": []any{}}}})
				}
				options := []asakatest.ContractOption{asakatest.ContractAs("clerk", nil)}
				if kind == "readonly" {
					options = append(options, asakatest.ContractWrites())
				}
				if broken {
					asakatest.CheckContract(report, p, serve, options...)
				} else {
					asakatest.CheckContract(t, p, serve, options...)
				}
				if broken && len(report.errors) == 0 {
					t.Fatalf("broken %s passed; logs=%v", kind, report.logs)
				}
				if !broken && len(report.errors) > 0 {
					t.Fatal(report.errors)
				}
				if probes != 7 {
					t.Fatalf("expected required x2, required_when x2, hidden required and bounds x2; probes=%d", probes)
				}
				if kind == "readonly" && writes != 1 {
					t.Fatalf("writes=%d", writes)
				}
				if kind != "readonly" && writes != 0 {
					t.Fatalf("unopted write: %d", writes)
				}
				if (kind == "history" || kind == "resource_view") && histories == 0 {
					t.Fatal("history not checked")
				}
			})
		}
	}
}

func TestCheckContractCoverageGaps(t *testing.T) {
	for _, scenario := range []string{"refused_save", "no_view_contract", "history_404"} {
		t.Run(scenario, func(t *testing.T) {
			report := &contractReport{}
			writes := 0
			serve := func(req *http.Request) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				respond := func(code int, body any) *httptest.ResponseRecorder {
					rec.WriteHeader(code)
					_ = json.NewEncoder(rec).Encode(body)
					return rec
				}
				if strings.HasSuffix(req.URL.Path, "manifest.json") {
					routes := []any{map[string]any{"name": "forms-view", "kind": "resource_view", "resource": "forms", "path": "/admin/forms/1"}}
					if scenario != "no_view_contract" {
						routes = append(routes, map[string]any{"name": "forms-edit", "kind": "resource_edit", "resource": "forms", "path": "/admin/forms/1/edit", "asaka_form": map[string]any{"fields": []any{map[string]any{"name": "title", "not_editable": true}}}})
					}
					return respond(200, map[string]any{"version": "1", "routes": routes})
				}
				if strings.HasSuffix(req.URL.Path, "/history") {
					return respond(404, nil)
				}
				if req.Method == "PUT" {
					writes++
					return respond(422, map[string]any{"errors": map[string]string{"_form": "existing data refused"}})
				}
				return respond(200, map[string]any{"props": map[string]any{"record": map[string]any{"id": 1, "title": "old"}}})
			}
			options := []asakatest.ContractOption{}
			if scenario == "refused_save" {
				options = append(options, asakatest.ContractWrites())
			}
			asakatest.CheckContract(report, contractPanel(), serve, options...)
			if len(report.errors) != 0 {
				t.Fatal(report.errors)
			}
			want := "returned 404"
			if scenario == "refused_save" {
				want = "existing data refused"
				if writes != 1 {
					t.Fatalf("writes=%d", writes)
				}
			}
			if scenario == "no_view_contract" {
				want = "no create or edit contract"
			}
			if scenario != "refused_save" && writes != 0 {
				t.Fatalf("unopted writes=%d", writes)
			}
			if !strings.Contains(strings.Join(report.logs, "\n"), want) {
				t.Fatalf("want gap %s; logs=%v", want, report.logs)
			}
		})
	}
}

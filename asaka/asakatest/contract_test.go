package asakatest_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func contractDatabase(t *testing.T, p *asaka.Panel) (func(*http.Request) *httptest.ResponseRecorder, *db.DB) {
	t.Helper()
	conn, err := db.Open(db.Config{URL: "sqlite://" + t.TempDir() + "/contract.sqlite"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(context.Background(), `CREATE TABLE forms (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT, guard TEXT, status TEXT, detail TEXT, conditional TEXT, amount INTEGER, secret TEXT, locked TEXT, created_at TEXT, updated_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), `INSERT INTO forms (title, guard, status) VALUES ('Seed', 'Seed', 'no')`); err != nil {
		t.Fatal(err)
	}
	p.Resources[0].Table = "forms"
	p.WithDialect(asaka.DialectSQLite)
	h := asakatest.New(t, p)
	return func(req *http.Request) *httptest.ResponseRecorder {
		return h.Serve(req.WithContext(conn.Context(req.Context())))
	}, conn
}

func TestCheckContractValidCreates(t *testing.T) {
	for _, status := range []int{302, 422, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p := contractPanel()
			p.Resources[0].FormSchema = append(p.Resources[0].FormSchema, asaka.Field{Name: "locked", Type: "text", NotEditable: true}.Node())
			p.Resources[0].Hooks.BeforeCreate = func(_ context.Context, data map[string]any) (map[string]any, error) {
				if data["title"] == "Example" && data["guard"] == "Example" {
					if data["status"] != "yes" || data["detail"] == nil || data["conditional"] == nil {
						t.Errorf("inconsistent create: %v", data)
					}
					if _, exists := data["locked"]; exists {
						t.Error("not_editable field supplied")
					}
					if status == 500 {
						panic("create hook failed")
					}
				}
				return data, nil
			}
			if status == 422 {
				p.Resources[0].FormSchema[0].Field.Validator = func(val any) string {
					if val == "Example" {
						return "custom create rule"
					}
					return ""
				}
			}
			serve, conn := contractDatabase(t, p)
			report := &contractReport{}
			asakatest.CheckContract(report, p, serve)
			var before int
			if err := conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM forms`).Scan(&before); err != nil {
				t.Fatal(err)
			}
			if before != 1 {
				t.Fatalf("unopted create: count=%d", before)
			}
			asakatest.CheckContract(report, p, serve, asakatest.ContractWrites())
			if status == 500 {
				if !strings.Contains(strings.Join(report.errors, "\n"), "field <create>: expected 2xx or redirect, got HTTP 500") {
					t.Fatal(report.errors)
				}
			} else if len(report.errors) != 0 {
				t.Fatal(report.errors)
			}
			var count int
			if err := conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM forms`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if status == 302 && count != 2 {
				t.Fatalf("valid create count=%d; logs=%v", count, report.logs)
			}
			if status == 422 && !strings.Contains(strings.Join(report.logs, "\n"), "custom create rule") {
				t.Fatal(report.logs)
			}
		})
	}
}

func TestCheckContractHiddenActionCore(t *testing.T) {
	p := contractPanel()
	ran := 0
	p.Resources[0].RowActions = []asaka.Action{
		asaka.NewAction("hidden", "Hidden").WithVisible(func(map[string]any) bool { return false }).WithRun(func(context.Context, []int64) (string, error) { ran++; return "", nil }),
	}
	serve, _ := contractDatabase(t, p)
	report := &contractReport{}
	asakatest.CheckContract(report, p, serve, asakatest.ContractWrites())
	if ran != 0 || len(report.errors) != 0 {
		t.Fatalf("ran=%d errors=%v", ran, report.errors)
	}
}

func TestCheckContractActions(t *testing.T) {
	for _, status := range []int{302, 422, 403, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p := contractPanel()
			calls := map[string]int{}
			for _, scope := range []string{"row", "header", "bulk"} {
				a := asaka.NewAction(scope, scope).WithForm(asaka.TextInput("note", "Note").MakeRequired().Node()).WithRunForm(func(_ context.Context, ids []int64, data map[string]any) (string, error) {
					calls[scope]++
					if data["note"] != "Example" || (scope == "header" && len(ids) != 0) || (scope != "header" && (len(ids) != 1 || ids[0] != 1)) {
						t.Errorf("%s ids=%v data=%v", scope, ids, data)
					}
					return "", nil
				})
				switch scope {
				case "row":
					p.Resources[0].RowActions = []asaka.Action{a}
				case "header":
					p.Resources[0].HeaderActions = []asaka.Action{a}
				case "bulk":
					p.Resources[0].BulkActions = []asaka.Action{a}
				}
			}
			p.Resources[0].HeaderActions = append(p.Resources[0].HeaderActions, asaka.NewAction("skip", "Skip").WithRun(func(context.Context, []int64) (string, error) { t.Error("skipped action ran"); return "", nil }))
			serve, _ := contractDatabase(t, p)
			report := &contractReport{}
			asakatest.CheckContract(report, p, serve)
			if len(calls) != 0 {
				t.Fatalf("unopted actions: %v", calls)
			}
			started := false
			asakatest.CheckContract(report, p, func(req *http.Request) *httptest.ResponseRecorder {
				action := strings.Contains(req.URL.Path, "/actions/")
				if started && !action {
					t.Errorf("check after action: %s %s", req.Method, req.URL.Path)
				}
				started = started || action
				rec := serve(req)
				if strings.Contains(req.URL.Path, "/actions/") && status != 302 {
					rec.Code = status
					rec.Body.Reset()
					_ = json.NewEncoder(rec.Body).Encode(map[string]any{"errors": map[string]string{"note": "custom rule"}})
				}
				return rec
			}, asakatest.ContractActions("skip"))
			for _, scope := range []string{"row", "header", "bulk"} {
				if calls[scope] != 1 {
					t.Errorf("%s ran %d times", scope, calls[scope])
				}
			}
			if (len(report.errors) > 0) != (status == 403 || status == 500) {
				t.Fatal(report.errors)
			}
			if status == 422 && !strings.Contains(strings.Join(report.logs, "\n"), "custom rule") {
				t.Fatal(report.logs)
			}
		})
	}
}

func TestCheckContractSavedViews(t *testing.T) {
	for _, constant := range []bool{false, true} {
		t.Run(fmt.Sprintf("constant=%v", constant), func(t *testing.T) {
			p := contractPanel().WithSavedViews(asaka.SavedViewsConfig{Enabled: true, Owner: func(r *web.Request) string {
				if constant {
					return "constant"
				}
				return r.Header.Get("X-Owner")
			}})
			serve, conn := contractDatabase(t, p)
			report := &contractReport{}
			asakatest.CheckContract(report, p, serve,
				asakatest.ContractAs("owner", func(r *http.Request) { r.Header.Set("X-Owner", "owner") }),
				asakatest.ContractSavedViews(func(r *http.Request) { r.Header.Set("X-Owner", "other") }))
			if constant {
				if !strings.Contains(strings.Join(report.errors, "\n"), "SavedViewsConfig.Owner does not tell the two identities apart") {
					t.Fatal(report.errors)
				}
			} else if len(report.errors) != 0 {
				t.Fatal(report.errors)
			}
			var count int
			if err := conn.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM asaka_saved_views`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatalf("views left=%d", count)
			}
		})
	}
}

func TestCheckContractHiddenActionResponses(t *testing.T) {
	for _, scope := range []string{"row", "header", "bulk"} {
		for _, status := range []int{200, 302, 403, 404, 422, 500} {
			t.Run(fmt.Sprintf("%s/%d", scope, status), func(t *testing.T) {
				report := &contractReport{}
				posts := 0
				serve := func(req *http.Request) *httptest.ResponseRecorder {
					rec := httptest.NewRecorder()
					if strings.HasSuffix(req.URL.Path, "manifest.json") {
						_ = json.NewEncoder(rec).Encode(map[string]any{"version": "1", "routes": []any{map[string]any{
							"name": "forms-index", "kind": "resource_index", "resource": "forms", "sample_id": "1",
							"actions": []any{map[string]any{"name": "hidden", "scope": scope, "endpoint": "/admin/forms/actions/hidden", "offered": false}},
						}}})
						return rec
					}
					if req.Method == "GET" {
						rec.WriteHeader(404)
						return rec
					}
					posts++
					var payload struct{ IDs []any }
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if req.Method != "POST" || req.URL.Path != "/admin/forms/actions/hidden" || (scope == "header" && len(payload.IDs) != 0) || (scope != "header" && (len(payload.IDs) != 1 || fmt.Sprint(payload.IDs[0]) != "1")) {
						t.Fatalf("request %s %s ids=%v", req.Method, req.URL.Path, payload.IDs)
					}
					rec.WriteHeader(status)
					return rec
				}
				asakatest.CheckContract(report, contractPanel(), serve)
				if posts != 0 {
					t.Fatal("hidden action posted without ContractWrites")
				}
				asakatest.CheckContract(report, contractPanel(), serve, asakatest.ContractWrites())
				if posts != 1 || (len(report.errors) > 0) != (status != 403 && status != 404) {
					t.Fatalf("posts=%d errors=%v", posts, report.errors)
				}
			})
		}
	}
}

func TestCheckContractRelationAndUploadWrites(t *testing.T) {
	for _, tc := range []struct {
		name                                                                 string
		badRelation, uploadFailure, missingURL, disabled, noSample, multiple bool
		want                                                                 string
	}{
		{name: "valid"},
		{name: "multiple", multiple: true},
		{name: "accepted-invalid-relation", badRelation: true, want: "nonexistent relation expected 422"},
		{name: "upload-refused", uploadFailure: true, want: "upload expected 2xx"},
		{name: "missing-url", missingURL: true, want: "upload expected 2xx"},
		{name: "disabled-uploads", disabled: true},
		{name: "no-upload-sample", noSample: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := &contractReport{}
			p := asaka.New("Test", "/admin").WithoutAuth()
			uploads, creates, invalid := 0, 0, 0
			file := map[string]any{"name": "attachment", "type": "file_upload", "editable": true, "multiple": tc.multiple, "accept": "text/plain", "max_size_kb": 10, "upload_endpoint": "/admin/upload", "upload_file": map[string]any{"name": "contract.txt", "mime": "text/plain", "base64": "RXhhbXBsZQo="}}
			if tc.disabled {
				file["upload_gap"] = "uploads_disabled"
				delete(file, "upload_endpoint")
			}
			if tc.noSample {
				delete(file, "upload_file")
			}
			fields := []any{map[string]any{"name": "title", "type": "text", "sample": "Example"}, map[string]any{"name": "related_id", "type": "belongs_to", "sample": "7", "editable": true}, file}
			form := map[string]any{"fields": fields, "initial": map[string]any{}}
			serve := func(req *http.Request) *httptest.ResponseRecorder {
				if req.Header.Get("X-Role") != "editor" {
					t.Error("role missing from request")
				}
				rec := httptest.NewRecorder()
				switch {
				case strings.HasSuffix(req.URL.Path, "manifest.json"):
					_ = json.NewEncoder(rec).Encode(map[string]any{"version": "2", "routes": []any{map[string]any{"name": "records-create", "kind": "resource_create", "path": "/admin/records/create", "asaka_form": form}}})
				case req.URL.Path == "/admin/upload":
					uploads++
					if err := req.ParseMultipartForm(1024); err != nil {
						t.Fatal(err)
					}
					uploaded, header, err := req.FormFile("file")
					if err != nil {
						t.Fatal(err)
					}
					defer uploaded.Close()
					data, err := io.ReadAll(uploaded)
					if err != nil || string(data) != "Example\n" || header.Filename != "contract.txt" || header.Header.Get("Content-Type") != "text/plain" || req.FormValue("max_size_kb") != "10" {
						t.Fatalf("multipart upload: %s %+v %v", data, header, err)
					}
					if tc.uploadFailure {
						rec.WriteHeader(422)
						return rec
					}
					if tc.missingURL {
						_ = json.NewEncoder(rec).Encode(map[string]any{})
						return rec
					}
					_ = json.NewEncoder(rec).Encode(map[string]any{"url": "/uploads/contract.txt"})
				case req.Method == http.MethodPost:
					var payload map[string]any
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if payload["title"] != "Example" {
						t.Fatalf("other fields not valid: %v", payload)
					}
					if !tc.disabled && !tc.noSample && !tc.uploadFailure && !tc.missingURL {
						value := payload["attachment"]
						if tc.multiple {
							list, ok := value.([]any)
							if !ok || len(list) != 1 {
								t.Fatal(payload)
							}
							value = list[0]
						}
						if value != "/uploads/contract.txt" {
							t.Fatalf("upload not used in create: %v", payload)
						}
					}
					if payload["related_id"] == float64(2147483000) {
						invalid++
						if !tc.badRelation {
							rec.WriteHeader(422)
							_ = json.NewEncoder(rec).Encode(map[string]any{"errors": map[string]any{"related_id": "Invalid"}})
						}
					} else {
						creates++
						if payload["related_id"] != "7" {
							t.Fatalf("relation sample not sent: %v", payload)
						}
					}
				default:
					_ = json.NewEncoder(rec).Encode(map[string]any{"props": map[string]any{}})
				}
				return rec
			}
			asakatest.CheckContract(report, p, serve, asakatest.ContractWrites(), asakatest.ContractAs("editor", func(req *http.Request) { req.Header.Set("X-Role", "editor") }))
			errors := strings.Join(report.errors, "\n")
			if tc.want == "" && errors != "" || tc.want != "" && !strings.Contains(errors, tc.want) {
				t.Fatalf("expected %q, got %s", tc.want, errors)
			}
			wantUploads := 1
			if tc.disabled || tc.noSample {
				wantUploads = 0
			}
			if uploads != wantUploads || creates != 1 || invalid != 1 {
				t.Fatalf("uploads=%d creates=%d invalid=%d", uploads, creates, invalid)
			}
			logs := strings.Join(report.logs, "\n")
			if tc.disabled && !strings.Contains(logs, "coverage gap: uploads_disabled") {
				t.Fatal(logs)
			}
			if tc.noSample && !strings.Contains(logs, "coverage gap: file_upload_no_sample") {
				t.Fatal(logs)
			}
			if uploads > 0 && (!strings.Contains(logs, "upload_accept_no_outside_sample") || !strings.Contains(logs, "upload_max_size_no_sample")) {
				t.Fatal(logs)
			}
			if !tc.disabled && !tc.noSample && !tc.uploadFailure && !tc.missingURL && !strings.Contains(logs, "uploaded /uploads/contract.txt") {
				t.Fatal(logs)
			}
		})
	}
}

func TestCheckContractUploadSaveProbes(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		bypassAccept, bypassSize, multiple bool
		want                               string
	}{
		{name: "enforced"},
		{name: "multiple", multiple: true},
		{name: "accept-bypassed", bypassAccept: true, want: "upload accept expected 422"},
		{name: "size-bypassed", bypassSize: true, want: "upload max_size expected 422"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := &contractReport{}
			panel := asaka.New("Test", "/admin").WithoutAuth()
			uploads, probes := 0, 0
			samples := map[string]any{
				"upload_file":          map[string]any{"name": "contract.txt", "mime": "text/plain", "base64": base64.StdEncoding.EncodeToString([]byte("Example\n"))},
				"upload_reject_file":   map[string]any{"name": "contract.pdf", "mime": "application/pdf", "base64": base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n"))},
				"upload_oversize_file": map[string]any{"name": "contract.txt", "mime": "text/plain", "base64": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x\n", 1024)))},
			}
			file := map[string]any{"name": "attachment", "type": "file_upload", "editable": true, "multiple": tc.multiple, "accept": "text/plain", "max_size_kb": 1, "upload_endpoint": "/admin/upload"}
			for name, value := range samples {
				file[name] = value
			}
			form := map[string]any{"fields": []any{map[string]any{"name": "title", "type": "text", "sample": "Example"}, file}, "initial": map[string]any{}}
			serve := func(req *http.Request) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				switch {
				case strings.HasSuffix(req.URL.Path, "manifest.json"):
					_ = json.NewEncoder(rec).Encode(map[string]any{"version": "2", "routes": []any{map[string]any{"name": "records-create", "kind": "resource_create", "path": "/admin/records/create", "asaka_form": form}}})
				case req.URL.Path == "/admin/upload":
					uploads++
					if err := req.ParseMultipartForm(4096); err != nil {
						t.Fatal(err)
					}
					uploaded, header, err := req.FormFile("file")
					if err != nil {
						t.Fatal(err)
					}
					defer uploaded.Close()
					data, err := io.ReadAll(uploaded)
					if err != nil {
						t.Fatal(err)
					}
					kind := "good"
					if header.Filename == "contract.pdf" {
						kind = "accept"
					} else if len(data) > 1024 {
						kind = "max_size"
					}
					if kind != "good" && req.FormValue("max_size_kb") != "20480" {
						t.Fatal("probe did not override client size limit")
					}
					_ = json.NewEncoder(rec).Encode(map[string]any{"url": "/uploads/asaka/" + kind + "_contract.txt"})
				case req.Method == http.MethodPost:
					var payload map[string]any
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if payload["title"] != "Example" {
						t.Fatalf("invalid companion fields: %v", payload)
					}
					value := payload["attachment"]
					if tc.multiple {
						list, ok := value.([]any)
						if !ok || len(list) != 1 {
							t.Fatal(payload)
						}
						value = list[0]
					}
					switch value {
					case "/uploads/asaka/accept_contract.txt":
						probes++
						if !tc.bypassAccept {
							rec.WriteHeader(422)
						}
					case "/uploads/asaka/max_size_contract.txt":
						probes++
						if !tc.bypassSize {
							rec.WriteHeader(422)
						}
					case "/uploads/asaka/good_contract.txt":
					default:
						t.Fatalf("unexpected sample: %v", payload)
					}
				default:
					_ = json.NewEncoder(rec).Encode(map[string]any{"props": map[string]any{}})
				}
				return rec
			}
			asakatest.CheckContract(report, panel, serve, asakatest.ContractWrites())
			errors := strings.Join(report.errors, "\n")
			if tc.want == "" && errors != "" || tc.want != "" && !strings.Contains(errors, tc.want) {
				t.Fatalf("want %q, got %s", tc.want, errors)
			}
			if uploads != 3 || probes != 2 {
				t.Fatalf("uploads=%d probes=%d", uploads, probes)
			}
			logs := strings.Join(report.logs, "\n")
			for _, name := range []string{"good", "accept", "max_size"} {
				if !strings.Contains(logs, "uploaded /uploads/asaka/"+name+"_contract.txt") {
					t.Fatal(logs)
				}
			}
		})
	}
}

func TestCheckContractUploadProbesOnPanel(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	panel := contractPanel()
	panel.Resources[0].FormSchema[1] = asaka.FileUploadInput("guard", "Attachment").WithAccept("text/plain").WithMaxSizeKB(1).Node()
	serve, _ := contractDatabase(t, panel)
	uploaded := []string{}
	t.Cleanup(func() {
		for _, name := range uploaded {
			_ = os.Remove(filepath.Join("storage/app/private/asaka/uploads/admin", name))
		}
	})
	report := &contractReport{}
	asakatest.CheckContract(report, panel, func(req *http.Request) *httptest.ResponseRecorder {
		response := serve(req)
		if req.URL.Path == "/admin/upload" && response.Code == 200 {
			var result struct{ URL string }
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			uploaded = append(uploaded, filepath.Base(result.URL))
		}
		return response
	}, asakatest.ContractWrites())
	if len(report.errors) != 0 {
		t.Fatal(report.errors)
	}
	if len(uploaded) != 3 {
		t.Fatalf("uploaded=%v logs=%v", uploaded, report.logs)
	}
	for _, name := range uploaded {
		if !strings.Contains(strings.Join(report.logs, "\n"), "uploaded /admin/uploads/"+name) {
			t.Fatal(report.logs)
		}
	}
}

func TestCheckContractReactiveAndNestedResponses(t *testing.T) {
	for _, broken := range []string{"", "search", "options", "updates", "nested"} {
		t.Run("broken_"+broken, func(t *testing.T) {
			report := &contractReport{}
			file := func(ext string) map[string]any {
				return map[string]any{"name": "contract." + ext, "mime": "text/plain", "base64": "RXhhbXBsZQo="}
			}
			fields := []any{
				map[string]any{"name": "owner", "type": "belongs_to", "sample": "7", "editable": true, "search_endpoint": "/admin/records/_api/options/owner", "search_sample": map[string]any{"query": "All", "value": "7", "label": "Allowed"}},
				map[string]any{"name": "city", "type": "select", "sample": "tokyo", "options": []string{"tokyo"}, "options_from": "resolver"},
				map[string]any{"name": "title", "type": "text", "sample": "Example", "live_update": true},
				map[string]any{"name": "slug", "type": "text", "sample": "example"},
				map[string]any{"name": "items", "type": "repeater", "children": []any{map[string]any{"name": "file", "type": "file_upload", "accept": "image/png", "upload_endpoint": "/admin/upload", "upload_file": file("png"), "upload_reject_file": file("txt"), "row_sample": map[string]any{"title": "Valid row"}}}},
			}
			searches, liveCalls, nestedValid := 0, 0, 0
			serve := func(req *http.Request) *httptest.ResponseRecorder {
				if req.Header.Get("X-Role") != "clerk" {
					t.Error("missing role session")
				}
				rec := httptest.NewRecorder()
				switch {
				case strings.HasSuffix(req.URL.Path, "manifest.json"):
					_ = json.NewEncoder(rec).Encode(map[string]any{"version": "3", "routes": []any{map[string]any{"name": "records-create", "kind": "resource_create", "path": "/admin/records/create", "asaka_form": map[string]any{"live_endpoint": "/admin/records/live", "fields": fields, "initial": map[string]any{}}}}})
				case strings.Contains(req.URL.Path, "/_api/options/"):
					searches++
					if req.URL.Query().Get("q") != "All" {
						t.Fatal(req.URL)
					}
					value := "7"
					if broken == "search" {
						value = "8"
					}
					_ = json.NewEncoder(rec).Encode(map[string]any{"options": []any{map[string]any{"value": value, "label": "Allowed"}}})
				case strings.HasSuffix(req.URL.Path, "/live"):
					liveCalls++
					var body struct {
						Changed string `json:"changed_field"`
						State   map[string]any
					}
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					value := "tokyo"
					if broken == "options" {
						value = "osaka"
					}
					updates := map[string]any{}
					if body.Changed != "" {
						updates["slug"] = "example"
						if broken == "updates" {
							updates["missing"] = "lost"
						}
					}
					_ = json.NewEncoder(rec).Encode(map[string]any{"updates": updates, "options": map[string]any{"city": []any{map[string]any{"value": value}}}})
				case req.URL.Path == "/admin/upload":
					uploaded, header, err := req.FormFile("file")
					if err != nil {
						t.Fatal(err)
					}
					_ = uploaded.Close()
					_ = json.NewEncoder(rec).Encode(map[string]any{"url": "/uploads/asaka/probe_" + header.Filename})
				case req.Method == "POST":
					var body map[string]any
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					if body["owner"] == float64(2147483000) {
						rec.WriteHeader(422)
						return rec
					}
					if rows, ok := body["items"].([]any); ok && len(rows) > 0 {
						row := rows[0].(map[string]any)
						if strings.HasSuffix(fmt.Sprint(row["file"]), ".txt") && broken != "nested" {
							rec.WriteHeader(422)
							return rec
						}
						if strings.HasSuffix(fmt.Sprint(row["file"]), ".png") {
							nestedValid++
						}
					}
					rec.WriteHeader(201)
				default:
					_ = json.NewEncoder(rec).Encode(map[string]any{"props": map[string]any{}})
				}
				return rec
			}
			p := asaka.New("Test", "/admin").WithoutAuth()
			asakatest.CheckContract(report, p, serve, asakatest.ContractWrites(), asakatest.ContractAs("clerk", func(req *http.Request) { req.Header.Set("X-Role", "clerk") }))
			if searches != 1 || liveCalls != 2 || nestedValid != 1 {
				t.Fatalf("search=%d live=%d nested=%d", searches, liveCalls, nestedValid)
			}
			want := map[string]string{"search": "search endpoint did not return sample", "options": "live options differ", "updates": "sets a field the form does not have", "nested": "nested upload accept expected 422"}[broken]
			errors := strings.Join(report.errors, "\n")
			if broken == "" && len(report.errors) > 0 {
				t.Fatal(errors)
			}
			if broken != "" && !strings.Contains(errors, want) {
				t.Fatalf("want %q: %s", want, errors)
			}
		})
	}
}

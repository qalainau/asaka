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

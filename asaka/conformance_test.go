package asaka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// jsonSchemaValidator is a lightweight Draft 2020-12 JSON Schema validator for
// validating conformance fixtures and HTTP responses against contract/contract.schema.json.
type jsonSchemaValidator struct {
	root map[string]any
	defs map[string]any
}

func loadContractSchema(t *testing.T) *jsonSchemaValidator {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "contract", "contract.schema.json"))
	if err != nil {
		t.Fatalf("read contract/contract.schema.json: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("parse contract/contract.schema.json: %v", err)
	}
	defs, _ := root["$defs"].(map[string]any)
	return &jsonSchemaValidator{root: root, defs: defs}
}

func (v *jsonSchemaValidator) validateDef(t *testing.T, defName string, value any) {
	t.Helper()
	schema, ok := v.defs[defName].(map[string]any)
	if !ok {
		t.Fatalf("contract schema missing $defs/%s", defName)
	}
	if err := v.validate(schema, value, "$"); err != nil {
		b, _ := json.MarshalIndent(value, "", "  ")
		t.Fatalf("schema validation failed for %s: %v\npayload:\n%s", defName, err, string(b))
	}
}

func (v *jsonSchemaValidator) validate(schema map[string]any, value any, path string) error {
	if schema == nil || len(schema) == 0 {
		return nil
	}
	if ref, ok := schema["$ref"].(string); ok {
		const prefix = "#/$defs/"
		if !strings.HasPrefix(ref, prefix) {
			return fmt.Errorf("%s: unsupported $ref %q", path, ref)
		}
		target, ok := v.defs[strings.TrimPrefix(ref, prefix)].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: unresolved $ref %q", path, ref)
		}
		return v.validate(target, value, path)
	}
	if anyOf, ok := schema["anyOf"].([]any); ok {
		var errs []string
		for _, branch := range anyOf {
			bs, _ := branch.(map[string]any)
			if err := v.validate(bs, value, path); err == nil {
				return nil
			} else {
				errs = append(errs, err.Error())
			}
		}
		return fmt.Errorf("%s: did not match anyOf (%s)", path, strings.Join(errs, "; "))
	}
	if c, hasConst := schema["const"]; hasConst {
		if !reflect.DeepEqual(value, c) {
			return fmt.Errorf("%s: expected const %#v, got %#v", path, c, value)
		}
	}
	if enumList, ok := schema["enum"].([]any); ok {
		matched := false
		for _, e := range enumList {
			if reflect.DeepEqual(value, e) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: value %#v not in enum %v", path, value, enumList)
		}
	}
	if typ, ok := schema["type"].(string); ok {
		switch typ {
		case "null":
			if value != nil {
				return fmt.Errorf("%s: expected null, got %T", path, value)
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s: expected boolean, got %T", path, value)
			}
		case "string":
			if _, ok := value.(string); !ok {
				return fmt.Errorf("%s: expected string, got %T", path, value)
			}
		case "number":
			if _, ok := value.(float64); !ok {
				return fmt.Errorf("%s: expected number, got %T", path, value)
			}
		case "array":
			arr, ok := value.([]any)
			if !ok {
				return fmt.Errorf("%s: expected array, got %T", path, value)
			}
			if itemSchema, ok := schema["items"].(map[string]any); ok {
				for i, item := range arr {
					if err := v.validate(itemSchema, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
						return err
					}
				}
			}
		case "object":
			obj, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: expected object, got %T", path, value)
			}
			if req, ok := schema["required"].([]any); ok {
				for _, r := range req {
					key, _ := r.(string)
					if _, exists := obj[key]; !exists {
						return fmt.Errorf("%s: missing required property %q", path, key)
					}
				}
			}
			props, _ := schema["properties"].(map[string]any)
			addl := schema["additionalProperties"]
			for k, val := range obj {
				if ps, ok := props[k].(map[string]any); ok {
					if err := v.validate(ps, val, path+"."+k); err != nil {
						return err
					}
					continue
				}
				switch ap := addl.(type) {
				case bool:
					if !ap {
						return fmt.Errorf("%s: unexpected property %q", path, k)
					}
				case map[string]any:
					if err := v.validate(ap, val, path+"."+k); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func TestConformanceExpressions(t *testing.T) {
	validator := loadContractSchema(t)
	raw, err := os.ReadFile(filepath.Join("..", "contract", "conformance", "expressions.json"))
	if err != nil {
		t.Fatalf("read expressions.json: %v", err)
	}
	var fixture struct {
		Suite string `json:"suite"`
		Cases []struct {
			Name     string          `json:"name"`
			Expr     json.RawMessage `json:"expr"`
			State    map[string]any  `json:"state"`
			Expected any             `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse expressions.json: %v", err)
	}

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var exprObj any
			if err := json.Unmarshal(tc.Expr, &exprObj); err != nil {
				t.Fatalf("unmarshal expr raw: %v", err)
			}
			validator.validateDef(t, "Expression", exprObj)

			var expr Expression
			if err := json.Unmarshal(tc.Expr, &expr); err != nil {
				t.Fatalf("unmarshal Expression: %v", err)
			}
			// Round-trip marshal must also satisfy Expression schema.
			remarshaled, err := json.Marshal(expr)
			if err != nil {
				t.Fatalf("marshal Expression: %v", err)
			}
			var rtObj any
			_ = json.Unmarshal(remarshaled, &rtObj)
			validator.validateDef(t, "Expression", rtObj)

			got := expr.Eval(tc.State)
			if !exprEqual(got, tc.Expected) {
				t.Fatalf("Eval() = %#v (%T), want %#v (%T)", got, got, tc.Expected, tc.Expected)
			}
		})
	}
}

func TestConformanceTypedFormsAndNullConvention(t *testing.T) {
	validator := loadContractSchema(t)
	raw, err := os.ReadFile(filepath.Join("..", "contract", "conformance", "typed_forms.json"))
	if err != nil {
		t.Fatalf("read typed_forms.json: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Name                string         `json:"name"`
			Submitted           map[string]any `json:"submitted"`
			ExpectedStatus      int            `json:"expected_status"`
			ExpectedBound       map[string]any `json:"expected_bound"`
			ExpectedErrorFields []string       `json:"expected_error_fields"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse typed_forms.json: %v", err)
	}

	type SettingsForm struct {
		SiteName        string  `json:"site_name"`
		SupportEmail    *string `json:"support_email"`
		MaxSeats        *int64  `json:"max_seats"`
		MaintenanceMode bool    `json:"maintenance_mode"`
	}

	// Verify FillUsing encodes nil pointers as explicit null.
	filled, err := FillUsing(func(ctx context.Context) (SettingsForm, error) {
		return SettingsForm{SiteName: "Asaka", SupportEmail: nil, MaxSeats: nil, MaintenanceMode: false}, nil
	})(context.Background())
	if err != nil {
		t.Fatalf("FillUsing failed: %v", err)
	}
	if v, ok := filled["support_email"]; !ok || v != nil {
		t.Fatalf("FillUsing support_email = %#v (ok=%v), want nil", v, ok)
	}
	if v, ok := filled["max_seats"]; !ok || v != nil {
		t.Fatalf("FillUsing max_seats = %#v (ok=%v), want nil", v, ok)
	}

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var bound SettingsForm
			page := &Page{
				Slug:  "typed-settings",
				Title: "Typed Settings",
				FormSchema: Schema(
					TextInput("site_name", "Site Name").MakeRequired().Node(),
					TextInput("support_email", "Support Email").Node(),
					TextInput("max_seats", "Max Seats").Node(),
					ToggleInput("maintenance_mode", "Maintenance Mode").Node(),
				),
			}
			PageSubmitUsing(page, func(ctx context.Context, input SettingsForm) (string, error) {
				bound = input
				return "Saved", nil
			})

			p := New("Admin", "/admin").WithoutAuth().RegisterPages(page)
			h := mountTestKernel(t, p)

			body, _ := json.Marshal(tc.Submitted)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/admin/pages/typed-settings", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rec, req)

			if rec.Code != tc.ExpectedStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.ExpectedStatus, rec.Body.String())
			}

			if tc.ExpectedStatus == http.StatusUnprocessableEntity {
				var respObj map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &respObj); err != nil {
					t.Fatalf("unmarshal 422 response: %v", err)
				}
				validator.validateDef(t, "ValidationErrorResponse", respObj)
				errs, _ := respObj["errors"].(map[string]any)
				for _, field := range tc.ExpectedErrorFields {
					if _, ok := errs[field]; !ok {
						t.Fatalf("expected error on field %q, got %v", field, errs)
					}
				}
				return
			}

			gotMap, err := StructToFormState(bound)
			if err != nil {
				t.Fatalf("StructToFormState: %v", err)
			}
			// Compare via JSON round-trip so int64 and float64 align cleanly.
			gotJSON, _ := json.Marshal(gotMap)
			wantJSON, _ := json.Marshal(tc.ExpectedBound)
			var gotNorm, wantNorm any
			_ = json.Unmarshal(gotJSON, &gotNorm)
			_ = json.Unmarshal(wantJSON, &wantNorm)
			if !reflect.DeepEqual(gotNorm, wantNorm) {
				t.Fatalf("bound struct = %s, want %s", string(gotJSON), string(wantJSON))
			}
		})
	}
}

func TestConformanceLockResolution(t *testing.T) {
	validator := loadContractSchema(t)
	raw, err := os.ReadFile(filepath.Join("..", "contract", "conformance", "lock_resolution.json"))
	if err != nil {
		t.Fatalf("read lock_resolution.json: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Name              string          `json:"name"`
			Schema            json.RawMessage `json:"schema"`
			Submitted         map[string]any  `json:"submitted"`
			ExpectedStatus    int             `json:"expected_status"`
			ExpectedReason    string          `json:"expected_reason"`
			ExpectedSanitized map[string]any  `json:"expected_sanitized"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse lock_resolution.json: %v", err)
	}

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var rawNodes []any
			if err := json.Unmarshal(tc.Schema, &rawNodes); err != nil {
				t.Fatalf("unmarshal schema raw: %v", err)
			}
			for _, rn := range rawNodes {
				validator.validateDef(t, "SchemaNode", rn)
			}

			var nodes []SchemaNode
			if err := json.Unmarshal(tc.Schema, &nodes); err != nil {
				t.Fatalf("unmarshal SchemaNode slice: %v", err)
			}

			var captured map[string]any
			page := &Page{
				Slug:       "lock-test",
				Title:      "Lock Test",
				FormSchema: nodes,
				OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
					captured = data
					return "Saved", nil
				},
			}
			p := New("Admin", "/admin").WithoutAuth().RegisterPages(page)
			h := mountTestKernel(t, p)

			body, _ := json.Marshal(tc.Submitted)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/admin/pages/lock-test", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rec, req)

			if rec.Code != tc.ExpectedStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.ExpectedStatus, rec.Body.String())
			}

			if tc.ExpectedStatus == http.StatusUnprocessableEntity {
				var respObj map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &respObj); err != nil {
					t.Fatalf("unmarshal 422 body: %v", err)
				}
				validator.validateDef(t, "LockResolutionErrorResponse", respObj)
				if respObj["reason"] != tc.ExpectedReason {
					t.Fatalf("reason = %v, want %q", respObj["reason"], tc.ExpectedReason)
				}
				return
			}

			if !reflect.DeepEqual(captured, tc.ExpectedSanitized) {
				t.Fatalf("captured = %#v, want %#v", captured, tc.ExpectedSanitized)
			}
		})
	}
}

func TestConformanceSavedWithoutReload(t *testing.T) {
	validator := loadContractSchema(t)
	raw, err := os.ReadFile(filepath.Join("..", "contract", "conformance", "saved_without_reload.json"))
	if err != nil {
		t.Fatalf("read saved_without_reload.json: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Name           string         `json:"name"`
			Submitted      map[string]any `json:"submitted"`
			ExpectedStatus int            `json:"expected_status"`
			ExpectedBody   map[string]any `json:"expected_body"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse saved_without_reload.json: %v", err)
	}

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			saved := false
			page := &Page{
				Slug:  "reload-fail",
				Title: "Reload Fail",
				FormSchema: Schema(
					TextInput("site_name", "Site Name").MakeRequired().Node(),
				),
				LoadState: func(ctx context.Context) (map[string]any, error) {
					if saved {
						return nil, errors.New("read replica unavailable")
					}
					return map[string]any{"site_name": "Initial"}, nil
				},
				OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
					saved = true
					return "Settings saved", nil
				},
			}
			p := New("Admin", "/admin").WithoutAuth().RegisterPages(page)
			h := mountTestKernel(t, p)

			body, _ := json.Marshal(tc.Submitted)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/admin/pages/reload-fail", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rec, req)

			if rec.Code != tc.ExpectedStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.ExpectedStatus, rec.Body.String())
			}
			var respObj map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &respObj); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			validator.validateDef(t, "SavedWithoutReloadResponse", respObj)
			for k, want := range tc.ExpectedBody {
				if respObj[k] != want {
					t.Fatalf("resp[%q] = %#v, want %#v", k, respObj[k], want)
				}
			}
		})
	}
}

func TestActionTypedSubmitUsingAndExpressions(t *testing.T) {
	type ApproveInput struct {
		Reason *string `json:"reason"`
		Limit  *int64  `json:"limit"`
	}

	var got ApproveInput
	page := &Page{
		Slug:  "approvals",
		Title: "Approvals",
		HeaderActions: []Action{
			NewAction("approve", "Approve").
				WithForm(
					TextInput("reason", "Reason").Node(),
					TextInput("limit", "Limit").Node(),
				).
				WithFillForm(ActionFillUsing(func(ctx context.Context, record map[string]any) (ApproveInput, error) {
					lim := int64(100)
					return ApproveInput{Reason: nil, Limit: &lim}, nil
				})).
				WithRunForm(ActionSubmitUsing(func(ctx context.Context, ids []int64, input ApproveInput) (string, error) {
					got = input
					return "Approved", nil
				})),
		},
	}

	p := New("Admin", "/admin").WithoutAuth().RegisterPages(page)
	h := mountTestKernel(t, p)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/pages/approvals/actions/approve", strings.NewReader(`{"data":{"reason":"","limit":"42"}}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body=%s", rec.Code, rec.Body.String())
	}
	if got.Reason != nil {
		t.Fatalf("expected nil Reason for empty string, got %q", *got.Reason)
	}
	if got.Limit == nil || *got.Limit != 42 {
		t.Fatalf("expected Limit=42, got %v", got.Limit)
	}
}

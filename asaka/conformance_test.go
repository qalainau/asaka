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

func TestConformanceRepeaterOperations(t *testing.T) {
	validator := loadContractSchema(t)
	raw, err := os.ReadFile(filepath.Join("..", "contract", "conformance", "repeater_operations.json"))
	if err != nil {
		t.Fatalf("read repeater_operations.json: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Name               string           `json:"name"`
			Addable            *bool            `json:"addable"`
			Deletable          *bool            `json:"deletable"`
			Duplicable         *bool            `json:"duplicable"`
			Reorderable        *bool            `json:"reorderable"`
			Initial            []map[string]any `json:"initial"`
			Operation          json.RawMessage  `json:"operation"`
			ExpectedStatus     int              `json:"expected_status"`
			ExpectedCode       string           `json:"expected_code"`
			ExpectedLen        int              `json:"expected_len"`
			ExpectedIndex1Name string           `json:"expected_index_1_name"`
			ExpectedOrder      []string         `json:"expected_order"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse repeater_operations.json: %v", err)
	}

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var opRaw any
			_ = json.Unmarshal(tc.Operation, &opRaw)
			validator.validateDef(t, "RepeaterOperation", opRaw)

			rep := Repeater("items", "Items", TextInput("name", "Name").MakeRequired())
			if tc.Addable != nil {
				rep = rep.MakeAddable(*tc.Addable)
			}
			if tc.Deletable != nil {
				rep = rep.MakeDeletable(*tc.Deletable)
			}
			if tc.Duplicable != nil {
				rep = rep.MakeDuplicable(*tc.Duplicable)
			}
			if tc.Reorderable != nil {
				rep = rep.MakeReorderable(*tc.Reorderable)
			}

			p := New("Admin", "/admin").WithoutAuth().Register(&Resource{
				Slug:       "orders",
				Table:      "orders",
				FormSchema: Schema(rep.Node()),
			})
			h := mountTestKernel(t, p)

			var op RepeaterOperation
			_ = json.Unmarshal(tc.Operation, &op)
			reqBody, _ := json.Marshal(map[string]any{
				"changed_field": "items",
				"state":         map[string]any{"items": tc.Initial},
				"repeater_op":   op,
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/admin/orders/live", bytes.NewReader(reqBody))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rec, req)

			if rec.Code != tc.ExpectedStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.ExpectedStatus, rec.Body.String())
			}

			var respObj map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &respObj); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}

			if tc.ExpectedStatus == http.StatusUnprocessableEntity {
				validator.validateDef(t, "RepeaterOperationErrorResponse", respObj)
				if respObj["code"] != tc.ExpectedCode {
					t.Fatalf("code = %v, want %q", respObj["code"], tc.ExpectedCode)
				}
				return
			}

			validator.validateDef(t, "LiveUpdateResponse", respObj)
			rsRaw, _ := json.Marshal(respObj["repeater_state"])
			var rs RepeaterState
			_ = json.Unmarshal(rsRaw, &rs)

			if tc.ExpectedLen > 0 && len(rs.Order) != tc.ExpectedLen {
				t.Fatalf("len(order) = %d, want %d", len(rs.Order), tc.ExpectedLen)
			}
			if tc.ExpectedIndex1Name != "" {
				gotName := rs.Items[rs.Order[1]]["name"]
				if gotName != tc.ExpectedIndex1Name {
					t.Fatalf("order[1].name = %v, want %q", gotName, tc.ExpectedIndex1Name)
				}
			}
			if len(tc.ExpectedOrder) > 0 && !reflect.DeepEqual(rs.Order, tc.ExpectedOrder) {
				t.Fatalf("order = %v, want %v", rs.Order, tc.ExpectedOrder)
			}
		})
	}
}

func TestRepeaterKeyedValidationErrorsSurviveMutations(t *testing.T) {
	rep := Repeater("items", "Items", TextInput("name", "Name").MakeRequired())
	res := &Resource{FormSchema: Schema(rep.Node())}

	// Two rows: k1a2 is valid, k3f9 has missing required name.
	initial := []map[string]any{
		{"_key": "k1a2", "name": "Valid"},
		{"_key": "k3f9", "name": ""},
	}
	_, _, _, errs1 := extractFieldValuesIn(translator{}, res, map[string]any{"items": initial}, "create")
	if errs1["items.k3f9.name"] == "" {
		t.Fatalf("expected keyed error items.k3f9.name, got %v", errs1)
	}

	// Reorder so k3f9 moves from index 1 to index 0, and delete k1a2: error key stays items.k3f9.name.
	reordered, _, opErr := ApplyRepeaterOperation(rep, initial, RepeaterOperation{
		Field: "items",
		Op:    "reorder",
		Order: []string{"k3f9", "k1a2"},
	})
	if opErr != nil {
		t.Fatalf("reorder failed: %v", opErr)
	}
	afterDelete, _, opErr := ApplyRepeaterOperation(rep, reordered, RepeaterOperation{
		Field: "items",
		Op:    "delete",
		Key:   "k1a2",
	})
	if opErr != nil {
		t.Fatalf("delete failed: %v", opErr)
	}
	_, _, _, errs2 := extractFieldValuesIn(translator{}, res, map[string]any{"items": afterDelete.ToSlice()}, "create")
	if errs2["items.k3f9.name"] == "" {
		t.Fatalf("expected keyed error items.k3f9.name after reorder+delete, got %v", errs2)
	}
}

func TestConformanceHiddenSchemaComponentAndNodesPatch(t *testing.T) {
	validator := loadContractSchema(t)
	raw, err := os.ReadFile(filepath.Join("..", "contract", "conformance", "hidden_and_nodes.json"))
	if err != nil {
		t.Fatalf("read hidden_and_nodes.json: %v", err)
	}
	var fixture struct {
		Cases []struct {
			Name                string         `json:"name"`
			PreviousState       map[string]any `json:"previous_state"`
			State               map[string]any `json:"state"`
			ExpectedHiddenKey   string         `json:"expected_hidden_key"`
			ExpectedPlaceholder map[string]any `json:"expected_placeholder"`
			ExpectedVisibleKey  string         `json:"expected_visible_key"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse hidden_and_nodes.json: %v", err)
	}

	res := &Resource{
		Slug:  "docs",
		Table: "docs",
		FormSchema: Schema(
			TextInput("mode", "Mode").MakeLive().Node(),
			TextInput("internal_notes", "Secret Internal Notes").
				HiddenWhen(ExprEq(ExprState("mode"), ExprValue("minimal"))).
				Node(),
		),
	}
	p := New("Admin", "/admin").WithoutAuth().Register(res)
	h := mountTestKernel(t, p)

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			reqBody, _ := json.Marshal(map[string]any{
				"changed_field":  "mode",
				"previous_state": tc.PreviousState,
				"state":          tc.State,
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/admin/docs/live", bytes.NewReader(reqBody))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
			var respObj map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &respObj); err != nil {
				t.Fatalf("unmarshal live response: %v", err)
			}
			validator.validateDef(t, "LiveUpdateResponse", respObj)

			nodesMap, _ := respObj["nodes"].(map[string]any)
			if tc.ExpectedHiddenKey != "" {
				nodeVal, ok := nodesMap[tc.ExpectedHiddenKey]
				if !ok {
					t.Fatalf("expected nodes[%q], got %v", tc.ExpectedHiddenKey, nodesMap)
				}
				validator.validateDef(t, "HiddenSchemaComponent", nodeVal)
				if !reflect.DeepEqual(nodeVal, tc.ExpectedPlaceholder) {
					t.Fatalf("placeholder = %#v, want %#v", nodeVal, tc.ExpectedPlaceholder)
				}
				// Verify zero leakage of label or field metadata.
				serialized, _ := json.Marshal(nodeVal)
				if strings.Contains(string(serialized), "Secret Internal Notes") {
					t.Fatalf("hidden placeholder leaked label: %s", string(serialized))
				}
			}
			if tc.ExpectedVisibleKey != "" {
				nodeVal, ok := nodesMap[tc.ExpectedVisibleKey]
				if !ok {
					t.Fatalf("expected nodes[%q], got %v", tc.ExpectedVisibleKey, nodesMap)
				}
				validator.validateDef(t, "SchemaNode", nodeVal)
			}
		})
	}
}

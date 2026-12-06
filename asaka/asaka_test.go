package asaka

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/web"
)

func TestValidateFieldValue_Required(t *testing.T) {
	f := TextInput("order_number", "Order Number").MakeRequired()

	for _, raw := range []any{nil, "", "   "} {
		if _, errMsg := validateFieldValue(f, raw); errMsg == "" {
			t.Fatalf("expected required error for %#v, got empty", raw)
		}
	}

	val, errMsg := validateFieldValue(f, "  ORD-100  ")
	if errMsg != "" {
		t.Fatalf("unexpected error: %s", errMsg)
	}
	if val != "ORD-100" {
		t.Fatalf("expected trimmed value ORD-100, got %#v", val)
	}
}

func TestValidateFieldValue_NumberMinMaxAndInvalid(t *testing.T) {
	f := NumberInput("amount", "Amount").MakeRequired().WithMin(1).WithMax(10000)

	// Invalid number
	if _, errMsg := validateFieldValue(f, "not-a-number"); !strings.Contains(errMsg, "valid number") {
		t.Fatalf("expected invalid number error, got %q", errMsg)
	}

	// Below min (0)
	if _, errMsg := validateFieldValue(f, 0); !strings.Contains(errMsg, "at least 1") {
		t.Fatalf("expected min error for 0, got %q", errMsg)
	}

	// Below min (negative float64 from JSON)
	if _, errMsg := validateFieldValue(f, float64(-5)); !strings.Contains(errMsg, "at least 1") {
		t.Fatalf("expected min error for -5, got %q", errMsg)
	}

	// Above max
	if _, errMsg := validateFieldValue(f, 10001); !strings.Contains(errMsg, "at most 10000") {
		t.Fatalf("expected max error for 10001, got %q", errMsg)
	}

	// Boundary values pass
	for _, raw := range []any{1, float64(500), "10000"} {
		val, errMsg := validateFieldValue(f, raw)
		if errMsg != "" {
			t.Fatalf("expected valid value for %#v, got error %q", raw, errMsg)
		}
		if _, ok := val.(int64); !ok {
			t.Fatalf("expected int64 value, got %T", val)
		}
	}
}

func TestValidateFieldValue_StringRuneMinMax(t *testing.T) {
	f := TextInput("name", "Name").WithMin(3).WithMax(5)

	// Optional empty string passes
	if _, errMsg := validateFieldValue(f, ""); errMsg != "" {
		t.Fatalf("expected optional empty string to pass, got %q", errMsg)
	}

	// Too short (2 runes)
	if _, errMsg := validateFieldValue(f, "日本"); !strings.Contains(errMsg, "at least 3") {
		t.Fatalf("expected min rune length error, got %q", errMsg)
	}

	// Exactly 3 multi-byte runes passes
	if val, errMsg := validateFieldValue(f, "日本語"); errMsg != "" || val != "日本語" {
		t.Fatalf("expected 3-rune string to pass, got val=%#v err=%q", val, errMsg)
	}

	// Too long (6 runes)
	if _, errMsg := validateFieldValue(f, "あいうえおか"); !strings.Contains(errMsg, "at most 5") {
		t.Fatalf("expected max rune length error, got %q", errMsg)
	}
}

func TestValidateFieldValue_CustomValidator(t *testing.T) {
	f := TextInput("code", "Code").MakeRequired().WithValidator(func(val any) string {
		s, _ := val.(string)
		if !strings.HasPrefix(s, "ORD-") {
			return "Code must start with ORD-."
		}
		return ""
	})

	if _, errMsg := validateFieldValue(f, "INV-123"); errMsg != "Code must start with ORD-." {
		t.Fatalf("expected custom validator error, got %q", errMsg)
	}

	if val, errMsg := validateFieldValue(f, "ORD-999"); errMsg != "" || val != "ORD-999" {
		t.Fatalf("expected custom validator pass, got val=%#v err=%q", val, errMsg)
	}
}

func TestExtractFieldValues(t *testing.T) {
	res := &Resource{
		Fields: []Field{
			TextInput("order_number", "Order Number").MakeRequired(),
			NumberInput("amount", "Amount").MakeRequired().WithMin(1),
			TextInput("notes", "Notes").WithMax(10),
		},
	}

	_, _, _, errs := extractFieldValues(res, map[string]any{
		"order_number": "",
		"amount":       0,
		"notes":        "this string is way too long",
	})
	if len(errs) != 3 {
		t.Fatalf("expected 3 validation errors, got %d: %#v", len(errs), errs)
	}

	cols, placeholders, vals, errs := extractFieldValues(res, map[string]any{
		"order_number": "ORD-2026-0001",
		"amount":       float64(2500),
		"notes":        "ok",
	})
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %#v", errs)
	}
	if len(cols) != 3 || len(placeholders) != 3 || len(vals) != 3 {
		t.Fatalf("expected 3 cols/placeholders/vals, got %d/%d/%d", len(cols), len(placeholders), len(vals))
	}
	if vals[1] != int64(2500) {
		t.Fatalf("expected int64(2500), got %#v", vals[1])
	}
}

func TestPolicyDefaultsAndDeny(t *testing.T) {
	var defaultPolicy Policy
	if !defaultPolicy.AllowsView(nil) || !defaultPolicy.AllowsCreate(nil) || !defaultPolicy.AllowsUpdate(nil) || !defaultPolicy.AllowsDelete(nil) {
		t.Fatalf("expected zero-value Policy to allow all actions")
	}

	readOnly := Policy{
		CanView:   func(*web.Request) bool { return true },
		CanCreate: func(*web.Request) bool { return false },
		CanUpdate: func(*web.Request) bool { return false },
		CanDelete: func(*web.Request) bool { return false },
	}
	if !readOnly.AllowsView(nil) {
		t.Fatalf("expected AllowsView to be true")
	}
	if readOnly.AllowsCreate(nil) || readOnly.AllowsUpdate(nil) || readOnly.AllowsDelete(nil) {
		t.Fatalf("expected create/update/delete to be denied")
	}
}

func TestMultiTenantScoping(t *testing.T) {
	ctx := context.Background()
	res := &Resource{Slug: "orders", Table: "orders"}
	skipRes := &Resource{Slug: "plans", Table: "plans", SkipTenant: true}

	// 1. Unconfigured panel -> no-op
	p := New("Asaka", "/admin")
	where, args, nextIdx := p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, nil, 1)
	if len(where) != 1 || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no-op when TenantColumn is empty, got where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 2. Configured panel with active resolver
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(context.Context) (any, bool) {
		return int64(42), true
	}

	// With table alias
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, []any{}, 1)
	if len(where) != 2 || where[1] != `base."tenant_id" = $1` || len(args) != 1 || args[0] != int64(42) || nextIdx != 2 {
		t.Fatalf("unexpected aliased tenant where: where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// Without table alias, starting at argIdx=3
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "", []string{`"id" = $1`, `"status" = $2`}, []any{1, "pending"}, 3)
	if len(where) != 3 || where[2] != `"tenant_id" = $3` || len(args) != 3 || args[2] != int64(42) || nextIdx != 4 {
		t.Fatalf("unexpected unaliased tenant where: where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 3. SkipTenant resource -> no-op
	where, args, nextIdx = p.appendTenantWhere(ctx, skipRes, "base", []string{"1=1"}, nil, 1)
	if len(where) != 1 || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no-op for SkipTenant resource, got where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 4. Resolver returns (_, false) -> the tenant is not known: no rows
	p.TenantResolver = func(context.Context) (any, bool) {
		return nil, false
	}
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, nil, 1)
	if len(where) != 2 || where[1] != "1 = 0" || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no rows when resolver returns false, got where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 5. Resolver returns AllTenants -> no-op
	p.TenantResolver = func(context.Context) (any, bool) {
		return AllTenants, true
	}
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, nil, 1)
	if len(where) != 1 || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no-op for AllTenants, got where=%v args=%v idx=%d", where, args, nextIdx)
	}
}

func TestPanelGuardShortCircuit(t *testing.T) {
	calledNext := false
	p := New("Asaka", "/admin")
	p.Guard = func(*web.Request) *web.Response {
		return web.Abort(http.StatusUnauthorized)
	}

	wrapped := p.withGuard(func(*web.Request) *web.Response {
		calledNext = true
		return web.JSON(map[string]any{"ok": true})
	})

	resp := wrapped(nil)
	if resp == nil {
		t.Fatalf("expected guard response, got nil")
	}
	if calledNext {
		t.Fatalf("expected guard to short-circuit before calling handler")
	}
}

func TestBuildFilterWhere_RangeAndSelect(t *testing.T) {
	res := &Resource{
		Filters: []Filter{
			SelectFilter("status", "Status", []Option{{Value: "pending", Label: "Pending"}}),
			DateRangeFilter("due_date", "Due Date"),
			NumberRangeFilter("amount", "Amount"),
		},
	}

	q := url.Values{
		"filter_status":        {"shipped"},
		"filter_due_date_from": {"2026-12-01"},
		"filter_due_date_to":   {"2026-12-31"},
		"filter_amount_min":    {"10000"},
		"filter_amount_max":    {"15000"},
	}

	active, where, args, nextIdx := buildFilterWhere(res, q, []string{"1=1"}, []any{}, 1)

	if len(active) != 5 {
		t.Fatalf("expected 5 active filters, got %d: %#v", len(active), active)
	}
	if nextIdx != 6 {
		t.Fatalf("expected nextIdx=6, got %d", nextIdx)
	}
	if len(where) != 6 || len(args) != 5 {
		t.Fatalf("unexpected where/args length: where=%v args=%v", where, args)
	}
	if where[1] != `base."status" = $1` || args[0] != "shipped" {
		t.Fatalf("unexpected status filter: %s / %#v", where[1], args[0])
	}
	if where[2] != `base."due_date" >= $2` || args[1] != "2026-12-01" {
		t.Fatalf("unexpected date from filter: %s / %#v", where[2], args[1])
	}
	if where[3] != `base."due_date" <= $3` || args[2] != "2026-12-31" {
		t.Fatalf("unexpected date to filter: %s / %#v", where[3], args[2])
	}
	if where[4] != `base."amount" >= $4` || args[3] != float64(10000) {
		t.Fatalf("unexpected number min filter: %s / %#v", where[4], args[3])
	}
	if where[5] != `base."amount" <= $5` || args[4] != float64(15000) {
		t.Fatalf("unexpected number max filter: %s / %#v", where[5], args[4])
	}

	// Non-numeric range values should be safely ignored
	badQ := url.Values{
		"filter_amount_min": {"not-a-number"},
		"filter_amount_max": {"5000"},
	}
	active2, where2, args2, nextIdx2 := buildFilterWhere(res, badQ, []string{"1=1"}, []any{}, 1)
	if len(active2) != 1 || len(where2) != 2 || len(args2) != 1 || nextIdx2 != 2 {
		t.Fatalf("expected invalid min to be ignored, got active=%v where=%v args=%v idx=%d", active2, where2, args2, nextIdx2)
	}
}

func TestFindAction_RowAndBulk(t *testing.T) {
	var ranIDs []int64
	res := &Resource{
		RowActions: []Action{
			{
				Name:  "mark_shipped",
				Label: "Mark Shipped",
				Tone:  "sky",
				Run: func(_ context.Context, ids []int64) (string, error) {
					ranIDs = append(ranIDs, ids...)
					return "shipped ok", nil
				},
			},
		},
		BulkActions: []Action{
			{
				Name:  "bulk_complete",
				Label: "Mark Completed",
				Tone:  "emerald",
				Run: func(_ context.Context, ids []int64) (string, error) {
					return "completed ok", nil
				},
			},
		},
	}

	rowAct, isHeader := findAction(res, "mark_shipped")
	if rowAct == nil || isHeader || rowAct.Label != "Mark Shipped" {
		t.Fatalf("expected to find row action mark_shipped, got %#v", rowAct)
	}
	msg, err := rowAct.Run(context.Background(), []int64{42})
	if err != nil || msg != "shipped ok" || len(ranIDs) != 1 || ranIDs[0] != 42 {
		t.Fatalf("unexpected row action result: msg=%q err=%v ids=%v", msg, err, ranIDs)
	}

	bulkAct, isHeader := findAction(res, "bulk_complete")
	if bulkAct == nil || isHeader || bulkAct.Tone != "emerald" {
		t.Fatalf("expected to find bulk action bulk_complete, got %#v", bulkAct)
	}

	if missing, _ := findAction(res, "nonexistent"); missing != nil {
		t.Fatalf("expected nil for unknown action, got %#v", missing)
	}
}

func TestParseCSVRows_HeadersBOMAndCap(t *testing.T) {
	res := &Resource{
		Fields: []Field{
			TextInput("order_number", "Order Number").MakeRequired(),
			NumberInput("amount", "Amount (USD)").MakeRequired().WithMin(1),
			TextInput("status", "Status").WithDefault("pending"),
		},
	}

	// Header matches both Label ("Order Number") and Name ("amount"), with UTF-8 BOM and blank line
	csvData := "\xEF\xBB\xBFOrder Number,amount\nORD-1,1200\n\nORD-2,2400\nORD-3,3600\n"
	rows, skipped, err := parseCSVRows(res, strings.NewReader(csvData), 2)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows (capped at maxRows=2), got %d", len(rows))
	}
	if skipped != 1 {
		t.Fatalf("expected 1 skipped row due to cap, got %d", skipped)
	}
	if rows[0]["order_number"] != "ORD-1" || rows[0]["amount"] != "1200" || rows[0]["status"] != "pending" {
		t.Fatalf("unexpected first parsed row: %#v", rows[0])
	}

	// Unmatched headers should return an error
	if _, _, err := parseCSVRows(res, strings.NewReader("foo,bar\n1,2\n"), 10); err == nil {
		t.Fatalf("expected error when no headers match resource fields")
	}
}

func TestColumnSummarizeFluents(t *testing.T) {
	sumCol := MoneyColumn("amount", "Amount").SummarizeSum()
	if sumCol.Summarize != "sum" {
		t.Fatalf("expected Summarize=sum, got %q", sumCol.Summarize)
	}
	avgCol := MoneyColumn("amount", "Amount").SummarizeAvg()
	if avgCol.Summarize != "avg" {
		t.Fatalf("expected Summarize=avg, got %q", avgCol.Summarize)
	}
}

func TestSchemaTree_EffectiveFieldsOrderAndFallback(t *testing.T) {
	treeRes := &Resource{
		FormSchema: Schema(
			Tabs(
				Tab("Order Details",
					Grid(2,
						TextInput("order_number", "Order Number").MakeRequired().Node(),
						BelongsToSelect("customer_id", "Customer", "customers", "company_name").MakeRequired().Node(),
					),
					Section("Pricing",
						NumberInput("amount", "Amount").MakeRequired().WithMin(1).Node(),
					).WithDescription("Order total").WithColumns(2),
				),
				Tab("Delivery & Notes",
					FieldNode(DateInput("due_date", "Due Date")).VisibleWhen("status", "!=", "cancelled"),
					TextareaInput("notes", "Notes").Node(),
				),
			),
		),
	}

	got := treeRes.EffectiveFields()
	wantNames := []string{"order_number", "customer_id", "amount", "due_date", "notes"}
	if len(got) != len(wantNames) {
		t.Fatalf("expected %d effective fields, got %d", len(wantNames), len(got))
	}
	for i, want := range wantNames {
		if got[i].Name != want {
			t.Fatalf("effective field[%d]: want %q, got %q", i, want, got[i].Name)
		}
	}

	// Fallback to flat Fields when FormSchema is empty
	flatRes := &Resource{
		Fields: []Field{
			TextInput("company_name", "Company Name"),
			EmailInput("email", "Email"),
		},
	}
	flatGot := flatRes.EffectiveFields()
	if len(flatGot) != 2 || flatGot[0].Name != "company_name" || flatGot[1].Name != "email" {
		t.Fatalf("unexpected flat EffectiveFields fallback: %#v", flatGot)
	}
}

func TestSchemaTree_VisibleWhenJSONSerialization(t *testing.T) {
	nodes := Schema(
		Tabs(
			Tab("Delivery & Notes",
				DateInput("due_date", "Due Date").Node().VisibleWhen("status", "!=", "cancelled"),
				TextareaInput("notes", "Notes").Node(),
			),
		),
	)

	raw, err := json.Marshal(nodes)
	if err != nil {
		t.Fatalf("failed to marshal SchemaNode tree: %v", err)
	}
	jsonStr := string(raw)
	if !strings.Contains(jsonStr, `"kind":"tabs"`) {
		t.Fatalf("expected tabs node in JSON, got %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"visible_when":{"field":"status","op":"!=","value":"cancelled"}`) {
		t.Fatalf("expected visible_when condition in JSON, got %s", jsonStr)
	}
}

func TestSchemaTree_ExtractFieldValuesFromFormSchema(t *testing.T) {
	res := &Resource{
		FormSchema: Schema(
			Tabs(
				Tab("Main",
					Grid(2,
						TextInput("order_number", "Order Number").MakeRequired().Node(),
						NumberInput("amount", "Amount").MakeRequired().WithMin(10).Node(),
					),
				),
				Tab("Extra",
					Section("Details",
						TextInput("notes", "Notes").WithMax(20).Node().VisibleWhen("status", "!=", "cancelled"),
					),
				),
			),
		),
	}

	// Validation failure check
	_, _, _, errs := extractFieldValues(res, map[string]any{
		"order_number": "",
		"amount":       5,
		"notes":        "this note is definitely longer than twenty runes",
	})
	if len(errs) != 3 {
		t.Fatalf("expected 3 validation errors from FormSchema, got %d: %#v", len(errs), errs)
	}

	// Valid extraction check
	cols, placeholders, vals, errs := extractFieldValues(res, map[string]any{
		"order_number": "ORD-2026-8888",
		"amount":       float64(1500),
		"notes":        "leave at dock",
	})
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %#v", errs)
	}
	if len(cols) != 3 || len(placeholders) != 3 || len(vals) != 3 {
		t.Fatalf("expected 3 cols/placeholders/vals, got %d/%d/%d", len(cols), len(placeholders), len(vals))
	}
	if cols[0] != `"order_number"` || cols[1] != `"amount"` || cols[2] != `"notes"` {
		t.Fatalf("unexpected columns: %v", cols)
	}
	if vals[1] != int64(1500) {
		t.Fatalf("expected int64(1500), got %#v", vals[1])
	}
}

func TestRepeater_ExtractFieldValuesAndValidation(t *testing.T) {
	res := &Resource{
		FormSchema: Schema(
			Tabs(
				Tab("Line Items",
					Repeater("line_items", "Order Line Items",
						TextInput("sku", "SKU").MakeRequired(),
						TextInput("name", "Item Name").MakeRequired(),
						NumberInput("qty", "Qty").MakeRequired().WithMin(1),
						NumberInput("unit_price", "Unit Price ($)").MakeRequired().WithMin(0),
					).WithAddLabel("Add Line Item").Node(),
				),
			),
		),
	}

	// 1. Valid slice of maps serializes cleanly to JSON string
	cols, placeholders, vals, errs := extractFieldValues(res, map[string]any{
		"line_items": []any{
			map[string]any{"sku": "ALU-400", "name": "Aluminum Extrusion", "qty": float64(5), "unit_price": float64(120)},
			map[string]any{"sku": "ACC-200", "name": "Calibration Kit", "qty": "1", "unit_price": "80"},
		},
	})
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %#v", errs)
	}
	if len(cols) != 1 || cols[0] != `"line_items"` || placeholders[0] != "$1" {
		t.Fatalf("unexpected cols/placeholders: %v / %v", cols, placeholders)
	}
	jsonStr, ok := vals[0].(string)
	if !ok {
		t.Fatalf("expected JSON string value, got %T", vals[0])
	}
	var decoded []map[string]any
	if err := json.Unmarshal([]byte(jsonStr), &decoded); err != nil {
		t.Fatalf("failed to unmarshal serialized repeater JSON %q: %v", jsonStr, err)
	}
	if len(decoded) != 2 || decoded[0]["sku"] != "ALU-400" || decoded[0]["qty"] != float64(5) || decoded[1]["unit_price"] != float64(80) {
		t.Fatalf("unexpected decoded repeater rows: %#v", decoded)
	}

	// 2. Empty/nil defaults to "[]"
	_, _, emptyVals, emptyErrs := extractFieldValues(res, map[string]any{})
	if len(emptyErrs) != 0 {
		t.Fatalf("expected optional empty repeater to pass, got %#v", emptyErrs)
	}
	if emptyVals[0] != "[]" {
		t.Fatalf("expected empty repeater to default to \"[]\", got %#v", emptyVals[0])
	}

	// 3. Valid JSON string input also works
	_, _, strVals, strErrs := extractFieldValues(res, map[string]any{
		"line_items": `[{"sku":"BOLT-10","name":"Hex Bolt","qty":10,"unit_price":5}]`,
	})
	if len(strErrs) != 0 {
		t.Fatalf("expected JSON string repeater to pass, got %#v", strErrs)
	}
	if !strings.Contains(strVals[0].(string), `"BOLT-10"`) {
		t.Fatalf("expected BOLT-10 in serialized JSON, got %#v", strVals[0])
	}

	// 4. Subfield validation failure reports row index and message
	_, _, _, subErrs := extractFieldValues(res, map[string]any{
		"line_items": []any{
			map[string]any{"sku": "", "name": "Missing SKU", "qty": 2, "unit_price": 50},
		},
	})
	if !strings.Contains(subErrs["line_items"], "#1") || !strings.Contains(subErrs["line_items"], "SKU is required") {
		t.Fatalf("expected subfield required error for row #1, got %#v", subErrs)
	}

	// 5. MakeSearchable fluent sets Searchable=true
	sel := SelectInput("status", "Status", []Option{{Value: "pending", Label: "Pending"}}).MakeSearchable()
	if !sel.Searchable {
		t.Fatalf("expected MakeSearchable to set Searchable=true")
	}
}

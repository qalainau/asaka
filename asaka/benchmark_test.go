package asaka

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/web"
)

func BenchmarkExtractFieldValues(b *testing.B) {
	statusOpts := []Option{
		{Value: "pending", Label: "Pending"},
		{Value: "paid", Label: "Paid"},
		{Value: "shipped", Label: "Shipped"},
		{Value: "cancelled", Label: "Cancelled"},
	}

	res := &Resource{
		Slug:  "orders",
		Table: "orders",
		Fields: []Field{
			TextInput("order_number", "Order Number").MakeRequired().WithMin(3).WithMax(32),
			EmailInput("customer_email", "Customer Email").MakeRequired(),
			NumberInput("amount", "Amount").MakeRequired().WithMin(1).WithMax(1000000),
			SelectInput("status", "Status", statusOpts).MakeRequired(),
			ToggleInput("is_priority", "Priority"),
			DateInput("due_date", "Due Date"),
			TextareaInput("notes", "Notes").WithMax(500),
			TagsInput("tags", "Tags"),
			Repeater("line_items", "Line Items",
				TextInput("sku", "SKU").MakeRequired(),
				NumberInput("qty", "Qty").MakeRequired().WithMin(1),
				NumberInput("unit_price", "Unit Price").MakeRequired().WithMin(0),
			).MakeRequired(),
			KeyValueInput("metadata", "Metadata"),
		},
	}

	payload := map[string]any{
		"order_number":   "ORD-2026-0042",
		"customer_email": "buyer@example.com",
		"amount":         float64(48500),
		"status":         "paid",
		"is_priority":    true,
		"due_date":       "2026-12-31",
		"notes":          "Expedite shipment to Tokyo warehouse.",
		"tags":           []any{"enterprise", "q4", "priority", "japan"},
		"line_items": []any{
			map[string]any{"sku": "SKU-1001", "qty": float64(2), "unit_price": float64(12000)},
			map[string]any{"sku": "SKU-2040", "qty": float64(5), "unit_price": float64(3500)},
			map[string]any{"sku": "SKU-9005", "qty": float64(1), "unit_price": float64(7000)},
		},
		"metadata": map[string]any{
			"source":   "web",
			"campaign": "winter-launch",
			"region":   "ap-northeast-1",
			"rep":      "tanaka",
		},
	}

	cols, _, _, errs := extractFieldValues(res, payload)
	if len(errs) != 0 || len(cols) != 10 {
		b.Fatalf("unexpected validation result: cols=%d errs=%v", len(cols), errs)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cols, placeholders, vals, errs := extractFieldValues(res, payload)
		if len(errs) != 0 || len(cols) != 10 || len(placeholders) != 10 || len(vals) != 10 {
			b.Fatalf("unexpected result: cols=%d errs=%v", len(cols), errs)
		}
	}
}

func BenchmarkBuildFilterWhere(b *testing.B) {
	res := &Resource{
		Slug:        "orders",
		Table:       "orders",
		SoftDeletes: true,
		Filters: []Filter{
			SelectFilter("status", "Status", []Option{
				{Value: "pending", Label: "Pending"},
				{Value: "paid", Label: "Paid"},
			}),
			DateRangeFilter("created_at", "Created At"),
			NumberRangeFilter("amount", "Amount"),
			TernaryFilter("is_priority", "Priority", "Priority", "Standard"),
			CustomFilter("high_value", "High Value", `base."amount" >= $1 AND base."status" != $2`, 10000, "cancelled"),
		},
	}

	q := url.Values{
		"filter_status":          {"paid"},
		"filter_created_at_from": {"2026-01-01"},
		"filter_created_at_to":   {"2026-12-31"},
		"filter_amount_min":      {"500"},
		"filter_amount_max":      {"50000"},
		"filter_is_priority":     {"true"},
		"filter_high_value":      {"1"},
		"filter_trashed":         {"only"},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		active, where, args, nextIdx := buildFilterWhere(res, q, []string{"1=1"}, nil, 1)
		if len(active) == 0 || len(where) == 0 || len(args) == 0 || nextIdx <= 1 {
			b.Fatalf("unexpected filter output: active=%d where=%d args=%d nextIdx=%d", len(active), len(where), len(args), nextIdx)
		}
	}
}

func BenchmarkQuoteIdent(b *testing.B) {
	b.Run("Simple", func(b *testing.B) {
		b.ReportAllocs()
		var out string
		for i := 0; i < b.N; i++ {
			out = quoteIdent("order_items")
		}
		if out == "" {
			b.Fatal("empty output")
		}
	})

	b.Run("Escaped", func(b *testing.B) {
		b.ReportAllocs()
		var out string
		for i := 0; i < b.N; i++ {
			out = quoteIdent(`weird"col"name`)
		}
		if out == "" {
			b.Fatal("empty output")
		}
	})
}

func BenchmarkNeutralizeCSVCell(b *testing.B) {
	b.Run("Safe", func(b *testing.B) {
		b.ReportAllocs()
		var out string
		for i := 0; i < b.N; i++ {
			out = neutralizeCSVCell("Acme Corporation")
		}
		if out == "" {
			b.Fatal("empty output")
		}
	})

	b.Run("Formula", func(b *testing.B) {
		b.ReportAllocs()
		var out string
		for i := 0; i < b.N; i++ {
			out = neutralizeCSVCell("=SUM(A1:A10)")
		}
		if out == "" {
			b.Fatal("empty output")
		}
	})
}

func BenchmarkRebaseSQLPlaceholders(b *testing.B) {
	frag := `base."amount" >= $1 AND base."status" IN ($2, $3) AND base."tenant_id" = $4 AND base."created_at" >= $5`

	b.ReportAllocs()
	b.ResetTimer()
	var out string
	for i := 0; i < b.N; i++ {
		out = rebaseSQLPlaceholders(frag, 6)
	}
	if out == "" {
		b.Fatal("empty output")
	}
}

func BenchmarkParseCSVRows(b *testing.B) {
	res := &Resource{
		Slug:  "orders",
		Table: "orders",
		Fields: []Field{
			TextInput("order_number", "Order Number").MakeRequired(),
			EmailInput("customer_email", "Customer Email").MakeRequired(),
			NumberInput("amount", "Amount").MakeRequired(),
			SelectInput("status", "Status", []Option{
				{Value: "pending", Label: "Pending"},
				{Value: "paid", Label: "Paid"},
			}),
			DateInput("due_date", "Due Date"),
			TextareaInput("notes", "Notes"),
		},
	}

	var sb strings.Builder
	sb.WriteString("order_number,customer_email,amount,status,due_date,notes\n")
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&sb, "ORD-%04d,customer%d@example.com,%d,paid,2026-12-31,\"Order note for row %d\"\n", i, i, i*1500, i)
	}
	csvData := sb.String()

	rows, skipped, err := parseCSVRows(res, strings.NewReader(csvData), 500)
	if err != nil || len(rows) != 100 || skipped != 0 {
		b.Fatalf("unexpected parse setup: rows=%d skipped=%d err=%v", len(rows), skipped, err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows, _, err := parseCSVRows(res, strings.NewReader(csvData), 500)
		if err != nil || len(rows) != 100 {
			b.Fatalf("unexpected parse result: rows=%d err=%v", len(rows), err)
		}
	}
}

func BenchmarkEffectiveInfolist(b *testing.B) {
	statusOpts := []Option{
		{Value: "pending", Label: "Pending", Color: "amber"},
		{Value: "paid", Label: "Paid", Color: "emerald"},
	}

	res := &Resource{
		Slug:          "orders",
		Table:         "orders",
		SingularLabel: "Order",
		Columns: []Column{
			TextColumn("order_number", "Order Number").MakeCopyable(),
			BadgeColumn("status", "Status", statusOpts),
			MoneyColumn("amount", "Amount").WithPrefix("$"),
			DateColumn("created_at", "Created At"),
			BelongsToColumn("customer_id", "Customer", "customers", "name"),
			BooleanColumn("is_priority", "Priority"),
		},
		Fields: []Field{
			TextInput("order_number", "Order Number"),
			SelectInput("status", "Status", statusOpts),
			NumberInput("amount", "Amount"),
			ToggleInput("is_priority", "Priority"),
			ColorPickerInput("accent_color", "Accent Color"),
			KeyValueInput("metadata", "Metadata"),
			CodeEditorInput("raw_payload", "Raw Payload").WithLanguage("json"),
			TextareaInput("notes", "Notes"),
			DateInput("due_date", "Due Date"),
			BelongsToSelect("owner_id", "Owner", "users", "name"),
			PasswordInput("secret_token", "Secret Token"),
			HiddenInput("internal_ref"),
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	var nodes []InfolistNode
	for i := 0; i < b.N; i++ {
		nodes = res.EffectiveInfolist()
	}
	if len(nodes) == 0 {
		b.Fatal("empty infolist")
	}
}

func BenchmarkEvaluateRecordMeta(b *testing.B) {
	res := &Resource{
		Slug:  "orders",
		Table: "orders",
		Policy: Policy{
			CanView:   func(*web.Request) bool { return true },
			CanUpdate: func(*web.Request) bool { return true },
			CanDelete: func(*web.Request) bool { return true },
			CanViewRecord: func(_ *web.Request, rec map[string]any) bool {
				return rec["status"] != "archived"
			},
			CanUpdateRecord: func(_ *web.Request, rec map[string]any) bool {
				return rec["status"] != "locked"
			},
			CanDeleteRecord: func(_ *web.Request, rec map[string]any) bool {
				return rec["status"] == "pending"
			},
		},
		RowActions: []Action{
			NewAction("approve", "Approve").
				WithVisible(func(rec map[string]any) bool { return rec["status"] == "pending" }).
				WithDisabled(func(rec map[string]any) bool {
					amt, _ := rec["amount"].(int64)
					return amt <= 0
				}),
			NewAction("invoice", "Invoice").
				WithURLFunc(func(rec map[string]any) string {
					return fmt.Sprintf("/admin/orders/%v/invoice", rec["id"])
				}),
			NewAction("receipt", "Receipt").
				WithURL("/admin/orders/receipt"),
			NewAction("cancel", "Cancel").
				WithVisible(func(rec map[string]any) bool { return rec["status"] != "cancelled" }).
				WithDisabled(func(rec map[string]any) bool { return rec["status"] == "shipped" }),
		},
	}

	record := map[string]any{
		"id":     int64(42),
		"status": "pending",
		"amount": int64(25000),
	}

	b.ReportAllocs()
	b.ResetTimer()
	var meta map[string]any
	for i := 0; i < b.N; i++ {
		meta = res.evaluateRecordMeta(nil, record)
	}
	if len(meta) == 0 {
		b.Fatal("empty record meta")
	}
}

package asaka

import (
	"strings"
	"testing"
)

func colsMap(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

func TestValidatePanelAgainstSchema_ValidSchema(t *testing.T) {
	p := New("Admin", "/admin")
	p.TenantColumn = "tenant_id"
	p.Register(&Resource{
		Slug:          "orders",
		Table:         "orders",
		SoftDeletes:   true,
		ReorderColumn: "sort_order",
		Columns: []Column{
			TextColumn("order_number", "Order #"),
			BelongsToColumn("customer_id", "Customer", "customers", "name"),
		},
		FormSchema: Schema(
			Section("Main",
				TextInput("order_number", "Order #").Node(),
				BelongsToSelect("customer_id", "Customer", "customers", "name").Node(),
				TextInput("ephemeral_note", "Note").MakeDehydrated(false).Node(),
			),
		),
		Filters: []Filter{
			SelectFilter("status", "Status", nil),
			DateRangeFilter("created_at", "Created"),
			NumberRangeFilter("total_cents", "Total"),
			TernaryFilter("is_paid", "Paid", "Yes", "No"),
			CustomFilter("high_value", "High Value", `"total_cents" > 10000`),
			QueryBuilderFilter("qb", "Advanced",
				TextConstraint("order_number", "Order #"),
				NumberConstraint("total_cents", "Total"),
			),
		},
		Relations: []RelationTab{
			{
				Slug:       "items",
				Label:      "Items",
				Type:       "has_many",
				Table:      "order_items",
				ForeignKey: "order_id",
				Columns:    []Column{TextColumn("sku", "SKU")},
				Fields: []Field{
					TextInput("sku", "SKU"),
					TextInput("virtual_preview", "Preview").MakeDehydrated(false),
				},
			},
			{
				Slug:            "tags",
				Label:           "Tags",
				Type:            "belongs_to_many",
				Table:           "tags",
				PivotTable:      "order_tags",
				ParentPivotKey:  "order_id",
				RelatedPivotKey: "tag_id",
				Columns:         []Column{TextColumn("name", "Name")},
			},
		},
	})

	tables := map[string]map[string]bool{
		"orders":      colsMap("id", "tenant_id", "order_number", "customer_id", "status", "created_at", "total_cents", "is_paid", "sort_order", "deleted_at"),
		"customers":   colsMap("id", "name"),
		"order_items": colsMap("id", "order_id", "sku"),
		"tags":        colsMap("id", "name"),
		"order_tags":  colsMap("order_id", "tag_id"),
	}

	issues := validatePanelAgainstSchema(p, tables)
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues for valid schema, got %d:\n%s", len(issues), FormatDoctorReport(issues))
	}

	report := FormatDoctorReport(issues)
	if report != "✓ All Asaka resources match the PostgreSQL schema." {
		t.Fatalf("unexpected clean report: %q", report)
	}
}

func TestValidatePanelAgainstSchema_MissingTable(t *testing.T) {
	p := New("Admin", "/admin")
	p.Register(&Resource{
		Slug:    "ghosts",
		Table:   "ghost_records",
		Columns: []Column{TextColumn("name", "Name")},
	})

	issues := validatePanelAgainstSchema(p, map[string]map[string]bool{
		"orders": colsMap("id"),
	})

	if len(issues) != 1 {
		t.Fatalf("expected 1 issue, got %d: %+v", len(issues), issues)
	}
	if issues[0].Severity != "error" || issues[0].Resource != "ghosts" || issues[0].Location != "table" {
		t.Fatalf("unexpected issue: %+v", issues[0])
	}
}

func TestValidatePanelAgainstSchema_TyposInColumnsFieldsFiltersAndQueryBuilder(t *testing.T) {
	p := New("Admin", "/admin")
	p.Register(&Resource{
		Slug:  "orders",
		Table: "orders",
		Columns: []Column{
			TextColumn("order_numbr", "Order #"),
		},
		Fields: []Field{
			TextInput("custmer_id", "Customer"),
		},
		Filters: []Filter{
			SelectFilter("sttaus", "Status", nil),
			DateRangeFilter("creted_at", "Created"),
			NumberRangeFilter("totl", "Total"),
			TernaryFilter("is_pad", "Paid", "Yes", "No"),
			QueryBuilderFilter("qb", "Advanced",
				TextConstraint("order_number", "Valid"),
				NumberConstraint("amnt", "Amount Typo"),
			),
		},
	})

	tables := map[string]map[string]bool{
		"orders": colsMap("id", "order_number"),
	}

	issues := validatePanelAgainstSchema(p, tables)
	wantLocations := map[string]bool{
		"column:order_numbr": true,
		"field:custmer_id":   true,
		"filter:sttaus":      true,
		"filter:creted_at":   true,
		"filter:totl":        true,
		"filter:is_pad":      true,
		"filter:qb.amnt":     true,
	}

	if len(issues) != len(wantLocations) {
		t.Fatalf("expected %d issues, got %d:\n%s", len(wantLocations), len(issues), FormatDoctorReport(issues))
	}
	for _, issue := range issues {
		if !wantLocations[issue.Location] {
			t.Errorf("unexpected issue location %q: %+v", issue.Location, issue)
		}
		delete(wantLocations, issue.Location)
	}
}

func TestValidatePanelAgainstSchema_BelongsToRelationTableAndColumn(t *testing.T) {
	p := New("Admin", "/admin")
	p.Register(&Resource{
		Slug:  "orders",
		Table: "orders",
		Columns: []Column{
			BelongsToColumn("customer_id", "Customer", "missing_customers", "name"),
			BelongsToColumn("vendor_id", "Vendor", "vendors", "missing_label"),
		},
		Fields: []Field{
			BelongsToSelect("customer_id", "Customer", "missing_customers", "name"),
			BelongsToSelect("vendor_id", "Vendor", "vendors", "missing_label"),
		},
	})

	tables := map[string]map[string]bool{
		"orders":  colsMap("id", "customer_id", "vendor_id"),
		"vendors": colsMap("id", "title"),
	}

	issues := validatePanelAgainstSchema(p, tables)
	if len(issues) != 4 {
		t.Fatalf("expected 4 issues, got %d:\n%s", len(issues), FormatDoctorReport(issues))
	}
	report := FormatDoctorReport(issues)
	if !strings.Contains(report, `relation table "missing_customers"`) {
		t.Errorf("expected missing relation table error in report:\n%s", report)
	}
	if !strings.Contains(report, `relation label column "missing_label"`) {
		t.Errorf("expected missing relation label column error in report:\n%s", report)
	}
}

func TestValidatePanelAgainstSchema_SoftDeletesReorderAndTenancy(t *testing.T) {
	p := New("Admin", "/admin")
	p.TenantColumn = "tenant_id"
	p.Register(
		&Resource{
			Slug:          "orders",
			Table:         "orders",
			SoftDeletes:   true,
			ReorderColumn: "position",
		},
		&Resource{
			Slug:       "global_settings",
			Table:      "global_settings",
			SkipTenant: true,
		},
	)

	tables := map[string]map[string]bool{
		"orders":          colsMap("id"),
		"global_settings": colsMap("id"),
	}

	issues := validatePanelAgainstSchema(p, tables)
	wantLocations := map[string]bool{
		"soft_deletes":   true,
		"reorder_column": true,
		"tenant_column":  true,
	}
	if len(issues) != len(wantLocations) {
		t.Fatalf("expected %d issues, got %d:\n%s", len(wantLocations), len(issues), FormatDoctorReport(issues))
	}
	for _, issue := range issues {
		if issue.Resource != "orders" {
			t.Errorf("expected issue on resource orders (SkipTenant should skip global_settings), got %+v", issue)
		}
		if !wantLocations[issue.Location] {
			t.Errorf("unexpected issue location: %+v", issue)
		}
	}
}

func TestValidatePanelAgainstSchema_RelationTabs(t *testing.T) {
	p := New("Admin", "/admin")
	p.Register(&Resource{
		Slug:  "orders",
		Table: "orders",
		Relations: []RelationTab{
			{
				Slug:       "items",
				Type:       "has_many",
				Table:      "order_items",
				ForeignKey: "wrong_order_fk",
				Columns:    []Column{TextColumn("bad_col", "Bad")},
				Fields: []Field{
					TextInput("bad_field", "Bad"),
					TextInput("ignored_virtual", "Virtual").MakeDehydrated(false),
				},
			},
			{
				Slug:            "tags",
				Type:            "belongs_to_many",
				Table:           "tags",
				PivotTable:      "order_tags",
				ParentPivotKey:  "bad_parent_key",
				RelatedPivotKey: "bad_related_key",
			},
			{
				Slug:            "missing_pivot",
				Type:            "belongs_to_many",
				Table:           "missing_rel_table",
				PivotTable:      "missing_pivot_table",
				ParentPivotKey:  "order_id",
				RelatedPivotKey: "other_id",
			},
		},
	})

	tables := map[string]map[string]bool{
		"orders":      colsMap("id"),
		"order_items": colsMap("id", "order_id"),
		"tags":        colsMap("id", "name"),
		"order_tags":  colsMap("order_id", "tag_id"),
	}

	issues := validatePanelAgainstSchema(p, tables)
	// Expected:
	// 1. items: wrong_order_fk
	// 2. items: bad_col
	// 3. items: bad_field (ignored_virtual skipped!)
	// 4. tags: bad_parent_key
	// 5. tags: bad_related_key
	// 6. missing_pivot: missing_rel_table
	// 7. missing_pivot: missing_pivot_table
	if len(issues) != 7 {
		t.Fatalf("expected 7 issues, got %d:\n%s", len(issues), FormatDoctorReport(issues))
	}
	report := FormatDoctorReport(issues)
	if strings.Contains(report, "ignored_virtual") {
		t.Errorf("SkipSave field on relation should be ignored, got:\n%s", report)
	}
}

func TestValidatePanelAgainstSchema_SkipSaveFieldIgnored(t *testing.T) {
	p := New("Admin", "/admin")
	p.Register(&Resource{
		Slug:  "users",
		Table: "users",
		Fields: []Field{
			TextInput("email", "Email"),
			PasswordInput("password_confirmation", "Confirm Password").MakeDehydrated(false),
		},
	})

	tables := map[string]map[string]bool{
		"users": colsMap("id", "email"),
	}

	issues := validatePanelAgainstSchema(p, tables)
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues when SkipSave is true, got:\n%s", FormatDoctorReport(issues))
	}
}

func TestFormatDoctorReport_SeverityTags(t *testing.T) {
	out := FormatDoctorReport([]DoctorIssue{
		{Severity: "error", Resource: "orders", Location: "table", Message: "missing table"},
		{Severity: "warning", Resource: "orders", Location: "column:notes", Message: "nullable mismatch"},
	})
	if !strings.Contains(out, "- [ERROR] orders (table): missing table") {
		t.Errorf("missing formatted error line in:\n%s", out)
	}
	if !strings.Contains(out, "- [WARN] orders (column:notes): nullable mismatch") {
		t.Errorf("missing formatted warning line in:\n%s", out)
	}
}

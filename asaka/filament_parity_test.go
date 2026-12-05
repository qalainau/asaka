package asaka

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestInfolist_ExplicitAndAutoSynthesized(t *testing.T) {
	explicit := &Resource{
		SingularLabel: "Invoice",
		InfolistSchema: Infolist(
			InfoSection("Summary",
				TextEntry("invoice_number", "Invoice #").MakeCopyable().Node(),
				MoneyEntry("amount", "Total").WithPrefix("$").Node(),
				BooleanEntry("paid", "Paid").Node(),
				ColorEntry("tag_color", "Color").Node(),
				CodeEntry("metadata", "Metadata").WithLanguage("json").Node(),
			).WithColumns(2).MakeCollapsible(),
		),
	}
	got := explicit.EffectiveInfolist()
	if len(got) != 1 || got[0].Kind != "section" || !got[0].Collapsible || len(got[0].Children) != 5 {
		t.Fatalf("unexpected explicit infolist: %#v", got)
	}

	autoRes := &Resource{
		SingularLabel: "Order",
		Columns: []Column{
			TextColumn("order_number", "Order #").MakeCopyable(),
			MoneyColumn("amount", "Amount"),
		},
		Fields: []Field{
			TextInput("order_number", "Order #"),
			PasswordInput("secret", "Secret"),
			ToggleInput("is_rush", "Rush"),
			KeyValueInput("meta", "Meta"),
		},
	}
	auto := autoRes.EffectiveInfolist()
	if len(auto) != 1 || auto[0].Label != "Order Details" {
		t.Fatalf("expected auto section Order Details, got %#v", auto)
	}
	// secret (password) must be excluded; order_number deduped -> 4 entries (order_number, amount, is_rush, meta)
	if len(auto[0].Children) != 4 {
		t.Fatalf("expected 4 synthesized entries, got %d", len(auto[0].Children))
	}
	if auto[0].Children[2].Entry.Type != "boolean" || auto[0].Children[3].Entry.Type != "key_value" {
		t.Fatalf("unexpected synthesized entry types: %#v", auto[0].Children)
	}
}

func TestNotification_Builder(t *testing.T) {
	n := Notify("Order Approved").
		Success().
		WithBody("Order #1042 has been dispatched.").
		WithIcon("check").
		WithDuration(6000).
		WithAction("View Order", "/admin/orders/1042", true)

	if n.Title != "Order Approved" || n.Tone != "success" || n.DurationMs != 6000 {
		t.Fatalf("unexpected notification: %#v", n)
	}
	if len(n.Actions) != 1 || !n.Actions[0].OpenInNewTab {
		t.Fatalf("unexpected notification actions: %#v", n.Actions)
	}
}

func TestRecordLevelPolicyAndActionMeta(t *testing.T) {
	res := &Resource{
		Policy: Policy{
			CanUpdateRecord: func(_ *web.Request, rec map[string]any) bool {
				return rec["status"] != "locked"
			},
			CanDeleteRecord: func(_ *web.Request, rec map[string]any) bool {
				return rec["status"] == "draft"
			},
		},
		HeaderActions: []Action{
			NewAction("sync_all", "Sync All").
				WithModal("Sync Orders", "Pull latest orders", "Run Sync").
				WithForm(TextInput("source", "Source").MakeRequired().Node()).
				WithRunForm(func(_ context.Context, _ []int64, data map[string]any) (string, error) {
					return "synced:" + data["source"].(string), nil
				}),
		},
		RowActions: []Action{
			NewAction("approve", "Approve").
				WithTone("emerald").
				WithVisible(func(rec map[string]any) bool { return rec["status"] == "pending" }).
				WithDisabled(func(rec map[string]any) bool { return rec["amount"] == 0 }),
		},
	}

	act, isHeader := findAction(res, "sync_all")
	if act == nil || !isHeader || len(act.Form) != 1 {
		t.Fatalf("expected header action sync_all with 1 form node, got %#v (isHeader=%v)", act, isHeader)
	}

	locked := map[string]any{"status": "locked", "amount": 100}
	metaLocked := res.evaluateRecordMeta(nil, locked)
	if metaLocked["can_update"].(bool) || metaLocked["can_delete"].(bool) {
		t.Fatalf("expected locked record to disallow update/delete, got %#v", metaLocked)
	}
	actMeta := metaLocked["actions"].(map[string]map[string]any)["approve"]
	if actMeta["visible"].(bool) {
		t.Fatalf("expected approve action hidden for locked status")
	}

	pendingZero := map[string]any{"status": "pending", "amount": 0}
	metaPending := res.evaluateRecordMeta(nil, pendingZero)
	if !metaPending["can_update"].(bool) {
		t.Fatalf("expected pending record to allow update")
	}
	actPending := metaPending["actions"].(map[string]map[string]any)["approve"]
	if !actPending["visible"].(bool) || !actPending["disabled"].(bool) {
		t.Fatalf("expected approve visible & disabled for zero-amount pending record, got %#v", actPending)
	}
}

func TestBuildFilterWhere_SoftDeletesTernaryCustom(t *testing.T) {
	res := &Resource{
		SoftDeletes: true,
		Filters: []Filter{
			TernaryFilter("is_active", "Active", "Active", "Inactive"),
			CustomFilter("high_value", "High Value", `base."amount" >= $1`, 10000),
		},
	}

	// Default: excludes soft-deleted rows
	q := url.Values{}
	_, where, _, _ := buildFilterWhere(res, q, []string{"1=1"}, nil, 1)
	joined := strings.Join(where, " AND ")
	if !strings.Contains(joined, `base."deleted_at" IS NULL`) {
		t.Fatalf("expected soft delete guard in default WHERE, got %q", joined)
	}

	// With trashed=only + ternary=true + custom=1
	q2 := url.Values{
		"filter_trashed":    {"only"},
		"filter_is_active":  {"true"},
		"filter_high_value": {"1"},
	}
	active, where2, args2, _ := buildFilterWhere(res, q2, []string{"1=1"}, []any{"tenant-1"}, 2)
	joined2 := strings.Join(where2, " AND ")
	if active["trashed"] != "only" || active["is_active"] != "true" || active["high_value"] != "1" {
		t.Fatalf("unexpected active filters: %#v", active)
	}
	if !strings.Contains(joined2, `base."deleted_at" IS NOT NULL`) ||
		!strings.Contains(joined2, `base."is_active" = TRUE`) ||
		!strings.Contains(joined2, `(base."amount" >= $2)`) {
		t.Fatalf("unexpected WHERE SQL: %q (args=%v)", joined2, args2)
	}
	if len(args2) != 2 || args2[1] != 10000 {
		t.Fatalf("unexpected args: %#v", args2)
	}
}

func TestSchemaNewLayoutsAndFieldModifiers(t *testing.T) {
	res := &Resource{
		FormSchema: Schema(
			Wizard(
				WizardStep("Step 1",
					TextInput("title", "Title").MakeRequired().WithHelperText("Short title").Node(),
					TextInput("computed_preview", "Preview").MakeDehydrated(false).Node(),
				),
				WizardStep("Step 2",
					Split(
						Fieldset("Details",
							TextInput("edit_only", "Edit Only").MakeHiddenOn("create").Node(),
						),
						Callout("Tip", "Check values carefully", "info"),
					),
					PlaceholderNode("Summary", "Read-only info"),
				),
			),
		),
	}

	fields := res.EffectiveFields()
	if len(fields) != 3 {
		t.Fatalf("expected 3 collected fields across Wizard/Split/Fieldset, got %d", len(fields))
	}

	colsCreate, _, _, errs := extractFieldValuesForOp(res, map[string]any{
		"title":            "Hello",
		"computed_preview": "ignored",
		"edit_only":        "ignored on create",
	}, "create")
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %#v", errs)
	}
	if len(colsCreate) != 1 || colsCreate[0] != `"title"` {
		t.Fatalf("expected only title column on create (skipping dehydrated & hidden_on=create), got %v", colsCreate)
	}
}

func TestPluggableWidgetsAndMultiPanelMount(t *testing.T) {
	up := true
	statsW := StatsWidget("kpi", "Overview", func(_ context.Context, _ map[string]string) ([]WidgetStat, error) {
		return []WidgetStat{{Label: "MRR", Value: "$42,000", Trend: "+18%", TrendUp: &up, Sparkline: []float64{1, 2, 3}}}, nil
	})
	chartW := ChartWidget("rev", "Revenue", "area", func(_ context.Context, _ map[string]string) (ChartData, error) {
		return ChartData{Labels: []string{"Jan", "Feb"}, Datasets: []ChartDataset{{Label: "USD", Data: []float64{10, 20}}}}, nil
	})
	tableW := TableWidget("recent", "Recent", []Column{TextColumn("name", "Name")}, func(_ context.Context, _ map[string]string) ([]map[string]any, error) {
		return []map[string]any{{"name": "Acme"}}, nil
	})

	resolved := resolveWidgets(context.Background(), []Widget{statsW, chartW, tableW}, nil)
	if len(resolved) != 3 || len(resolved[0].Stats) != 1 || resolved[1].Chart == nil || len(resolved[2].Rows) != 1 {
		t.Fatalf("unexpected resolved widgets: %#v", resolved)
	}

	// Verify Multi-Panel (Admin + Portal with Auth + Tenancy + Custom Pages + Clusters) mounts with zero route conflicts
	adminPanel := New("Admin", "/admin").
		WithPrimaryColor("indigo").
		WithAuth(AuthConfig{EnableRegistration: true, EnableProfile: true}).
		WithTenancy("tenant_id", TenantConfig{Label: "Workspace"}).
		RegisterClusters(Cluster{Slug: "settings", Label: "Settings"}).
		RegisterPages(&Page{Slug: "general", Title: "General Settings", Cluster: "settings"}).
		RegisterWidgets(statsW, chartW).
		Register(&Resource{Slug: "orders", Table: "orders", Label: "Orders", SingularLabel: "Order", SoftDeletes: true, ReorderColumn: "sort_order"})

	portalPanel := New("Portal", "/portal").
		WithPrimaryColor("emerald").
		WithTopNavigation(true).
		WithSiblingPanels(PanelLink{ID: "admin", Title: "Admin", Prefix: "/admin"}).
		Register(&Resource{Slug: "invoices", Table: "invoices", Label: "Invoices", SingularLabel: "Invoice"})

	router := routing.New()
	adminPanel.Mount(router)
	portalPanel.WithoutAuth().Mount(router)
	if _, err := router.Handler(); err != nil {
		t.Fatalf("multi-panel mount failed with route conflicts: %v", err)
	}
}

package asaka

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func mountSQLitePanel(t *testing.T, p *Panel) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{Package(p)},
	}, laraveltest.Env(map[string]string{
		"DATABASE_URL":   "sqlite::memory:",
		"SESSION_DRIVER": "memory",
		"APP_KEY":        "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
	}))
}

func TestApprovalFlowConditionalStepsDelegationAndReject(t *testing.T) {
	approvedIDs := []any{}
	var currentActor string

	flow := &ApprovalFlow{
		ResolveActor: func(r *web.Request) (string, string) {
			if hdr := r.Header.Get("X-Actor"); hdr != "" {
				return hdr, hdr
			}
			return currentActor, currentActor
		},
		RequireReasonOnReject: true,
		AllowSendBack:         true,
		Steps: []ApprovalStep{
			{
				Key:   "manager",
				Label: "Manager",
				When:  ExprLt(ExprState("amount"), ExprValue(100000)),
				Approvers: func(ctx context.Context, record map[string]any) []string {
					return []string{"mgr_1"}
				},
			},
			{
				Key:   "director",
				Label: "Director",
				When:  ExprNot(ExprLt(ExprState("amount"), ExprValue(100000))),
				Approvers: func(ctx context.Context, record map[string]any) []string {
					return []string{"dir_alice"}
				},
				Delegates: func(ctx context.Context, approverID string, record map[string]any) []string {
					if approverID == "dir_alice" {
						return []string{"delegate_bob"}
					}
					return nil
				},
			},
			{
				Key:   "ceo",
				Label: "CEO",
				When:  ExprNot(ExprLt(ExprState("amount"), ExprValue(100000))),
				Approvers: func(ctx context.Context, record map[string]any) []string {
					return []string{"ceo_carol"}
				},
			},
		},
		OnApproved: func(ctx context.Context, recordKey any, record map[string]any) error {
			approvedIDs = append(approvedIDs, recordKey)
			return nil
		},
	}

	var bootedDB *db.DB
	p := New("Admin", "/admin").
		WithDialect(DialectSQLite).
		WithoutAuth().
		Register(&Resource{
			Slug:          "expenses",
			Table:         "expenses",
			Label:         "Expenses",
			SingularLabel: "Expense",
			Fields: []Field{
				TextInput("title", "Title").MakeRequired(),
				NumberInput("amount", "Amount").MakeRequired(),
			},
			Approval: flow,
		}).
		RegisterPages(&Page{
			Slug: "seed",
			OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
				bootedDB = db.From(ctx)
				_, err := bootedDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS expenses (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT, amount INTEGER, created_at TEXT, updated_at TEXT)`)
				if err != nil {
					return "", err
				}
				_, err = bootedDB.ExecContext(ctx, `INSERT INTO expenses (title, amount, created_at, updated_at) VALUES ('Small', 50000, '2026-12-14', '2026-12-14'), ('Large', 250000, '2026-12-14', '2026-12-14')`)
				return "ok", err
			},
		})
	p.EnableActivityLog = true

	c := mountSQLitePanel(t, p)

	// Seed expenses table.
	c.WithoutRedirects().PostJSON("/admin/pages/seed", map[string]any{}).AssertStatus(http.StatusFound)

	callApproval := func(id, op, actor string, body map[string]any) (int, string) {
		resp := c.WithHeader("X-Actor", actor).PostJSON("/admin/expenses/"+id+"/approval/"+op, body)
		return resp.Status, resp.Body
	}

	// 1. Small expense (50,000) resolves to 1 step: manager.
	code, bodyStr := callApproval("1", "submit", "requester_1", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("submit small: %d %s", code, bodyStr)
	}
	var st ApprovalState
	_ = json.Unmarshal([]byte(bodyStr), &st)
	if st.Status != ApprovalStatusPending || len(st.Steps) != 1 || st.Steps[0].Key != "manager" {
		t.Fatalf("unexpected small steps: %+v", st)
	}

	// 2. Large expense (250,000) resolves to 2 steps: director -> ceo.
	code, bodyStr = callApproval("2", "submit", "requester_1", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("submit large: %d %s", code, bodyStr)
	}
	_ = json.Unmarshal([]byte(bodyStr), &st)
	if len(st.Steps) != 2 || st.Steps[0].Key != "director" || st.Steps[1].Key != "ceo" {
		t.Fatalf("unexpected large steps: %+v", st)
	}

	// 3. Unauthorized user cannot approve director step.
	if code, _ := callApproval("2", "approve", "random_user", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthorized approver, got %d", code)
	}

	// 4. Reject without reason fails with 422.
	if code, _ := callApproval("2", "reject", "dir_alice", map[string]any{"reason": ""}); code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for missing reject reason, got %d", code)
	}

	// 5. Delegated approval by delegate_bob on behalf of dir_alice advances to ceo step.
	code, bodyStr = callApproval("2", "approve", "delegate_bob", map[string]any{"on_behalf_of": "dir_alice"})
	if code != http.StatusOK {
		t.Fatalf("delegated approve failed: %d %s", code, bodyStr)
	}
	_ = json.Unmarshal([]byte(bodyStr), &st)
	if st.Status != ApprovalStatusPending || st.CurrentStep == nil || st.CurrentStep.Key != "ceo" {
		t.Fatalf("expected pending at ceo step, got %+v", st)
	}
	lastEv := st.Events[len(st.Events)-1]
	if !lastEv.Delegated || lastEv.OnBehalfOf != "dir_alice" || lastEv.ActorID != "delegate_bob" {
		t.Fatalf("delegation audit missing: %+v", lastEv)
	}

	// 6. Final approval by ceo_carol completes flow and fires OnApproved.
	code, bodyStr = callApproval("2", "approve", "ceo_carol", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("ceo approve failed: %d %s", code, bodyStr)
	}
	_ = json.Unmarshal([]byte(bodyStr), &st)
	if st.Status != ApprovalStatusApproved {
		t.Fatalf("expected approved status, got %q", st.Status)
	}
	if len(approvedIDs) != 1 {
		t.Fatalf("expected OnApproved callback once, got %v", approvedIDs)
	}
}

func TestDryRunRollbackGuaranteeBulkActionAndCSV(t *testing.T) {
	var connRef *db.DB
	p := New("Admin", "/admin").
		WithDialect(DialectSQLite).
		WithoutAuth().
		Register(&Resource{
			Slug:          "items",
			Table:         "items",
			Label:         "Items",
			SingularLabel: "Item",
			Columns: []Column{
				TextColumn("name", "Name"),
				TextColumn("status", "Status"),
			},
			Fields: []Field{
				TextInput("name", "Name").MakeRequired(),
				TextInput("status", "Status"),
			},
			BulkActions: []Action{
				NewAction("mark_done", "Mark Done").WithEach(func(ctx context.Context, record map[string]any, data map[string]any) error {
					if record["status"] == "locked" {
						return Reject("Locked item cannot be changed.")
					}
					_, err := db.From(ctx).ExecContext(ctx, `UPDATE items SET status = 'done' WHERE id = ?`, record["id"])
					return err
				}),
			},
		}).
		RegisterPages(&Page{
			Slug: "seed",
			OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
				connRef = db.From(ctx)
				_, err := connRef.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, status TEXT, created_at TEXT, updated_at TEXT)`)
				if err != nil {
					return "", err
				}
				_, err = connRef.ExecContext(ctx, `INSERT INTO items (name, status, created_at, updated_at) VALUES ('A', 'open', '2026-12-14', '2026-12-14'), ('B', 'locked', '2026-12-14', '2026-12-14')`)
				return "ok", err
			},
		})

	c := mountSQLitePanel(t, p)
	c.WithoutRedirects().PostJSON("/admin/pages/seed", map[string]any{}).AssertStatus(http.StatusFound)

	// 1. Bulk Action dry_run=true executes UPDATE inside tx, reports 1 update + 1 refused, and rolls back!
	resp := c.PostJSON("/admin/items/actions/mark_done", map[string]any{"ids": []int{1, 2}, "dry_run": true})
	resp.AssertOK()
	var report DryRunReport
	if err := json.Unmarshal([]byte(resp.Body), &report); err != nil {
		t.Fatalf("unmarshal dry-run report: %v", err)
	}
	if !report.DryRun || report.WillUpdate != 1 || report.RefusedCount != 1 {
		t.Fatalf("unexpected bulk dry-run report: %+v", report)
	}

	// Verify DB row #1 is STILL 'open' (rolled back!).
	var statusAfter string
	if err := connRef.QueryRowContext(context.Background(), `SELECT status FROM items WHERE id = 1`).Scan(&statusAfter); err != nil {
		t.Fatalf("query status after dry-run: %v", err)
	}
	if statusAfter != "open" {
		t.Fatalf("dry-run leaked write into DB: status = %q, want 'open'", statusAfter)
	}

	// 2. CSV Import dry_run=true validates + inserts valid rows and rolls back!
	csvResp := c.PostJSON("/admin/items/import.csv", map[string]any{
		"dry_run": true,
		"csv":     "name,status\nWidget C,open\n,open\nWidget D,open\n",
	})
	csvResp.AssertOK()
	var csvReport DryRunReport
	_ = json.Unmarshal([]byte(csvResp.Body), &csvReport)
	if !csvReport.DryRun || csvReport.WillCreate != 2 || csvReport.ErrorCount != 1 {
		t.Fatalf("unexpected csv dry-run report: %+v", csvReport)
	}

	// Verify total rows in DB is still 2 (zero side effects!).
	var totalRows int
	if err := connRef.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM items`).Scan(&totalRows); err != nil {
		t.Fatalf("count items: %v", err)
	}
	if totalRows != 2 {
		t.Fatalf("csv dry-run leaked rows into DB: count = %d, want 2", totalRows)
	}
}

func TestAISavedViewsNaturalLanguageSanitizationAndVisibility(t *testing.T) {
	res := &Resource{
		Slug:  "deals",
		Table: "deals",
		Label: "Deals",
		Columns: []Column{
			TextColumn("title", "Title").MakeSortable(),
			MoneyColumn("amount", "Amount").MakeSortable().SummarizeSum(),
			TextColumn("secret_margin", "Secret Margin").MakeSortable().VisibleFor(func(*web.Request) bool { return false }),
		},
		Filters: []Filter{
			SelectFilter("area", "Area", []Option{{Value: "tokyo", Label: "東京"}, {Value: "osaka", Label: "大阪"}}),
			SelectFilter("payment_status", "Payment", []Option{{Value: "unpaid", Label: "未入金"}, {Value: "paid", Label: "入金済"}}),
			DateRangeFilter("created_at", "Created At"),
		},
	}

	p := New("Admin", "/admin").WithoutAuth().Register(res)
	h := mountTestKernel(t, p)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/deals/views/ai", strings.NewReader(`{"prompt":"先月の東京エリアの未入金案件を金額順で出して"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("views/ai status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var view StructuredViewQuery
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("unmarshal view: %v", err)
	}
	if view.Filters["filter_area"] != "tokyo" || view.Filters["filter_payment_status"] != "unpaid" {
		t.Fatalf("expected area=tokyo & payment_status=unpaid, got %+v", view.Filters)
	}
	if view.Filters["filter_created_at_from"] == "" || view.Filters["filter_created_at_to"] == "" {
		t.Fatalf("expected last month date range, got %+v", view.Filters)
	}
	if view.Sort != "amount" || view.Dir != "desc" {
		t.Fatalf("expected sort=amount desc, got sort=%q dir=%q", view.Sort, view.Dir)
	}

	// Sanitizer rejects unauthorized/unknown filters, invalid options, and non-sortable/hidden columns.
	reqForFilter := &web.Request{Request: httptest.NewRequest(http.MethodGet, "/admin/deals", nil)}
	sanitized := SanitizeStructuredViewQuery("/admin", res.forRequest(reqForFilter), StructuredViewQuery{
		Filters: map[string]string{
			"area":           "sql_injection' OR 1=1--",
			"unknown_column": "x",
		},
		Sort: "secret_margin",
	})
	if len(sanitized.Filters) != 0 || sanitized.Sort != "" {
		t.Fatalf("sanitizer failed to strip invalid filters/sort: %+v", sanitized)
	}
	if len(sanitized.Rejected) < 3 {
		t.Fatalf("expected rejected items recorded, got %+v", sanitized.Rejected)
	}
}

func TestChannelAwareAuditTraceAndBusinessDoctor(t *testing.T) {
	p := New("Admin", "/admin").
		WithDialect(DialectSQLite).
		WithoutAuth().
		WithTenantScope("tenant_id", func(ctx context.Context) (any, bool) {
			return int64(1), true
		}).
		Register(&Resource{
			Slug:          "inventory",
			Table:         "inventory",
			Label:         "Inventory",
			SingularLabel: "SKU",
			Fields: []Field{
				TextInput("sku", "SKU").MakeRequired(),
				NumberInput("stock", "Stock"),
			},
			BusinessRules: []BusinessRule{
				{
					Key:      "negative_stock",
					Label:    "Negative Inventory",
					Severity: "error",
					WhereSQL: `"stock" < 0`,
				},
			},
		}).
		RegisterPages(&Page{
			Slug: "seed",
			OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
				conn := db.From(ctx)
				_, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS inventory (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER, sku TEXT, stock INTEGER, created_at TEXT, updated_at TEXT)`)
				if err != nil {
					return "", err
				}
				// Tenant 1 has 1 negative stock row; Tenant 2 has 1 negative stock row (must NOT leak to Tenant 1!).
				_, err = conn.ExecContext(ctx, `INSERT INTO inventory (tenant_id, sku, stock, created_at, updated_at) VALUES (1, 'SKU-A', -5, '2026-12-14', '2026-12-14'), (1, 'SKU-B', 10, '2026-12-14', '2026-12-14'), (2, 'SKU-C', -99, '2026-12-14', '2026-12-14')`)
				return "ok", err
			},
		})

	c := mountSQLitePanel(t, p)
	c.WithoutRedirects().PostJSON("/admin/pages/seed", map[string]any{}).AssertStatus(http.StatusFound)

	// Run Business Doctor via HTTP endpoint and verify tenant isolation (count == 1, not 2).
	resp := c.Get("/admin/business-doctor")
	resp.AssertOK()
	var body struct {
		TotalAnomalies int                  `json:"total_anomalies"`
		Rules          []BusinessRuleResult `json:"rules"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &body); err != nil {
		t.Fatalf("unmarshal business-doctor: %v", err)
	}
	if body.TotalAnomalies != 1 || len(body.Rules) != 1 || body.Rules[0].Count != 1 {
		t.Fatalf("unexpected business doctor result: %+v", body)
	}
	if len(body.Rules[0].Records) != 1 || body.Rules[0].Records[0].URL != "/admin/inventory/1" {
		t.Fatalf("unexpected anomaly record link: %+v", body.Rules[0].Records)
	}

	// Verify AuditMeta round-trips cleanly through changesWithMetaJSON / extractAuditMetaFromChanges.
	encoded := changesWithMetaJSON([]fieldChange{{Column: "stock", Old: 10, New: -5}}, AuditMeta{
		Channel:      AuditChannelMCP,
		SourceDetail: "inventory_adjust",
		RequestID:    "req_test123",
		ActorID:      "bot_1",
		ActorName:    "Ops Bot",
	})
	meta := extractAuditMetaFromChanges(encoded)
	if meta.Channel != AuditChannelMCP || meta.SourceDetail != "inventory_adjust" || meta.ActorName != "Ops Bot" || meta.RequestID != "req_test123" {
		t.Fatalf("unexpected audit meta: %+v", meta)
	}
}

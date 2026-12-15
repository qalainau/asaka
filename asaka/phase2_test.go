package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type P2Slip struct {
	ID         int64
	SlipNumber string
	IssuedDate string
	Amount     int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (P2Slip) TableName() string { return "p2_slips" }

type P2CompanySettings struct {
	CompanyName   string `json:"company_name"`
	InvoiceNumber string `json:"invoice_number"`
	TaxRate       int64  `json:"tax_rate"`
	ClosedUntil   string `json:"closed_until"`
}

func phase2App(t *testing.T, panel *asaka.Panel) (*laraveltest.Client, context.Context) {
	t.Helper()
	dsn := "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "asaka-phase2.sqlite"))
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("APP_KEY", "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")

	conn, err := db.Open(db.Config{URL: dsn}, sqlite.Driver)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	ddl := []string{
		`CREATE TABLE p2_slips (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slip_number TEXT NOT NULL UNIQUE,
			issued_date TEXT NOT NULL,
			amount INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`,
		`CREATE TABLE activity_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			resource_slug TEXT NOT NULL,
			record_id INTEGER NULL,
			action TEXT NOT NULL,
			summary TEXT NOT NULL,
			changes TEXT NULL,
			created_at DATETIME NOT NULL
		)`,
	}
	for _, stmt := range ddl {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("ddl failed: %v", err)
		}
	}

	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver},
		Routes:  laravel.Routes{Web: func(r *routing.Router, _ *config.Config) { panel.Mount(r) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	})
	return client, ctx
}

func TestPhase2_DocumentNumbering(t *testing.T) {
	res := &asaka.Resource{
		Slug:          "p2-slips",
		Model:         asaka.Model[P2Slip](),
		Label:         "Slips",
		SingularLabel: "Slip",
		Numbering: &asaka.DocumentNumbering{
			Field:     "slip_number",
			Prefix:    "EST-",
			Reset:     asaka.NumberResetMonthly,
			Padding:   4,
			DateField: "issued_date",
			ReadOnly:  true,
		},
		Fields: []asaka.Field{
			asaka.TextInput("slip_number", "Slip #"),
			asaka.DateInput("issued_date", "Issued Date").MakeRequired(),
			asaka.NumberInput("amount", "Amount").MakeRequired(),
		},
	}
	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		Register(res)

	client, ctx := phase2App(t, panel)

	// Preview does not increment counter
	nov := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	preview, err := panel.PreviewDocumentNumber(ctx, res, "", nov)
	if err != nil || preview != "EST-202611-0001" {
		t.Fatalf("expected preview EST-202611-0001, got %q (err=%v)", preview, err)
	}

	// Create #1 in Nov (even with forged slip_number, ReadOnly enforces server numbering)
	r1 := client.WithoutRedirects().PostJSON("/admin/p2-slips", map[string]any{
		"slip_number": "FORGED-999",
		"issued_date": "2026-11-10",
		"amount":      1000,
	})
	r1.AssertStatus(http.StatusFound)

	// Create #2 in Nov
	r2 := client.WithoutRedirects().PostJSON("/admin/p2-slips", map[string]any{
		"issued_date": "2026-11-25",
		"amount":      2000,
	})
	r2.AssertStatus(http.StatusFound)

	// Create #3 in Dec -> resets to 0001
	r3 := client.WithoutRedirects().PostJSON("/admin/p2-slips", map[string]any{
		"issued_date": "2026-12-01",
		"amount":      3000,
	})
	r3.AssertStatus(http.StatusFound)

	slips, err := model.Query[P2Slip]().OrderBy("id").Get(ctx)
	if err != nil || len(slips) != 3 {
		t.Fatalf("expected 3 slips, got %d (err=%v)", len(slips), err)
	}
	want := []string{"EST-202611-0001", "EST-202611-0002", "EST-202612-0001"}
	for i, w := range want {
		if slips[i].SlipNumber != w {
			t.Fatalf("slip[%d] = %q, want %q", i, slips[i].SlipNumber, w)
		}
	}

	// Update with forged slip_number keeps original assigned number
	upd := client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p2-slips/%d", slips[0].ID), map[string]any{
		"slip_number": "TAMPERED",
		"issued_date": "2026-11-10",
		"amount":      1500,
	})
	upd.AssertStatus(http.StatusFound)
	got, _ := model.Query[P2Slip]().Find(ctx, slips[0].ID)
	if got.SlipNumber != "EST-202611-0001" || got.Amount != 1500 {
		t.Fatalf("expected original slip_number preserved and amount=1500, got %+v", got)
	}
}

func TestPhase2_PeriodLockAndSettings(t *testing.T) {
	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth()
	panel.EnableActivityLog = true

	asaka.RegisterSettings(panel, asaka.SettingsConfig[P2CompanySettings]{
		Slug:     "company-settings",
		Group:    "company",
		Title:    "Company Settings",
		Defaults: P2CompanySettings{TaxRate: 10},
		FormSchema: asaka.Schema(
			asaka.TextInput("company_name", "Company Name").MakeRequired().Node(),
			asaka.TextInput("invoice_number", "Invoice Number").Node(),
			asaka.NumberInput("tax_rate", "Tax Rate").Node(),
			asaka.DateInput("closed_until", "Closed Until").Node(),
		),
	})

	panel.Register(&asaka.Resource{
		Slug:          "p2-slips",
		Model:         asaka.Model[P2Slip](),
		Label:         "Slips",
		SingularLabel: "Slip",
		Numbering: &asaka.DocumentNumbering{
			Field:     "slip_number",
			Prefix:    "INV-",
			Reset:     asaka.NumberResetMonthly,
			DateField: "issued_date",
			ReadOnly:  true,
		},
		PeriodLock: &asaka.PeriodLock{
			DateField: "issued_date",
			ClosedUntil: func(ctx context.Context) (time.Time, error) {
				s, err := asaka.LoadSettings[P2CompanySettings](ctx, panel, "company", "")
				if err != nil || strings.TrimSpace(s.ClosedUntil) == "" {
					return time.Time{}, err
				}
				return time.Parse("2006-01-02", s.ClosedUntil)
			},
			CanBypass: func(r *web.Request) bool {
				return r.Header.Get("X-Admin-Bypass") == "1"
			},
		},
		Fields: []asaka.Field{
			asaka.TextInput("slip_number", "Slip #"),
			asaka.DateInput("issued_date", "Issued Date").MakeRequired(),
			asaka.NumberInput("amount", "Amount").MakeRequired(),
		},
	})

	client, ctx := phase2App(t, panel)

	// 1. Save typed settings via custom Settings page
	saveRes := client.WithoutRedirects().PostJSON("/admin/pages/company-settings", map[string]any{
		"company_name":   "Minato Materials K.K.",
		"invoice_number": "T1234567890123",
		"tax_rate":       10,
		"closed_until":   "2026-11-30",
	})
	saveRes.AssertStatus(http.StatusFound)

	loaded, err := asaka.LoadSettings[P2CompanySettings](ctx, panel, "company", "")
	if err != nil || loaded.CompanyName != "Minato Materials K.K." || loaded.ClosedUntil != "2026-11-30" {
		t.Fatalf("unexpected loaded settings: %+v (err=%v)", loaded, err)
	}

	// 2. Create in closed period -> 422 period_locked
	blocked := client.WithoutRedirects().PostJSON("/admin/p2-slips", map[string]any{
		"issued_date": "2026-11-15",
		"amount":      5000,
	})
	blocked.AssertStatus(http.StatusUnprocessableEntity)
	if !strings.Contains(blocked.Body, `"code":"period_locked"`) {
		t.Fatalf("expected period_locked error, got %s", blocked.Body)
	}

	// 3. Create in open period -> succeeds
	okCreate := client.WithoutRedirects().PostJSON("/admin/p2-slips", map[string]any{
		"issued_date": "2026-12-05",
		"amount":      8000,
	})
	okCreate.AssertStatus(http.StatusFound)
	slips, _ := model.Query[P2Slip]().Get(ctx)
	if len(slips) != 1 {
		t.Fatalf("expected 1 slip, got %d", len(slips))
	}
	openSlip := slips[0]

	// 4. Attempting to backdate an open slip into closed period -> 422
	backdate := client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p2-slips/%d", openSlip.ID), map[string]any{
		"issued_date": "2026-11-20",
		"amount":      8000,
	})
	backdate.AssertStatus(http.StatusUnprocessableEntity)

	// 5. Seed a locked slip directly and verify Edit meta, Update/Inline/Delete rejection, and Admin Bypass
	lockedSlip := &P2Slip{SlipNumber: "INV-202611-0001", IssuedDate: "2026-11-10", Amount: 4000}
	if err := model.Create(ctx, lockedSlip); err != nil {
		t.Fatalf("seed locked slip: %v", err)
	}

	editRes := client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(fmt.Sprintf("/admin/p2-slips/%d/edit", lockedSlip.ID))
	editRes.AssertStatus(http.StatusOK)
	var editPage struct {
		Props map[string]any `json:"props"`
	}
	_ = json.Unmarshal([]byte(editRes.Body), &editPage)
	meta, _ := editPage.Props["record_meta"].(map[string]any)
	if locked, _ := meta["period_locked"].(bool); !locked {
		t.Fatalf("expected record_meta.period_locked=true, got %+v", meta)
	}
	if canUpd, _ := meta["can_update"].(bool); canUpd {
		t.Fatalf("expected can_update=false for non-bypass user, got %+v", meta)
	}

	client.WithoutRedirects().PutJSON(fmt.Sprintf("/admin/p2-slips/%d", lockedSlip.ID), map[string]any{
		"issued_date": "2026-11-10",
		"amount":      9999,
	}).AssertStatus(http.StatusUnprocessableEntity)

	client.WithoutRedirects().PatchJSON(fmt.Sprintf("/admin/p2-slips/%d/inline", lockedSlip.ID), map[string]any{
		"field": "amount",
		"value": 9999,
	}).AssertStatus(http.StatusUnprocessableEntity)

	client.WithoutRedirects().Delete(fmt.Sprintf("/admin/p2-slips/%d", lockedSlip.ID)).AssertStatus(http.StatusUnprocessableEntity)

	// Admin bypass succeeds and records activity_logs entry
	client.WithoutRedirects().WithHeader("X-Admin-Bypass", "1").PutJSON(fmt.Sprintf("/admin/p2-slips/%d", lockedSlip.ID), map[string]any{
		"issued_date": "2026-11-10",
		"amount":      4500,
	}).AssertStatus(http.StatusFound)

	reloaded, _ := model.Query[P2Slip]().Find(ctx, lockedSlip.ID)
	if reloaded.Amount != 4500 {
		t.Fatalf("expected bypassed update amount=4500, got %d", reloaded.Amount)
	}
	var bypassCount int64
	_ = db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM activity_logs WHERE action = 'period_lock_bypassed'`).Scan(&bypassCount)
	if bypassCount == 0 {
		t.Fatalf("expected period_lock_bypassed activity log entry")
	}
}

func TestPhase2_ExternalNotifiers(t *testing.T) {
	var mu sync.Mutex
	var slackBody, chatworkBody, chatworkToken, lineBody, lineAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/slack":
			slackBody = string(raw)
			w.WriteHeader(http.StatusOK)
		case strings.HasPrefix(r.URL.Path, "/chatwork/rooms/12345/messages"):
			chatworkToken = r.Header.Get("X-ChatWorkToken")
			chatworkBody = string(raw)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/line/push":
			lineAuth = r.Header.Get("Authorization")
			lineBody = string(raw)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/fail":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream down"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		WithExternalNotifiers(
			asaka.SlackWebhook(srv.URL+"/fail"), // fails but must not stop others
			asaka.SlackWebhook(srv.URL+"/slack"),
			asaka.ChatworkNotifier("cw-secret-token", "12345").WithBaseURL(srv.URL+"/chatwork"),
			asaka.LineMessagingNotifier("line-channel-token", "U1234567890").WithEndpoint(srv.URL+"/line/push"),
		).
		Register(&asaka.Resource{
			Slug:          "p2-slips",
			Model:         asaka.Model[P2Slip](),
			Label:         "Slips",
			SingularLabel: "Slip",
			BusinessRules: []asaka.BusinessRule{
				{
					Key:         "zero_amount",
					Label:       "Zero-Amount Slips",
					Description: "Slips with zero amount need review.",
					Severity:    "error",
					WhereSQL:    `"amount" = 0`,
					Notify:      true,
				},
			},
			Fields: []asaka.Field{
				asaka.TextInput("slip_number", "Slip #"),
				asaka.DateInput("issued_date", "Issued Date"),
				asaka.NumberInput("amount", "Amount"),
			},
		})

	_, ctx := phase2App(t, panel)
	_ = model.Create(ctx, &P2Slip{SlipNumber: "ZERO-1", IssuedDate: "2026-12-10", Amount: 0})

	// RunBusinessDoctor should dispatch to Slack, Chatwork, and LINE despite the first failing adapter
	results, err := panel.RunBusinessDoctor(ctx)
	if err != nil || len(results) != 1 || results[0].Count != 1 {
		t.Fatalf("unexpected doctor results: %+v (err=%v)", results, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(slackBody, "Zero-Amount Slips (1)") {
		t.Fatalf("slack did not receive alert: %s", slackBody)
	}
	if chatworkToken != "cw-secret-token" || !strings.Contains(chatworkBody, "Zero-Amount+Slips") {
		t.Fatalf("chatwork mismatch: token=%q body=%q", chatworkToken, chatworkBody)
	}
	if lineAuth != "Bearer line-channel-token" || !strings.Contains(lineBody, "Zero-Amount Slips (1)") {
		t.Fatalf("line mismatch: auth=%q body=%q", lineAuth, lineBody)
	}
}

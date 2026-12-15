package asaka_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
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

type P4Customer struct {
	ID           int64
	FullName     string
	Email        string
	Phone        string
	InternalNote string
	Amount       int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (P4Customer) TableName() string { return "p4_customers" }

func phase4App(t *testing.T, panel *asaka.Panel) (*laraveltest.Client, context.Context) {
	t.Helper()
	dsn := "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "asaka-phase4.sqlite"))
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("APP_KEY", "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")

	conn, err := db.Open(db.Config{URL: dsn}, sqlite.Driver)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	ddl := []string{
		`CREATE TABLE p4_customers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			full_name TEXT NOT NULL,
			email TEXT NOT NULL,
			phone TEXT NOT NULL,
			internal_note TEXT NOT NULL DEFAULT '',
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
		`CREATE TABLE asaka_roles (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			label TEXT NOT NULL DEFAULT '',
			permissions_json TEXT NOT NULL DEFAULT '{}',
			created_at DATETIME NULL,
			updated_at DATETIME NULL
		)`,
		`CREATE TABLE asaka_user_roles (
			user_id TEXT NOT NULL,
			role_id INTEGER NOT NULL,
			PRIMARY KEY (user_id, role_id)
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

func TestPhase4_PermissionMatrixAndImpersonate(t *testing.T) {
	var startedActor, startedTarget, stoppedTarget string

	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		WithRBAC(asaka.RBACConfig{
			Enabled:        true,
			SuperAdminRole: "super_admin",
			ResolveUserID: func(r *web.Request) string {
				if id := r.Header.Get("X-User-ID"); id != "" {
					return id
				}
				return "admin-1"
			},
		}).
		WithImpersonation(asaka.ImpersonationConfig{
			Enabled: true,
			CanImpersonate: func(r *web.Request, targetID string) bool {
				return targetID != "forbidden-user"
			},
			ResolveActorID: func(r *web.Request) string { return "admin-1" },
			OnStart: func(r *web.Request, actorID, targetID string) error {
				startedActor, startedTarget = actorID, targetID
				return nil
			},
			OnStop: func(r *web.Request, actorID, targetID string) error {
				stoppedTarget = targetID
				return nil
			},
		}).
		Register(&asaka.Resource{
			Slug:          "p4-customers",
			Model:         asaka.Model[P4Customer](),
			Label:         "Customers",
			SingularLabel: "Customer",
			Fields: []asaka.Field{
				asaka.TextInput("full_name", "Full Name").MakeRequired(),
				asaka.TextInput("internal_note", "Internal Note").VisibleFor(func(*web.Request) bool { return true }),
			},
		})
	panel.EnableActivityLog = true

	client, ctx := phase4App(t, panel)
	conn := db.From(ctx)
	_, _ = conn.ExecContext(ctx, `INSERT INTO asaka_roles (id, name, label, permissions_json) VALUES (1, 'super_admin', 'Super Admin', '{}')`)
	_, _ = conn.ExecContext(ctx, `INSERT INTO asaka_roles (id, name, label, permissions_json) VALUES (2, 'sales', 'Sales', '{"p4-customers":{"view":true,"create":true}}')`)
	_, _ = conn.ExecContext(ctx, `INSERT INTO asaka_user_roles (user_id, role_id) VALUES ('admin-1', 1)`)

	// 1. Permission Matrix JSON / Markdown / CSV
	jsonRes := client.Get("/admin/permissions-matrix")
	jsonRes.AssertStatus(http.StatusOK)
	var matrix asaka.PermissionMatrix
	if err := json.Unmarshal([]byte(jsonRes.Body), &matrix); err != nil || len(matrix.Rows) != 2 {
		t.Fatalf("expected 2 matrix rows, got %+v (err=%v)", matrix, err)
	}

	mdRes := client.Get("/admin/permissions-matrix?format=markdown")
	mdRes.AssertStatus(http.StatusOK)
	if !strings.Contains(mdRes.Body, "# Permission Matrix: Admin") || !strings.Contains(mdRes.Body, "`sales`") {
		t.Fatalf("unexpected markdown matrix: %s", mdRes.Body)
	}

	csvRes := client.Get("/admin/permissions-matrix?format=csv")
	csvRes.AssertStatus(http.StatusOK)
	if !strings.Contains(csvRes.Body, "p4-customers,Customers,sales,true,true,false,false") {
		t.Fatalf("unexpected csv matrix: %s", csvRes.Body)
	}

	// 2. Impersonation self-rejection (422), unauthorized target (403), valid start & stop
	client.PostJSON("/admin/impersonate", map[string]any{"user_id": "admin-1"}).AssertStatus(http.StatusUnprocessableEntity)
	client.PostJSON("/admin/impersonate", map[string]any{"user_id": "forbidden-user"}).AssertStatus(http.StatusForbidden)

	startRes := client.PostJSON("/admin/impersonate", map[string]any{"user_id": "sales-42"})
	startRes.AssertStatus(http.StatusOK)
	if startedActor != "admin-1" || startedTarget != "sales-42" {
		t.Fatalf("expected impersonation start admin-1->sales-42, got %s->%s", startedActor, startedTarget)
	}

	stopRes := client.PostJSON("/admin/impersonate/stop", map[string]any{})
	stopRes.AssertStatus(http.StatusOK)
	if stoppedTarget != "sales-42" {
		t.Fatalf("expected impersonation stop for sales-42, got %q", stoppedTarget)
	}

	var logCount int64
	_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity_logs WHERE action IN ('impersonate_started', 'impersonate_stopped')`).Scan(&logCount)
	if logCount != 2 {
		t.Fatalf("expected 2 impersonation audit logs, got %d", logCount)
	}
}

func TestPhase4_MagicLink(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	var actionCalled string

	res := &asaka.Resource{
		Slug:          "p4-customers",
		Model:         asaka.Model[P4Customer](),
		Label:         "Customers",
		SingularLabel: "Customer",
		Columns: []asaka.Column{
			asaka.TextColumn("full_name", "Full Name"),
			asaka.TextColumn("amount", "Amount"),
		},
		Fields: []asaka.Field{
			asaka.TextInput("full_name", "Full Name").MakeRequired(),
			asaka.EmailInput("email", "Email").MakeRequired(),
			asaka.TextInput("phone", "Phone"),
			asaka.TextInput("internal_note", "Internal Note"),
			asaka.NumberInput("amount", "Amount"),
		},
		MagicLink: &asaka.MagicLinkConfig{
			Enabled:      true,
			TTL:          2 * time.Hour,
			Fields:       []string{"full_name", "amount"},
			AllowPDF:     true,
			AllowActions: []string{"confirm"},
			Now:          func() time.Time { return now },
			OnAction: func(ctx context.Context, recordKey any, action string, data map[string]any) (string, error) {
				actionCalled = fmt.Sprintf("%v:%s:%v", recordKey, action, data["comment"])
				return "Confirmed by partner.", nil
			},
		},
	}

	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithAuthGuard(func(r *web.Request) *web.Response {
			return web.Abort(http.StatusUnauthorized) // simulate unauthenticated partner
		}).
		Register(res)
	panel.EnableActivityLog = true

	client, ctx := phase4App(t, panel)
	cust := &P4Customer{
		FullName:     "Acme Corp",
		Email:        "secret@acme.example",
		Phone:        "03-1111-2222",
		InternalNote: "CONFIDENTIAL MARGIN 45%",
		Amount:       120000,
	}
	if err := model.Create(ctx, cust); err != nil {
		t.Fatalf("create cust: %v", err)
	}

	// Normal panel route is blocked for unauthenticated partner
	client.Get("/admin/p4-customers").AssertStatus(http.StatusUnauthorized)

	// Signed magic link works without login and exposes ONLY allowlisted fields
	linkURL, err := panel.CreateMagicLinkURL(ctx, res, cust.ID, "", 0)
	if err != nil {
		t.Fatalf("create magic link: %v", err)
	}
	viewRes := client.Get(linkURL)
	viewRes.AssertStatus(http.StatusOK)
	if strings.Contains(viewRes.Body, "CONFIDENTIAL") || strings.Contains(viewRes.Body, "secret@acme.example") {
		t.Fatalf("non-allowlisted fields leaked in magic link response: %s", viewRes.Body)
	}
	if !strings.Contains(viewRes.Body, "Acme Corp") || !strings.Contains(viewRes.Body, "120000") {
		t.Fatalf("allowlisted fields missing in magic link response: %s", viewRes.Body)
	}

	// Tampered token -> 403
	client.Get(linkURL + "tampered").AssertStatus(http.StatusForbidden)

	// PDF download via magic link
	pdfRes := client.Get(linkURL + "/pdf")
	pdfRes.AssertStatus(http.StatusOK)
	if !strings.HasPrefix(pdfRes.Body, "%PDF-") {
		t.Fatalf("expected PDF bytes from magic link pdf endpoint")
	}

	// Disallowed action -> 403; allowed action -> 200
	client.PostJSON(linkURL+"/action", map[string]any{"action": "delete_all"}).AssertStatus(http.StatusForbidden)
	actRes := client.PostJSON(linkURL+"/action", map[string]any{
		"action": "confirm",
		"data":   map[string]any{"comment": "LGTM"},
	})
	actRes.AssertStatus(http.StatusOK)
	if actionCalled != fmt.Sprintf("%d:confirm:LGTM", cust.ID) {
		t.Fatalf("unexpected OnAction call: %q", actionCalled)
	}

	// Expired token -> 403
	now = now.Add(3 * time.Hour)
	client.Get(linkURL).AssertStatus(http.StatusForbidden)
}

func TestPhase4_MaskedStagingBackup(t *testing.T) {
	panel := asaka.New("Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		WithBackupEnabled(true).
		Register(&asaka.Resource{
			Slug:          "p4-customers",
			Model:         asaka.Model[P4Customer](),
			Label:         "Customers",
			SingularLabel: "Customer",
			Fields: []asaka.Field{
				asaka.TextInput("full_name", "Full Name").WithMask(func(any) any { return "Demo Customer" }),
				asaka.EmailInput("email", "Email").MakeSensitive(),
				asaka.TextInput("phone", "Phone").MakeSensitive(),
				asaka.NumberInput("amount", "Amount"),
			},
		})

	client, ctx := phase4App(t, panel)
	_ = model.Create(ctx, &P4Customer{
		FullName: "Tanaka Taro",
		Email:    "tanaka@secret.co.jp",
		Phone:    "090-1234-5678",
		Amount:   55000,
	})

	readGz := func(body string) string {
		zr, err := gzip.NewReader(bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatalf("gzip open: %v", err)
		}
		defer zr.Close()
		raw, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("gzip read: %v", err)
		}
		return string(raw)
	}

	// Masked staging dump anonymizes all sensitive fields
	maskedRes := client.Get("/admin/backup.sql.gz?mask=1")
	maskedRes.AssertStatus(http.StatusOK)
	sqlMasked := readGz(maskedRes.Body)
	if strings.Contains(sqlMasked, "Tanaka Taro") || strings.Contains(sqlMasked, "tanaka@secret.co.jp") || strings.Contains(sqlMasked, "090-1234-5678") {
		t.Fatalf("PII leaked into masked backup:\n%s", sqlMasked)
	}
	if !strings.Contains(sqlMasked, "Demo Customer") || !strings.Contains(sqlMasked, "@example.invalid") || !strings.Contains(sqlMasked, "090-0000-") || !strings.Contains(sqlMasked, "55000") {
		t.Fatalf("expected masked values and preserved non-PII amount:\n%s", sqlMasked)
	}

	// Unmasked dump preserves original data
	plainRes := client.Get("/admin/backup.sql.gz")
	plainRes.AssertStatus(http.StatusOK)
	sqlPlain := readGz(plainRes.Body)
	if !strings.Contains(sqlPlain, "tanaka@secret.co.jp") {
		t.Fatalf("expected unmasked backup to contain original email")
	}
}

func TestPhase4_ManualAndCSVScaffold(t *testing.T) {
	panel := asaka.New("Minato ERP", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		Register(&asaka.Resource{
			Slug:          "p4-customers",
			Model:         asaka.Model[P4Customer](),
			Label:         "Customers",
			SingularLabel: "Customer",
			Numbering:     &asaka.DocumentNumbering{Field: "code", Prefix: "CUS-", Reset: asaka.NumberResetMonthly},
			PeriodLock:    &asaka.PeriodLock{DateField: "created_at"},
			MagicLink:     &asaka.MagicLinkConfig{Enabled: true, AllowPDF: true, AllowActions: []string{"confirm"}},
			Approval: &asaka.ApprovalFlow{
				Steps: []asaka.ApprovalStep{{Key: "mgr", Label: "Manager Review"}},
			},
			Fields: []asaka.Field{
				asaka.TextInput("full_name", "Full Name").MakeRequired().WithHelperText("Legal entity name"),
				asaka.EmailInput("email", "Email").MakeSensitive(),
			},
		})

	client, _ := phase4App(t, panel)
	res := client.Get("/admin/manual.md")
	res.AssertStatus(http.StatusOK)
	for _, want := range []string{
		"# Minato ERP Operations Manual",
		"### Customers (`/admin/p4-customers`)",
		"Automatic Numbering",
		"Period Closing Lock",
		"External Magic Link",
		"Manager Review",
		"Legal entity name",
		"PII masked in staging dumps",
	} {
		if !strings.Contains(res.Body, want) {
			t.Fatalf("manual.md missing %q:\n%s", want, res.Body)
		}
	}

	// CSV -> Prototype Scaffold
	csvData := "\uFEFFquote_no,customer_email,amount,tax_rate,is_approved,issued_date\n" +
		"Q-001,a@example.com,12000,0.1,true,2026-12-01\n" +
		"Q-002,b@example.com,34000,0.08,false,2026-12-02\n"
	sc, err := asaka.ScaffoldFromCSV("client_quotes", strings.NewReader(csvData))
	if err != nil {
		t.Fatalf("ScaffoldFromCSV failed: %v", err)
	}
	if sc.StructName != "ClientQuote" || len(sc.Columns) != 6 || sc.SampleCount != 2 {
		t.Fatalf("unexpected scaffold summary: %+v", sc)
	}
	if !strings.Contains(sc.MigrationGo, `t.BigInteger("amount")`) || !strings.Contains(sc.MigrationGo, `t.Boolean("is_approved")`) {
		t.Fatalf("unexpected migration:\n%s", sc.MigrationGo)
	}
	if !strings.Contains(sc.ModelGo, "type ClientQuote struct") || !strings.Contains(sc.ModelGo, "Amount int64") {
		t.Fatalf("unexpected model:\n%s", sc.ModelGo)
	}
	if !strings.Contains(sc.ResourceGo, `asaka.EmailInput("customer_email"`) || !strings.Contains(sc.ResourceGo, `asaka.DateInput("issued_date"`) {
		t.Fatalf("unexpected resource:\n%s", sc.ResourceGo)
	}
	if !strings.Contains(sc.SeederGo, `QuoteNo: "Q-001"`) || !strings.Contains(sc.SeederGo, `IsApproved: true`) {
		t.Fatalf("unexpected seeder:\n%s", sc.SeederGo)
	}
}

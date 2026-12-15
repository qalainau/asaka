package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// Real-database smoke tests. They run only when ASAKA_TEST_DRIVER
// (postgres | mysql | sqlite) is set, together with ASAKA_TEST_DSN, a
// go.laravel.com URL such as postgres://user:pass@127.0.0.1:5432/asaka_ci_test
// or mysql://user:pass@127.0.0.1:3306/asaka_ci_test. SQLite defaults to a
// temporary file. Point the DSN at a throwaway database: the test drops and
// recreates the tables asaka_ci_widgets and asaka_notifications.

type realDBEnv struct {
	conn    *db.DB
	handler http.Handler
	ctx     context.Context
	dsn     string
}

func (e *realDBEnv) serve(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *realDBEnv) do(method, path string, body any) *httptest.ResponseRecorder {
	var rd io.Reader
	if s, ok := body.(string); ok {
		rd = strings.NewReader(s)
	} else if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req := httptest.NewRequest(method, path, rd)
	req = req.WithContext(e.conn.Context(req.Context()))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	return e.serve(req)
}

// inertia fetches path as an Inertia XHR and returns its decoded props.
func (e *realDBEnv) inertia(t *testing.T, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req = req.WithContext(e.conn.Context(req.Context()))
	req.Header.Set("X-Inertia", "true")
	req.Header.Set("X-Inertia-Version", "test")
	req.Header.Set("Accept", "application/json")
	rec := e.serve(req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d: %s", path, rec.Code, rec.Body.String())
	}
	var page struct {
		Props map[string]any `json:"props"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("GET %s: not an Inertia JSON page: %v\n%s", path, err, rec.Body.String())
	}
	return page.Props
}

func (e *realDBEnv) names(t *testing.T, path string) []string {
	t.Helper()
	records, _ := e.inertia(t, path)["records"].([]any)
	out := make([]string, 0, len(records))
	for _, rec := range records {
		out = append(out, fmt.Sprint(rec.(map[string]any)["name"]))
	}
	return out
}

func (e *realDBEnv) count(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.conn.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM asaka_ci_widgets`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// ph returns the first positional placeholder for the connection's dialect.
func (e *realDBEnv) ph() string {
	if e.conn.Dialect() == db.Postgres {
		return "$1"
	}
	return "?"
}

func (e *realDBEnv) idOf(t *testing.T, name string) int64 {
	t.Helper()
	var id int64
	row := e.conn.QueryRowContext(e.ctx, `SELECT id FROM asaka_ci_widgets WHERE name = `+e.ph(), name)
	if err := row.Scan(&id); err != nil {
		t.Fatalf("id of %q: %v", name, err)
	}
	return id
}

func realDBSetup(t *testing.T, configure ...func(*asaka.Panel)) *realDBEnv {
	t.Helper()
	driver := strings.ToLower(strings.TrimSpace(os.Getenv("ASAKA_TEST_DRIVER")))
	dsn := strings.TrimSpace(os.Getenv("ASAKA_TEST_DSN"))
	if driver == "" {
		t.Skip("ASAKA_TEST_DRIVER not set (postgres | mysql | sqlite)")
	}
	var dialect asaka.Dialect
	switch driver {
	case "postgres":
		dialect = asaka.DialectPostgres
	case "mysql":
		dialect = asaka.DialectMySQL
	case "sqlite":
		dialect = asaka.DialectSQLite
		if dsn == "" {
			dsn = "sqlite:" + filepath.ToSlash(filepath.Join(t.TempDir(), "asaka.sqlite"))
		}
	default:
		t.Fatalf("unsupported ASAKA_TEST_DRIVER %q", driver)
	}
	if dsn == "" {
		t.Skip("ASAKA_TEST_DSN not set")
	}

	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatalf("open %s database: %v", driver, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	var idCol, tsType string
	switch dialect {
	case asaka.DialectMySQL:
		idCol, tsType = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case asaka.DialectSQLite:
		idCol, tsType = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	default:
		idCol, tsType = "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	}
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS asaka_ci_widgets`,
		`DROP TABLE IF EXISTS asaka_ci_gadgets`,
		`DROP TABLE IF EXISTS asaka_notifications`,
		fmt.Sprintf(`CREATE TABLE asaka_ci_gadgets (
			id %s,
			name VARCHAR(190) NOT NULL,
			deleted_at %s NULL,
			created_at %s NULL,
			updated_at %s NULL
		)`, idCol, tsType, tsType, tsType),
		fmt.Sprintf(`CREATE TABLE asaka_ci_widgets (
			id %s,
			name VARCHAR(190) NOT NULL,
			qty INTEGER NOT NULL DEFAULT 0,
			created_at %s NULL,
			updated_at %s NULL
		)`, idCol, tsType, tsType),
	} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("schema setup %q: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		_, _ = conn.ExecContext(ctx, `DROP TABLE IF EXISTS asaka_ci_widgets`)
		_, _ = conn.ExecContext(ctx, `DROP TABLE IF EXISTS asaka_ci_gadgets`)
		_, _ = conn.ExecContext(ctx, `DROP TABLE IF EXISTS asaka_notifications`)
	})

	p := asaka.New("CI Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	// A guarded panel hides broadcast rows unless it opts in; the notification
	// subtests send one with SendToDatabase(ctx, "").
	p.WithBroadcastNotifications()
	p.Register(&asaka.Resource{
		Slug:          "widgets",
		Table:         "asaka_ci_widgets",
		Label:         "Widgets",
		SingularLabel: "Widget",
		Columns: []asaka.Column{
			asaka.TextColumn("name", "Name").MakeSortable().MakeSearchable(),
			asaka.TextColumn("qty", "Qty").MakeSortable(),
		},
		FormSchema: asaka.Schema(
			asaka.Section("Details",
				asaka.TextInput("name", "Name").MakeRequired().Node(),
				asaka.NumberInput("qty", "Qty").Node(),
			),
		),
	})

	p.Register(&asaka.Resource{
		Slug:          "gadgets",
		Table:         "asaka_ci_gadgets",
		Label:         "Gadgets",
		SingularLabel: "Gadget",
		SoftDeletes:   true,
		Columns:       []asaka.Column{asaka.TextColumn("name", "Name").MakeSortable().MakeSearchable()},
		FormSchema: asaka.Schema(
			asaka.Section("Details", asaka.TextInput("name", "Name").MakeRequired().Node()),
		),
	})

	if dialect.IsMySQL() {
		for _, table := range []string{"asaka_ci_widgets", "asaka_ci_gadgets"} {
			if _, err := conn.ExecContext(ctx, "ALTER TABLE "+dialect.QuoteIdent(table)+" MODIFY COLUMN name VARCHAR(190) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, change := range configure {
		change(p)
	}
	router := routing.New()
	p.Mount(router)
	h, err := router.Handler()
	if err != nil {
		t.Fatalf("mount panel: %v", err)
	}
	h = h.Through(middleware.StartSession{Store: session.NewMemoryStore(time.Hour)}, inertia.Middleware{Version: func(*web.Request) string { return "test" }})

	return &realDBEnv{conn: conn, handler: &web.Kernel{Handler: h}, ctx: ctx, dsn: dsn}
}

func TestRealDB(t *testing.T) {
	e := realDBSetup(t)

	seed := func(t *testing.T, name string, qty int) {
		t.Helper()
		rec := e.do(http.MethodPost, "/admin/widgets", map[string]any{"name": name, "qty": qty})
		if rec.Code >= 400 {
			t.Fatalf("seed %q: status %d: %s", name, rec.Code, rec.Body.String())
		}
	}

	t.Run("create", func(t *testing.T) {
		rec := e.do(http.MethodPost, "/admin/widgets", map[string]any{"name": "alpha", "qty": 3})
		if rec.Code != http.StatusFound && rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if got := e.count(t); got != 1 {
			t.Fatalf("expected 1 row, got %d", got)
		}
		seed(t, "bravo", 1)
		seed(t, "charlie", 2)
	})

	t.Run("index", func(t *testing.T) {
		props := e.inertia(t, "/admin/widgets")
		records, _ := props["records"].([]any)
		if len(records) != 3 {
			t.Fatalf("expected 3 records, got %d", len(records))
		}
		meta, _ := props["meta"].(map[string]any)
		if total, _ := meta["total"].(float64); total != 3 {
			t.Fatalf("expected total 3, got %v", meta["total"])
		}
	})

	t.Run("search", func(t *testing.T) {
		got := e.names(t, "/admin/widgets?search=ALPH")
		if len(got) != 1 || got[0] != "alpha" {
			t.Fatalf("expected [alpha], got %v", got)
		}
	})

	t.Run("sort", func(t *testing.T) {
		got := e.names(t, "/admin/widgets?sort=name&dir=asc")
		if strings.Join(got, ",") != "alpha,bravo,charlie" {
			t.Fatalf("asc: got %v", got)
		}
		got = e.names(t, "/admin/widgets?sort=name&dir=desc")
		if strings.Join(got, ",") != "charlie,bravo,alpha" {
			t.Fatalf("desc: got %v", got)
		}
	})

	t.Run("update", func(t *testing.T) {
		id := e.idOf(t, "bravo")
		rec := e.do(http.MethodPut, fmt.Sprintf("/admin/widgets/%d", id), map[string]any{"name": "bravo2", "qty": 9})
		if rec.Code >= 400 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var name string
		var qty int
		row := e.conn.QueryRowContext(e.ctx, `SELECT name, qty FROM asaka_ci_widgets WHERE id = `+e.ph(), id)
		if err := row.Scan(&name, &qty); err != nil {
			t.Fatal(err)
		}
		if name != "bravo2" || qty != 9 {
			t.Fatalf("expected bravo2/9, got %s/%d", name, qty)
		}
	})

	t.Run("export csv", func(t *testing.T) {
		rec := e.do(http.MethodGet, "/admin/widgets/export.csv", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		for _, want := range []string{"alpha", "bravo2", "charlie"} {
			if !strings.Contains(body, want) {
				t.Fatalf("export missing %q:\n%s", want, body)
			}
		}
		rec = e.do(http.MethodGet, "/admin/widgets/export.csv?search="+url.QueryEscape("alph"), nil)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "charlie") || !strings.Contains(rec.Body.String(), "alpha") {
			t.Fatalf("searched export wrong (status %d):\n%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("import csv", func(t *testing.T) {
		csv := "name,qty\ndelta,4\necho,5\n"
		rec := e.do(http.MethodPost, "/admin/widgets/import.csv", map[string]any{"csv": csv})
		if rec.Code >= 400 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if got := e.count(t); got != 5 {
			t.Fatalf("expected 5 rows after import, got %d", got)
		}
	})

	t.Run("delete", func(t *testing.T) {
		id := e.idOf(t, "echo")
		rec := e.do(http.MethodDelete, fmt.Sprintf("/admin/widgets/%d", id), nil)
		if rec.Code >= 400 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if got := e.count(t); got != 4 {
			t.Fatalf("expected 4 rows, got %d", got)
		}
	})

	t.Run("bulk delete", func(t *testing.T) {
		ids := []int64{e.idOf(t, "alpha"), e.idOf(t, "delta")}
		rec := e.do(http.MethodPost, "/admin/widgets/bulk-delete", map[string]any{"ids": ids})
		if rec.Code >= 400 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if got := e.count(t); got != 2 {
			t.Fatalf("expected 2 rows, got %d", got)
		}
	})

	t.Run("soft delete", func(t *testing.T) {
		rec := e.do(http.MethodPost, "/admin/gadgets", map[string]any{"name": "gizmo"})
		if rec.Code >= 400 {
			t.Fatalf("create: status %d: %s", rec.Code, rec.Body.String())
		}
		var id int64
		if err := e.conn.QueryRowContext(e.ctx, `SELECT id FROM asaka_ci_gadgets`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		rec = e.do(http.MethodDelete, fmt.Sprintf("/admin/gadgets/%d", id), nil)
		if rec.Code >= 400 {
			t.Fatalf("delete: status %d: %s", rec.Code, rec.Body.String())
		}
		var live int
		if err := e.conn.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM asaka_ci_gadgets WHERE deleted_at IS NULL`).Scan(&live); err != nil {
			t.Fatal(err)
		}
		if live != 0 {
			t.Fatalf("expected the gadget to be soft deleted, %d live rows remain", live)
		}
		if got := e.names(t, "/admin/gadgets"); len(got) != 0 {
			t.Fatalf("expected an empty index, got %v", got)
		}
	})

	t.Run("notifications index", func(t *testing.T) {
		if err := asaka.Notify("Hello CI").SendToDatabase(e.ctx, ""); err != nil {
			t.Fatalf("SendToDatabase: %v", err)
		}
		rec := e.do(http.MethodGet, "/admin/notifications", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Notifications []struct {
				Title string `json:"title"`
			} `json:"notifications"`
			Unread int `json:"unread_count"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v\n%s", err, rec.Body.String())
		}
		if len(out.Notifications) != 1 || out.Notifications[0].Title != "Hello CI" || out.Unread != 1 {
			t.Fatalf("unexpected notifications: %s", rec.Body.String())
		}
	})

	t.Run("notifications read-all and broadcast delete refused", func(t *testing.T) {
		if rec := e.do(http.MethodPost, "/admin/notifications/read-all", nil); rec.Code != http.StatusOK {
			t.Fatalf("read-all: status %d: %s", rec.Code, rec.Body.String())
		}
		var unread int
		if err := e.conn.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM asaka_notifications WHERE read_at IS NULL`).Scan(&unread); err != nil {
			t.Fatal(err)
		}
		if unread != 0 {
			t.Fatalf("expected 0 unread after read-all, got %d", unread)
		}
		var id int64
		if err := e.conn.QueryRowContext(e.ctx, `SELECT id FROM asaka_notifications`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if rec := e.do(http.MethodDelete, fmt.Sprintf("/admin/notifications/%d", id), nil); rec.Code != http.StatusOK {
			t.Fatalf("delete: status %d: %s", rec.Code, rec.Body.String())
		}
		var left int
		if err := e.conn.QueryRowContext(e.ctx, `SELECT COUNT(*) FROM asaka_notifications`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		// A signed-in panel never deletes a broadcast row: it is everyone's.
		if left != 1 {
			t.Fatalf("expected the broadcast notification to survive delete, got %d rows", left)
		}
	})
}

package asaka

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/web"
)

// newBackupFixture opens an in-memory SQLite database and returns a request
// whose context carries it, the way the framework attaches the app database.
func newBackupFixture(t *testing.T, ddl ...string) (*web.Request, *db.DB) {
	t.Helper()
	conn, err := db.Open(db.Config{URL: "sqlite::memory:"}, sqlite.Driver)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := context.Background()
	for _, q := range ddl {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatalf("setup %q: %v", q, err)
		}
	}
	hr := httptest.NewRequest(http.MethodGet, "/admin/backup.sql.gz", nil)
	return web.NewRequest(hr.WithContext(conn.Context(hr.Context()))), conn
}

func backupPanel(res ...*Resource) *Panel {
	p := New("Test Admin", "/admin").WithDialect(DialectSQLite).WithBackupEnabled(true)
	return p.Register(res...)
}

// runBackup plans and writes a dump. It returns the raw (possibly truncated)
// gzip bytes, the stream error, and the early response when planning refused.
func runBackup(t *testing.T, p *Panel, r *web.Request, conn *db.DB) ([]byte, error, *web.Response) {
	t.Helper()
	plan, resp := p.planBackup(r)
	if resp != nil {
		return nil, nil, resp
	}
	var buf bytes.Buffer
	err := p.writeBackup(r.Context(), conn, &buf, plan)
	return buf.Bytes(), err, nil
}

func gunzip(t *testing.T, raw []byte) (string, error) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	out, err := io.ReadAll(zr)
	return string(out), err
}

const tenantDDL = `CREATE TABLE orders (id INTEGER PRIMARY KEY, tenant_id TEXT NOT NULL, note TEXT)`
const plansDDL = `CREATE TABLE plans (id INTEGER PRIMARY KEY, name TEXT)`

func TestBackupScopesToTenantAndExcludesSharedTables(t *testing.T) {
	r, conn := newBackupFixture(t, tenantDDL, plansDDL,
		`INSERT INTO orders (id, tenant_id, note) VALUES (1, 'a', 'mine'), (2, 'b', 'secret-of-b')`,
		`INSERT INTO plans (id, name) VALUES (1, 'shared-plan')`)
	p := backupPanel(
		&Resource{Slug: "orders", Table: "orders"},
		&Resource{Slug: "plans", Table: "plans", SkipTenant: true},
	)
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(context.Context) (any, bool) { return "a", true }

	raw, err, resp := runBackup(t, p, r, conn)
	if resp != nil || err != nil {
		t.Fatalf("unexpected refusal/error: %v %v", resp, err)
	}
	out, err := gunzip(t, raw)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if !strings.Contains(out, "mine") {
		t.Fatalf("tenant a row missing:\n%s", out)
	}
	if strings.Contains(out, "secret-of-b") {
		t.Fatalf("tenant b row leaked:\n%s", out)
	}
	if strings.Contains(out, "shared-plan") || strings.Contains(out, `INSERT INTO "plans"`) {
		t.Fatalf("SkipTenant table must be excluded:\n%s", out)
	}
	if !strings.Contains(out, "-- Excluded (shared, not tenant-scoped): plans") {
		t.Fatalf("header must list excluded tables:\n%s", out)
	}
	if !strings.Contains(out, "-- Asaka backup complete: 1 tables, 1 rows") {
		t.Fatalf("missing completion line:\n%s", out)
	}
}

func TestBackupRefusesWhenTenantCannotBeResolved(t *testing.T) {
	r, _ := newBackupFixture(t, tenantDDL)
	p := backupPanel(&Resource{Slug: "orders", Table: "orders"})
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(context.Context) (any, bool) { return nil, false }

	if resp := p.handleStreamingBackup(r); resp.Status != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", resp.Status)
	}
}

func TestBackupRequiresSuperAdminUnderRBAC(t *testing.T) {
	r, _ := newBackupFixture(t, plansDDL)
	p := backupPanel(&Resource{Slug: "plans", Table: "plans"})
	p.RBAC = &RBACConfig{Enabled: true, ResolveUserID: func(*web.Request) string { return "7" }}

	orig := rbacRolesLoader
	t.Cleanup(func() { rbacRolesLoader = orig })

	rbacRolesLoader = func(context.Context, *db.DB, string) ([]string, []RolePermissions, error) {
		return []string{"editor"}, []RolePermissions{{"*": {"*": true}}}, nil
	}
	if resp := p.handleStreamingBackup(r); resp.Status != http.StatusForbidden {
		t.Fatalf("non-super-admin must get 403, got %d", resp.Status)
	}

	rbacRolesLoader = func(context.Context, *db.DB, string) ([]string, []RolePermissions, error) {
		return []string{"super_admin"}, nil, nil
	}
	if resp := p.handleStreamingBackup(r); resp.Status != 0 && resp.Status != http.StatusOK {
		t.Fatalf("super admin must get 200, got %d", resp.Status)
	}

	p.RBAC.ResolveUserID = func(*web.Request) string { return "" }
	if resp := p.handleStreamingBackup(r); resp.Status != http.StatusForbidden {
		t.Fatalf("anonymous under RBAC must get 403, got %d", resp.Status)
	}
}

func TestBackupFailureIsNotMistakenForComplete(t *testing.T) {
	r, conn := newBackupFixture(t, plansDDL, `INSERT INTO plans (id, name) VALUES (1, 'x')`)
	p := backupPanel(
		&Resource{Slug: "plans", Table: "plans"},
		&Resource{Slug: "ghost", Table: "does_not_exist"},
	)

	raw, err, resp := runBackup(t, p, r, conn)
	if resp != nil {
		t.Fatalf("unexpected refusal: %v", resp)
	}
	if err == nil {
		t.Fatal("expected the stream to return the query error")
	}
	out, gzErr := gunzip(t, raw)
	if gzErr == nil {
		t.Fatalf("truncated dump must fail gzip verification, got clean read:\n%s", out)
	}
	if strings.Contains(out, "backup complete") {
		t.Fatalf("failed dump must not carry the completion line:\n%s", out)
	}
}

func TestBackupEncodesBinaryColumnsAsHex(t *testing.T) {
	r, conn := newBackupFixture(t,
		`CREATE TABLE files (id INTEGER PRIMARY KEY, body BLOB, label TEXT, ok BOOLEAN)`,
		`INSERT INTO files (id, body, label, ok) VALUES (1, X'00ff10', 'it''s', 1)`)
	p := backupPanel(&Resource{Slug: "files", Table: "files"})

	raw, err, resp := runBackup(t, p, r, conn)
	if resp != nil || err != nil {
		t.Fatalf("unexpected: %v %v", resp, err)
	}
	out, err := gunzip(t, raw)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if !strings.Contains(out, "X'00ff10'") {
		t.Fatalf("BLOB must be a hex literal:\n%s", out)
	}
	if !strings.Contains(out, "'it''s'") {
		t.Fatalf("text must be escaped:\n%s", out)
	}
}

func TestBackupSQLUsesDialectQuoting(t *testing.T) {
	if got := backupSelectSQL(DialectMySQL, "orders", "tenant_id"); got != "SELECT * FROM `orders` WHERE `tenant_id` = ?" {
		t.Fatalf("mysql: %s", got)
	}
	if got := backupSelectSQL(DialectPostgres, "orders", "tenant_id"); got != `SELECT * FROM "orders" WHERE "tenant_id" = $1` {
		t.Fatalf("postgres: %s", got)
	}
	if got := backupSelectSQL(DialectSQLite, "plans", ""); got != `SELECT * FROM "plans"` {
		t.Fatalf("unscoped: %s", got)
	}
}

func TestFormatSQLLiteralPerDialect(t *testing.T) {
	cases := []struct {
		d      Dialect
		v      any
		binary bool
		want   string
	}{
		{DialectPostgres, []byte{0xde, 0xad}, true, `'\xdead'::bytea`},
		{DialectMySQL, []byte{0xde, 0xad}, true, `X'dead'`},
		{DialectSQLite, []byte{0xde, 0xad}, true, `X'dead'`},
		{DialectMySQL, []byte(`a\b'c`), false, `'a\\b''c'`},
		{DialectPostgres, []byte(`a\b'c`), false, `'a\b''c'`},
		{DialectSQLite, true, false, `1`},
		{DialectPostgres, true, false, `TRUE`},
		{DialectPostgres, nil, false, `NULL`},
	}
	for _, tc := range cases {
		if got := formatSQLLiteral(tc.d, tc.v, tc.binary); got != tc.want {
			t.Errorf("formatSQLLiteral(%s, %v, %v) = %s, want %s", tc.d, tc.v, tc.binary, got, tc.want)
		}
	}
}

// G3: a nullability that could not be read is kept as "nullable", so a failing catalog is asked once.
func TestSortColumnNullabilityIsKeptWhenTheLookupFails(t *testing.T) {
	r, conn := newBackupFixture(t, `CREATE TABLE g3 (a INTEGER NOT NULL, b INTEGER NULL)`)
	p := New("T", "/admin").WithDialect(DialectSQLite)
	res := &Resource{Slug: "g3", Table: "g3"}
	if p.sortColumnNullable(r, conn, res, "a") || !p.sortColumnNullable(r, conn, res, "b") {
		t.Fatal("the catalog was not read: a is NOT NULL and b is NULL")
	}
	// A column that the catalog does not list.
	if !p.sortColumnNullable(r, conn, res, "missing") {
		t.Error("a column that is not in the catalog is not nullable")
	}
	if v, ok := p.nullableColumns.Load("g3\x00missing"); !ok || v != true {
		t.Errorf("the answer for a column with no row was not kept: %v %v", v, ok)
	}
	// A catalog that fails.
	_ = conn.Close()
	other := &Resource{Slug: "g3b", Table: "g3b"}
	if !p.sortColumnNullable(r, conn, other, "x") {
		t.Error("a failed lookup is not nullable")
	}
	if v, ok := p.nullableColumns.Load("g3b\x00x"); !ok || v != true {
		t.Errorf("the answer of a failed lookup was not kept: %v %v", v, ok)
	}
}

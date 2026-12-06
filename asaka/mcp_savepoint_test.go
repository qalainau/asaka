package asaka_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

// The caller can also run this against PostgreSQL/MySQL with ASAKA_TEST_DRIVER
// and ASAKA_TEST_DSN. No database credentials are embedded in the test.
func TestMCPVersionedActionSavepoints(t *testing.T) {
	for _, mode := range []string{"fail-first", "fail-last", "run", "deadlock", "serialization", "deadlock-last", "hidden-abort"} {
		t.Run(mode, func(t *testing.T) {
			dialect, dsn := asaka.DialectSQLite, "sqlite::memory:"
			switch os.Getenv("ASAKA_TEST_DRIVER") {
			case "postgres":
				dialect, dsn = asaka.DialectPostgres, os.Getenv("ASAKA_TEST_DSN")
			case "mysql":
				dialect, dsn = asaka.DialectMySQL, os.Getenv("ASAKA_TEST_DSN")
			}
			failID := int64(1)
			if mode == "fail-last" || mode == "deadlock-last" || mode == "hidden-abort" {
				failID = 2
			}
			action := asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(ctx context.Context, rec map[string]any, _ map[string]any) error {
				id := asaka.RecordInt(rec, "id")
				if _, err := db.From(ctx).ExecContext(ctx, fmt.Sprintf("UPDATE mcp_savepoint_items SET title='Done' WHERE id=%d", id)); err != nil {
					return err
				}
				if id == failID && mode == "hidden-abort" {
					// The database aborted the transaction (as MySQL does on a deadlock) and the action hid why.
					_, _ = db.From(ctx).ExecContext(ctx, "ROLLBACK")
					return errors.New("wrapped: something went wrong")
				}
				if id == failID {
					if mode == "deadlock" || mode == "serialization" || mode == "deadlock-last" {
						return &db.QueryError{Failure: db.Deadlock, Code: map[string]string{"deadlock": "40P01", "deadlock-last": "40P01", "serialization": "40001"}[mode], Err: errors.New(mode)}
					}
					// A SQL error aborts a PostgreSQL transaction until rollback to savepoint.
					_, err := db.From(ctx).ExecContext(ctx, "INSERT INTO mcp_savepoint_items (id) VALUES (1)")
					return err
				}
				return nil
			})
			if mode == "run" {
				action = asaka.NewAction("touch", "Touch").WithAPI().WithRun(func(ctx context.Context, _ []int64) (string, error) {
					_, err := db.From(ctx).ExecContext(ctx, "UPDATE mcp_savepoint_items SET title='Done'")
					if err != nil {
						return "", err
					}
					return "", errors.New("intentional batch failure")
				})
			}
			p := asaka.New("Test", "/admin").WithoutAuth().WithDialect(dialect).WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })}).WithMCP(asaka.MCPConfig{}).Register(&asaka.Resource{Slug: "items", Table: "mcp_savepoint_items", API: true, Columns: []asaka.Column{asaka.TextColumn("title", "Title")}, BulkActions: []asaka.Action{action}})
			c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn}))
			ctx := c.Context()
			for _, q := range []string{"DROP TABLE IF EXISTS mcp_savepoint_items", "CREATE TABLE mcp_savepoint_items (id BIGINT PRIMARY KEY,title VARCHAR(100))", "INSERT INTO mcp_savepoint_items VALUES (1,'Alpha'),(2,'Beta')"} {
				if _, err := db.From(ctx).ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { _, _ = db.From(ctx).ExecContext(ctx, "DROP TABLE mcp_savepoint_items") })
			versions := map[string]string{}
			for _, id := range []int{1, 2} {
				r := mcpCall(t, c, "items_get", map[string]any{"id": id})
				versions[fmt.Sprint(id)] = r["structuredContent"].(map[string]any)["data"].(map[string]any)["_version"].(string)
			}
			r := mcpCall(t, c, "items_touch", map[string]any{"ids": []int{1, 2}, "versions": versions})
			if mode == "deadlock" || mode == "serialization" || mode == "deadlock-last" || mode == "hidden-abort" {
				if r["isError"] != true {
					t.Fatalf("expected whole-call failure: %+v", r)
				}
				if mode != "hidden-abort" && !strings.Contains(fmt.Sprint(r["content"]), "serialization conflict") {
					t.Fatalf("unclear transaction failure: %+v", r)
				}
			} else {
				data, ok := r["structuredContent"].(map[string]any)
				if !ok {
					t.Fatalf("missing result: %+v", r)
				}
				wantDone, wantFailed := float64(1), float64(1)
				if mode == "run" {
					wantDone, wantFailed = 0, 2
				}
				if data["done"] != wantDone || data["failed"] != wantFailed {
					t.Fatalf("wrong counts: %+v", data)
				}
			}
			for _, id := range []int64{1, 2} {
				var title string
				if err := db.From(ctx).QueryRowContext(ctx, fmt.Sprintf("SELECT title FROM mcp_savepoint_items WHERE id=%d", id)).Scan(&title); err != nil {
					t.Fatal(err)
				}
				want := map[int64]string{1: "Alpha", 2: "Beta"}[id]
				if strings.HasPrefix(mode, "fail-") && id != failID {
					want = "Done"
				}
				if title != want {
					t.Errorf("id=%d title=%q want=%q", id, title, want)
				}
			}
		})
	}
}

func TestMCPRejectsDiscardConfirmationAtStartup(t *testing.T) {
	cfg := laraveltest.Config()
	cfg.Cache.Store = "discard"
	action := asaka.NewAction("touch", "Touch").WithAPI().WithConfirm("Confirm?").WithRun(func(context.Context, []int64) (string, error) { return "", nil })
	p := asaka.New("Test", "/admin").WithoutAuth().WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })}).WithMCP(asaka.MCPConfig{}).Register(&asaka.Resource{Slug: "items", Table: "items", API: true, BulkActions: []asaka.Action{action}})
	_, err := laravel.New(laravel.Options{Config: cfg, Env: config.NewEnv(nil), Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "cache") {
		t.Fatalf("expected cache startup error, got %v", err)
	}
}

func TestMCPWhitespaceBodyLimit(t *testing.T) {
	c := mcpClient(t).WithToken("test")
	req, _ := http.NewRequest("POST", "/api/admin/mcp", strings.NewReader(strings.Repeat(" ", 1<<20)+`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	mcpHTTP(c).Do(req).AssertStatus(413)
}

func TestMCPConfirmationRejectsNonRetainingCacheOverride(t *testing.T) {
	action := asaka.NewAction("touch", "Touch").WithAPI().WithConfirm("Confirm?").WithRun(func(context.Context, []int64) (string, error) {
		t.Error("confirmation executed with a non-retaining cache")
		return "", nil
	})
	p := asaka.New("Test", "/admin").WithoutAuth().WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })}).WithMCP(asaka.MCPConfig{}).WithTenancy("tenant_id", asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
		return []asaka.TenantOption{{ID: "1", Name: "One"}}, nil
	}}).Register(&asaka.Resource{Slug: "items", Table: "items", API: true, HeaderActions: []asaka.Action{action}})
	c := laraveltest.New(t, laravel.Options{Cache: cache.DiscardStore{}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": "", "APP_KEY": "test-key-for-confirmation-cache"}))
	first := mcpCall(t, c, "items_touch", map[string]any{})
	token := first["structuredContent"].(map[string]any)["confirmation"]
	result := mcpCall(t, c, "items_touch", map[string]any{"confirmation": token})
	if result["isError"] != true || !strings.Contains(fmt.Sprint(result["content"]), "atomic cache store") {
		t.Fatalf("unsafe cache accepted: %+v", result)
	}
}

func TestMCPHeaderConfirmationWithoutTenancy(t *testing.T) {
	calls := 0
	action := asaka.NewAction("touch", "Touch").WithAPI().WithConfirm("Confirm?").WithRun(func(context.Context, []int64) (string, error) { calls++; return "", nil })
	p := asaka.New("Test", "/admin").WithoutAuth().WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })}).WithMCP(asaka.MCPConfig{}).Register(&asaka.Resource{Slug: "items", Table: "items", API: true, HeaderActions: []asaka.Action{action}})
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": "", "APP_KEY": "test-key-for-confirmation-cache"}))
	first := mcpCall(t, c, "items_touch", map[string]any{})
	token := first["structuredContent"].(map[string]any)["confirmation"]
	if result := mcpCall(t, c, "items_touch", map[string]any{"confirmation": token}); result["isError"] == true || calls != 1 {
		t.Fatalf("second: %+v calls %d", result, calls)
	}
}

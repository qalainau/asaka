package asakatest_test

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/asaka/asakatest"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

type verifyOrder struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status" db:",default"`
}

func (verifyOrder) TableName() string { return "verify_orders" }

func TestVerifyAppOneLineOnSQLiteWithoutPriorWithContract(t *testing.T) {
	// Notice: panel does NOT call WithContract(...) before laraveltest.New mounts it!
	panel := asaka.New("Verify Admin", "/admin").
		WithDialect(asaka.DialectSQLite).
		WithoutAuth().
		WithSavedViews(asaka.SavedViewsConfig{
			Enabled: true,
			Owner: func(r *web.Request) string {
				if id := r.Session().ID(); id != "" {
					return id
				}
				return "anon"
			},
		}).
		Register(&asaka.Resource{
			Slug:          "orders",
			Model:         asaka.Model[verifyOrder](),
			Label:         "Orders",
			SingularLabel: "Order",
			HasViewPage:   true,
			Columns: []asaka.Column{
				asaka.TextColumn("title", "Title").MakeSortable().MakeSearchable(),
				asaka.TextColumn("status", "Status").MakeSortable(),
			},
			FormSchema: asaka.Schema(
				asaka.Section("Order",
					asaka.TextInput("title", "Title").MakeRequired().Node(),
					asaka.SelectInput("status", "Status", []asaka.Option{
						{Value: "pending", Label: "Pending"},
						{Value: "paid", Label: "Paid"},
					}).WithDefault("pending").MakeRequired().Node(),
				),
			),
		})

	opts := laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{asaka.Package(panel)},
		Migrations: []db.Migration{{
			Name: "2026_12_13_000001_create_verify_orders",
			Run: func(ctx context.Context) error {
				_, err := db.From(ctx).ExecContext(ctx, `CREATE TABLE verify_orders (
					id INTEGER PRIMARY KEY AUTOINCREMENT,
					title TEXT NOT NULL,
					status TEXT NOT NULL DEFAULT 'pending'
				)`)
				return err
			},
		}},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}
	env := map[string]string{
		"DATABASE_URL": "sqlite::memory:",
		"APP_KEY":      "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
	}
	client := laraveltest.New(t, opts, laraveltest.RefreshDatabase, laraveltest.Env(env))

	asakatest.AssertIndexRows(t, client, "/admin/orders", 0)
	asakatest.LiveCheck(client, "POST", "/admin/orders", "title", map[string]any{"title": "Valid"}).AssertStatus(204)
	asakatest.AssertLiveValid(t, client, "POST", "/admin/orders", "title", map[string]any{"title": "Valid"})
	asakatest.AssertLiveInvalid(t, client, "POST", "/admin/orders", "title", map[string]any{"title": ""})
	asakatest.AssertIndexRows(t, client, "/admin/orders", 0)

	// One-line verification runs SQLite Doctor + Form Contract + Valid Create + SavedViews isolation!
	asakatest.VerifyApp(t, panel, client, asakatest.ContractWrites(), asakatest.ContractSavedViews(nil))

	if panel.Contract != nil && panel.Contract.Enabled {
		// Cleanup runs after test returns; during test it is temporarily enabled.
	} else {
		t.Fatal("expected VerifyApp to enable Contract during execution")
	}
}

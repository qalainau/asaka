package asaka_test

import (
	"context"
	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"
	"go.laravel.com/web"
	"testing"
)

func TestRealDBDuplicateQueuedAction(t *testing.T) {
	e := realDBSetup(t)
	p := asaka.New("Duplicate test", "/admin").WithoutAuth().WithDialect(asaka.Dialect(e.conn.Dialect().String())).WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })})
	p.Register(&asaka.Resource{Slug: "widgets", Table: "asaka_ci_widgets", API: true, Columns: []asaka.Column{asaka.TextColumn("name", "Name")}, BulkActions: []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithForm(asaka.TextInput("note", "Note").Node()).WithEach(func(context.Context, map[string]any, map[string]any) error { return nil }).WithQueue()}})
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": e.dsn, "CACHE_STORE": "memory"}))
	c.Command("migrate").AssertSuccessful()
	_, err := e.conn.ExecContext(e.ctx, `INSERT INTO asaka_ci_widgets (name,qty) VALUES ('Alpha',1)`)
	if err != nil {
		t.Fatal(err)
	}
	jobs := queuetest.New(c)
	var id int64
	if err := e.conn.QueryRowContext(e.ctx, `SELECT id FROM asaka_ci_widgets WHERE name='Alpha'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"ids": []int64{id}, "data": map[string]any{"note": "ok"}}
	c.WithToken("test").PostJSON("/api/admin/widgets/actions/touch", payload).AssertStatus(202)
	c.WithToken("test").PostJSON("/api/admin/widgets/actions/touch", payload).AssertStatus(409)
	c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertSucceeded()
	c.WithToken("test").PostJSON("/api/admin/widgets/actions/touch", payload).AssertStatus(202)
}

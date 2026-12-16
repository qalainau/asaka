package asaka_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/event"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// BkRow is the row of every Resource of the bulk tests.
type BkRow struct {
	ID        int64
	Title     string
	Status    string
	TenantID  int64
	DeletedAt *time.Time
	CreatedAt *time.Time
	UpdatedAt *time.Time
}

func (BkRow) TableName() string { return "bk_rows" }

type BkUser struct{ ID int64 }

func bkSearchable(c asaka.Column) asaka.Column {
	c.Searchable = true
	return c
}

// bkAbility is the Update and the Delete ability of the model Resource.
func bkAbility(r *BkRow) auth.Ability[BkUser] {
	return func(context.Context, *BkUser) error {
		switch r.Title {
		case "locked":
			return auth.Deny("Locked by finance")
		case "hidden":
			return auth.DenyAsNotFound()
		case "nope":
			return auth.Allow(false)
		}
		return nil
	}
}

// bkRun records what the actions ran for.
type bkRun struct {
	mu        sync.Mutex
	runs      [][]int64
	each      []int64
	afterEach func(ctx context.Context, id int64)
}

func (b *bkRun) ran() [][]int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([][]int64(nil), b.runs...)
}

func (b *bkRun) touched() []int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]int64(nil), b.each...)
}

func (b *bkRun) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.runs, b.each = nil, nil
}

func (b *bkRun) actions() []asaka.Action {
	each := func(ctx context.Context, rec map[string]any, _ map[string]any) error {
		b.mu.Lock()
		b.each = append(b.each, asaka.RecordInt(rec, "id"))
		b.mu.Unlock()
		b.mu.Lock()
		hook := b.afterEach
		b.mu.Unlock()
		if hook != nil {
			hook(ctx, asaka.RecordInt(rec, "id"))
		}
		switch fmt.Sprint(rec["title"]) {
		case "shipped":
			return asaka.Reject("Already shipped")
		case "wrapped":
			return fmt.Errorf("step 2: %w", asaka.Reject("Wrapped reason"))
		case "emptyreject":
			return asaka.Reject("")
		case "boom":
			return errors.New("kaboom: connection string secret")
		}
		return nil
	}
	return []asaka.Action{
		{Name: "run", Label: "Run", Run: func(_ context.Context, ids []int64) (string, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.runs = append(b.runs, append([]int64(nil), ids...))
			return "ran", nil
		}},
		asaka.NewAction("each", "Each").WithEach(each),
		asaka.NewAction("each-stop", "Each stop").WithEach(each).StopOnFailure(),
		asaka.NewAction("each-small", "Each small").WithEach(each).WithBulkLimit(2),
		asaka.NewAction("each-big", "Each big").WithEach(each).WithBulkLimit(10),
		asaka.NewAction("authz", "Authz").WithEach(each).WithAuthorize(func(_ *web.Request, rec map[string]any) bool {
			return fmt.Sprint(rec["title"]) != "noauth"
		}),
	}
}

type bkEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	run    *bkRun
	driver string
	mu     sync.Mutex
	sqls   []string
}

func (e *bkEnv) selects() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, q := range e.sqls {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SELECT") && strings.Contains(q, "bk_rows") {
			n++
		}
	}
	return n
}

func (e *bkEnv) resetSQL() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sqls = nil
}

func bkSetup(t *testing.T, mutate ...func(p *asaka.Panel)) *bkEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)

	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatalf("open %s: %v", driver, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	sctx := conn.Context(context.Background())
	idCol, ts := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	switch driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	drop := []string{`DROP TABLE IF EXISTS bk_rows`, `DROP TABLE IF EXISTS activity_logs`}
	create := []string{
		fmt.Sprintf(`CREATE TABLE bk_rows (id %s, title VARCHAR(190) NOT NULL, status VARCHAR(40) NOT NULL DEFAULT '', tenant_id BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts, ts),
		fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(190) NOT NULL, record_id BIGINT NULL, action VARCHAR(190) NOT NULL, summary TEXT NOT NULL, changes TEXT NULL, created_at %s NULL)`, idCol, ts),
	}
	for _, s := range append(drop, create...) {
		if _, err := conn.ExecContext(sctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() {
		for _, s := range drop {
			_, _ = conn.ExecContext(sctx, s)
		}
	})

	run := &bkRun{}
	e := &bkEnv{run: run, driver: driver}
	p := asaka.New("Bulk Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.EnableActivityLog = true
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(ctx context.Context) (any, bool) {
		if req, ok := ctx.(*web.Request); ok {
			if v := req.Header.Get("X-Tenant"); v != "" {
				var n int64
				fmt.Sscan(v, &n)
				return n, true
			}
		}
		return nil, false
	}
	protect := func(_ *web.Request, record map[string]any) bool { return fmt.Sprint(record["title"]) != "protected" }
	plain := func(slug string, limit int) *asaka.Resource {
		return &asaka.Resource{
			Slug: slug, Table: "bk_rows", Label: "Rows", SingularLabel: "Row", SoftDeletes: true, BulkLimit: limit,
			Columns:     []asaka.Column{bkSearchable(asaka.TextColumn("title", "Title")), asaka.TextColumn("status", "Status")},
			Fields:      []asaka.Field{asaka.TextInput("title", "Title")},
			Filters:     []asaka.Filter{{Name: "status", Label: "Status", Options: []asaka.Option{{Value: "open", Label: "Open"}, {Value: "closed", Label: "Closed"}}}},
			BulkActions: run.actions(),
			Policy:      asaka.Policy{CanUpdateRecord: protect, CanDeleteRecord: protect},
			HeaderActions: []asaka.Action{
				{Name: "head", Label: "Head", Run: func(_ context.Context, ids []int64) (string, error) {
					run.mu.Lock()
					defer run.mu.Unlock()
					run.runs = append(run.runs, append([]int64{}, ids...))
					return "head ran", nil
				}},
				asaka.NewAction("head-denied", "Head denied").
					WithForm(asaka.FieldNode(asaka.TextInput("x", "X").MakeRequired())).
					WithRun(func(context.Context, []int64) (string, error) { return "no", nil }).
					WithAuthorize(func(*web.Request, map[string]any) bool { return false }),
			},
		}
	}
	p.Register(
		plain("bk-plain", 0),
		plain("bk-small", 3),
		&asaka.Resource{
			Slug: "bk-bare", Table: "bk_rows", Label: "Rows", SingularLabel: "Row", SoftDeletes: true, SkipTenant: true,
			Columns: []asaka.Column{asaka.TextColumn("title", "Title")},
			Fields:  []asaka.Field{asaka.TextInput("title", "Title")},
		},
		&asaka.Resource{
			Slug: "bk-model", Model: asaka.Model[BkRow](), Label: "Rows", SingularLabel: "Row", SoftDeletes: true,
			Columns:     []asaka.Column{asaka.TextColumn("title", "Title"), asaka.TextColumn("status", "Status")},
			Fields:      []asaka.Field{asaka.TextInput("title", "Title")},
			Filters:     []asaka.Filter{{Name: "status", Label: "Status", Options: []asaka.Option{{Value: "open", Label: "Open"}, {Value: "closed", Label: "Closed"}}}},
			BulkActions: run.actions(),
			Policy:      asaka.ModelPolicy(asaka.Abilities[BkRow, BkUser]{Update: bkAbility, Delete: bkAbility}),
		},
	)
	for _, m := range mutate {
		m(p)
	}

	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Routes:  laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
		QueryListener: func(_ context.Context, q db.ExecutedQuery) {
			e.mu.Lock()
			e.sqls = append(e.sqls, q.SQL)
			e.mu.Unlock()
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	e.client, e.ctx = client, client.Context()
	return e
}

// as sends requests as tenant 1, with an Inertia client that reads the props.
func (e *bkEnv) as(tenant string) *laraveltest.Client {
	c := e.client.ActingAs(&BkUser{ID: 1}).WithoutRedirects()
	if tenant != "" {
		c = c.WithHeader("X-Tenant", tenant)
	}
	return c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

func (e *bkEnv) seed(t *testing.T, tenant int64, status string, titles ...string) []int64 {
	t.Helper()
	var ids []int64
	for _, title := range titles {
		row := BkRow{Title: title, Status: status, TenantID: tenant}
		if err := model.Create(event.Muted(e.ctx), &row); err != nil {
			t.Fatalf("seed row: %v", err)
		}
		ids = append(ids, row.ID)
	}
	return ids
}

func (e *bkEnv) row(t *testing.T, id int64) BkRow {
	t.Helper()
	r, err := model.Find[BkRow](e.ctx, id)
	if err != nil {
		t.Fatalf("find row %d: %v", id, err)
	}
	return r
}

func (e *bkEnv) deleted(t *testing.T, id int64) bool { return e.row(t, id).DeletedAt != nil }

type bkEntry struct {
	ID     any    `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Code   string `json:"code"`
}

type bkResult struct {
	Token        string    `json:"token"`
	RequestID    string    `json:"request_id"`
	Action       string    `json:"action"`
	Total        int       `json:"total"`
	Done         int       `json:"done"`
	Rejected     int       `json:"rejected"`
	Failed       int       `json:"failed"`
	Skipped      int       `json:"skipped"`
	Blocked      bool      `json:"blocked"`
	AllOrNothing bool      `json:"all_or_nothing"`
	Entries      []bkEntry `json:"entries"`
	More         int       `json:"more"`
	RefusedIDs   []int64   `json:"refused_ids"`
}

// result reads the banner that the next list page carries.
func (e *bkEnv) result(t *testing.T, as *laraveltest.Client, slug string) bkResult {
	t.Helper()
	body := as.Get("/admin/" + slug).AssertOK().Body
	var page struct {
		Props struct {
			BulkResult *bkResult `json:"bulk_result"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("decode page: %v", err)
	}
	if page.Props.BulkResult == nil {
		t.Fatalf("the list has no bulk_result (%d bytes of page)", len(body))
	}
	return *page.Props.BulkResult
}

func (r bkResult) entry(t *testing.T, id int64) bkEntry {
	t.Helper()
	for _, en := range r.Entries {
		if fmt.Sprint(en.ID) == fmt.Sprint(id) {
			return en
		}
	}
	t.Fatalf("the result lists no row %d: %+v", id, r.Entries)
	return bkEntry{}
}

func bkAll(query map[string]any, except ...int64) map[string]any {
	return map[string]any{"selection": map[string]any{"mode": "all", "query": query, "except": except}}
}

func bkIDs(ids []int64, except ...int64) map[string]any {
	return map[string]any{"selection": map[string]any{"mode": "ids", "ids": ids, "except": except}}
}

func sameIDs(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[int64]int{}
	for _, id := range got {
		seen[id]++
	}
	for _, id := range want {
		seen[id]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// 1: "all" reads the rows again with the list's own filters; the body cannot widen it.
func TestBulkSelectAllMatchingUsesTheServersFilters(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	open := e.seed(t, 1, "open", "a", "b", "c", "d", "e", "f")
	closed := e.seed(t, 1, "closed", "g", "h", "i")
	other := e.seed(t, 2, "open", "x", "y")
	gone := e.seed(t, 1, "open", "gone")
	now := time.Now()
	if _, err := db.Table("bk_rows").WhereEq("id", gone[0]).Update(e.ctx, db.Values{"deleted_at": now}); err != nil {
		t.Fatal(err)
	}

	for _, slug := range []string{"bk-plain", "bk-model"} {
		e.run.reset()
		as.PostJSON("/admin/"+slug+"/actions/each", bkAll(map[string]any{"filter_status": "open"}, open[1])).AssertFound()
		want := append(append([]int64(nil), open[:1]...), open[2:]...)
		if got := e.run.touched(); !sameIDs(got, want) {
			t.Fatalf("%s: the action ran for %v, want the open rows without the excluded one: %v", slug, got, want)
		}

		// A body that tries to widen the selection: other filter names, a tenant, ids and a count.
		e.run.reset()
		as.PostJSON("/admin/"+slug+"/actions/each", map[string]any{
			"ids": []int64{other[0], closed[0]},
			"selection": map[string]any{
				"mode": "all", "ids": []int64{other[0], closed[0]}, "total": 9999,
				"query": map[string]any{"filter_status": "open", "tenant_id": "2", "filter_tenant_id": "2", "deleted_at": "x", "id": other[0]},
			},
		}).AssertFound()
		want = append([]int64(nil), open...)
		if got := e.run.touched(); !sameIDs(got, want) {
			t.Fatalf("%s: a widened body ran the action for %v, want only %v", slug, got, want)
		}

		// No filter at all is every live row of this tenant, nothing of the other tenant, nothing deleted.
		e.run.reset()
		as.PostJSON("/admin/"+slug+"/actions/each", bkAll(map[string]any{})).AssertFound()
		want = append(append([]int64(nil), open...), closed...)
		if got := e.run.touched(); !sameIDs(got, want) {
			t.Fatalf("%s: an unfiltered selection ran the action for %v, want %v", slug, got, want)
		}
		// The rows of the other tenant and the deleted one were never selected, not even to be skipped.
		if r := e.result(t, as, slug); r.Total != len(want) || r.Skipped != 0 {
			t.Fatalf("%s: result = %+v, want exactly the %d rows of this tenant", slug, r, len(want))
		}
	}

	// A search is the list's search.
	e.run.reset()
	as.PostJSON("/admin/bk-plain/actions/each", bkAll(map[string]any{"search": "g"})).AssertFound()
	if got := e.run.touched(); !sameIDs(got, closed[:1]) {
		t.Fatalf("a search selected %v, want %v", got, closed[:1])
	}
}

// 1b: the ids of a picked selection can be cut down with except, too.
func TestBulkExceptAppliesToPickedIDs(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "b", "c")
	as.PostJSON("/admin/bk-plain/actions/each", bkIDs(ids, ids[1])).AssertFound()
	if got := e.run.touched(); !sameIDs(got, []int64{ids[0], ids[2]}) {
		t.Fatalf("the action ran for %v, want the picked rows without the excluded one", got)
	}
	// The old way of sending ids still works.
	e.run.reset()
	as.PostJSON("/admin/bk-plain/actions/each", map[string]any{"ids": ids}).AssertFound()
	if got := e.run.touched(); !sameIDs(got, ids) {
		t.Fatalf("a plain ids body ran the action for %v, want %v", got, ids)
	}
}

// 2: the limit is the panel's or the Resource's; the Demo guard is gone from the library.
func TestBulkLimit(t *testing.T) {
	e := bkSetup(t, func(p *asaka.Panel) { p.WithBulkLimit(5) })
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "b", "c", "d", "e", "f")

	// The Resource's limit (3) wins over the panel's (5).
	res := as.PostJSON("/admin/bk-small/actions/each", bkIDs(ids[:4]))
	res.AssertStatus(http.StatusUnprocessableEntity)
	if !strings.Contains(res.Body, "3") {
		t.Fatalf("the refusal does not say the limit: %s", res.Body)
	}
	if len(e.run.touched()) != 0 {
		t.Fatal("an action ran although the selection was over the limit")
	}
	as.PostJSON("/admin/bk-small/actions/each", bkIDs(ids[:3])).AssertFound()
	if len(e.run.touched()) != 3 {
		t.Fatalf("the action ran for %v, want 3 rows", e.run.touched())
	}

	// The panel's limit (5) applies to "all", which counts what matches (6) and not what the body says.
	e.run.reset()
	as.PostJSON("/admin/bk-plain/actions/each", bkAll(map[string]any{})).AssertStatus(http.StatusUnprocessableEntity)
	as.PostJSON("/admin/bk-plain/bulk-delete", bkAll(map[string]any{})).AssertStatus(http.StatusUnprocessableEntity)
	as.PostJSON("/admin/bk-model/bulk-delete", bkAll(map[string]any{})).AssertStatus(http.StatusUnprocessableEntity)
	if len(e.run.touched()) != 0 || e.deleted(t, ids[0]) {
		t.Fatal("something ran although the selection was over the limit")
	}
	// except brings it under the limit.
	as.PostJSON("/admin/bk-plain/actions/each", bkAll(map[string]any{}, ids[0])).AssertFound()
	if len(e.run.touched()) != 5 {
		t.Fatalf("the action ran for %v, want 5 rows", e.run.touched())
	}
}

func TestTheLibraryHasNoDemoGuard(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "Demo guard") {
			t.Errorf("%s still has a hard-coded Demo guard", f.Name())
		}
	}
}

// 3: a bulk delete or action with a refused row does nothing, says which row and why, and goes on once the row is left out.
func TestBulkRefusalIsAResultAndContinuesWithoutTheRefusedRows(t *testing.T) {
	type tc struct {
		slug   string
		titles []string
		refuse int // the index of the refused row
		reason string
	}
	for _, c := range []tc{
		{"bk-plain", []string{"a", "protected", "c"}, 1, "You do not have permission."},
		{"bk-model", []string{"a", "locked", "c"}, 1, "Locked by finance"},
		{"bk-model", []string{"a", "nope", "c"}, 1, "You do not have permission."},
	} {
		t.Run(c.slug+"/"+c.titles[c.refuse], func(t *testing.T) {
			e := bkSetup(t)
			as := e.as("1")
			ids := e.seed(t, 1, "open", c.titles...)
			refused := ids[c.refuse]
			rest := []int64{ids[0], ids[2]}

			// Delete.
			as.PostJSON("/admin/"+c.slug+"/bulk-delete", bkIDs(ids)).AssertFound()
			for _, id := range ids {
				if e.deleted(t, id) {
					t.Fatalf("a refused bulk delete deleted row %d", id)
				}
			}
			r := e.result(t, as, c.slug)
			if r.Done != 0 || r.Rejected != 1 || r.Skipped != 2 || r.Failed != 0 || r.Total != 3 || !r.Blocked || !r.AllOrNothing {
				t.Fatalf("result = %+v, want 0 done, 1 rejected, 2 skipped, blocked", r)
			}
			en := r.entry(t, refused)
			if en.Status != "rejected" || en.Reason != c.reason || en.Label != c.titles[c.refuse] {
				t.Fatalf("the refused row = %+v, want rejected with %q and its title", en, c.reason)
			}
			if !sameIDs(r.RefusedIDs, []int64{refused}) {
				t.Fatalf("refused_ids = %v, want [%d]", r.RefusedIDs, refused)
			}
			if again := as.Get("/admin/" + c.slug).AssertOK().Body; strings.Contains(again, `"bulk_result":{`) {
				t.Logf("flash on 2nd page: %.200s", again[strings.Index(again, `"bulk_result"`):])
				t.Fatal("the result stayed for a second page")
			}

			// Continue without the refused row: the same request with it in except.
			as.PostJSON("/admin/"+c.slug+"/bulk-delete", bkIDs(ids, refused)).AssertFound()
			for _, id := range rest {
				if !e.deleted(t, id) {
					t.Fatalf("row %d was not deleted after leaving the refused row out", id)
				}
			}
			if e.deleted(t, refused) {
				t.Fatal("the refused row was deleted")
			}
			r = e.result(t, as, c.slug)
			if r.Done != 2 || r.Rejected != 0 || r.Blocked {
				t.Fatalf("result after continuing = %+v, want 2 done", r)
			}

			// A Run action stops the same way, and does not run.
			e.run.reset()
			fresh := e.seed(t, 1, "open", c.titles...)
			as.PostJSON("/admin/"+c.slug+"/actions/run", bkIDs(fresh)).AssertFound()
			if len(e.run.ran()) != 0 {
				t.Fatal("Run was called although a row was refused")
			}
			r = e.result(t, as, c.slug)
			if r.Rejected != 1 || r.Skipped != 2 || r.Done != 0 || !r.Blocked || r.entry(t, fresh[c.refuse]).Reason != c.reason {
				t.Fatalf("run result = %+v", r)
			}
			as.PostJSON("/admin/"+c.slug+"/actions/run", bkIDs(fresh, fresh[c.refuse])).AssertFound()
			ran := e.run.ran()
			if len(ran) != 1 || !sameIDs(ran[0], []int64{fresh[0], fresh[2]}) {
				t.Fatalf("Run was called with %v, want the two rows that were not refused", ran)
			}
			if r = e.result(t, as, c.slug); r.Done != 2 || r.Rejected != 0 {
				t.Fatalf("run result after continuing = %+v", r)
			}
		})
	}
}

// 3b: a row that the ability hides (DenyAsNotFound) or that is gone is skipped as not found and does not stop the others.
func TestBulkHiddenAndMissingRowsAreSkippedNotRefused(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "hidden", "c")
	elsewhere := e.seed(t, 2, "open", "x")
	as.PostJSON("/admin/bk-model/bulk-delete", bkIDs([]int64{ids[0], ids[1], ids[2], elsewhere[0], 987654})).AssertFound()
	if !e.deleted(t, ids[0]) || !e.deleted(t, ids[2]) || e.deleted(t, ids[1]) || e.deleted(t, elsewhere[0]) {
		t.Fatal("a hidden or foreign row changed the outcome for the others")
	}
	r := e.result(t, as, "bk-model")
	if r.Done != 2 || r.Skipped != 3 || r.Rejected != 0 || r.Blocked {
		t.Fatalf("result = %+v, want 2 done and 3 skipped", r)
	}
	// The result does not list the other tenant's row as refused or failed; it is only counted as skipped.
	for _, en := range r.Entries {
		if fmt.Sprint(en.ID) == fmt.Sprint(elsewhere[0]) {
			t.Fatalf("result lists a foreign row: %+v", r.Entries)
		}
	}
	if r.Total != 5 {
		t.Fatalf("total = %d, want the 5 ids that were sent", r.Total)
	}
}

// 4: WithEach goes record by record.
func TestWithEachReportsEachRecord(t *testing.T) {
	for _, slug := range []string{"bk-plain", "bk-model"} {
		t.Run(slug, func(t *testing.T) {
			e := bkSetup(t)
			as := e.as("1")
			protectedTitle, protectedReason := "protected", "You do not have permission."
			if slug == "bk-model" {
				protectedTitle, protectedReason = "locked", "Locked by finance"
			}
			ids := e.seed(t, 1, "open", "ok1", "shipped", "boom", protectedTitle, "ok2")
			missing := int64(987654)
			sel := append(append([]int64(nil), ids...), missing)

			as.PostJSON("/admin/"+slug+"/actions/each", bkIDs(sel)).AssertFound()
			if got := e.run.touched(); !sameIDs(got, []int64{ids[0], ids[1], ids[2], ids[4]}) {
				t.Fatalf("Each ran for %v, want every row the policy lets through", got)
			}
			r := e.result(t, as, slug)
			if r.Total != 6 || r.Done != 2 || r.Rejected != 2 || r.Failed != 1 || r.Skipped != 1 || r.Blocked || r.AllOrNothing {
				t.Fatalf("result = %+v, want 2 done, 2 rejected, 1 failed, 1 skipped", r)
			}
			if en := r.entry(t, ids[1]); en.Status != "rejected" || en.Reason != "Already shipped" {
				t.Fatalf("Reject = %+v", en)
			}
			if en := r.entry(t, ids[3]); en.Status != "rejected" || en.Reason != protectedReason {
				t.Fatalf("policy = %+v", en)
			}
			en := r.entry(t, ids[2])
			if en.Status != "failed" || strings.Contains(en.Reason, "kaboom") || strings.Contains(en.Reason, "secret") || en.Reason == "" {
				t.Fatalf("a failure must say it failed and keep the error out of the screen: %+v", en)
			}
			if len(r.RefusedIDs) != 0 {
				t.Fatalf("an each action has no refused_ids to continue with: %v", r.RefusedIDs)
			}
			if r.Done+r.Rejected+r.Failed+r.Skipped != r.Total {
				t.Fatal("the counts do not add up to the total")
			}

			// StopOnFailure: the first failure stops the rest; a rejection does not.
			e.run.reset()
			as.PostJSON("/admin/"+slug+"/actions/each-stop", bkIDs([]int64{ids[1], ids[0], ids[2], ids[4], ids[0]})).AssertFound()
			if got := e.run.touched(); !sameIDs(got, []int64{ids[1], ids[0], ids[2]}) {
				t.Fatalf("each-stop ran for %v, want it to stop after the failure", got)
			}
			r = e.result(t, as, slug)
			if r.Total != 4 || r.Done != 1 || r.Rejected != 1 || r.Failed != 1 || r.Skipped != 1 {
				t.Fatalf("each-stop result = %+v", r)
			}
		})
	}
}

// 4b: Authorize refuses a record of an each action, with the default reason.
func TestWithEachRefusesWhatAuthorizeRefuses(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "noauth")
	as.PostJSON("/admin/bk-plain/actions/authz", bkIDs(ids)).AssertFound()
	r := e.result(t, as, "bk-plain")
	if r.Done != 1 || r.Rejected != 1 || r.entry(t, ids[1]).Reason != "You do not have permission." {
		t.Fatalf("result = %+v", r)
	}
	if got := e.run.touched(); !sameIDs(got, ids[:1]) {
		t.Fatalf("Each ran for %v", got)
	}
}

// 5: ten thousand rows are read in chunks of 500, not one by one.
func TestBulkReadsTenThousandRowsInChunks(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	const n = 10000
	for i := 0; i < n; i += 500 {
		rows := make([]db.Values, 0, 500)
		for j := 0; j < 500; j++ {
			rows = append(rows, db.Values{"title": fmt.Sprintf("row %d", i+j), "status": "open", "tenant_id": 1})
		}
		if err := db.Table("bk_rows").Insert(e.ctx, rows...); err != nil {
			t.Fatal(err)
		}
	}

	e.resetSQL()
	start := time.Now()
	as.PostJSON("/admin/bk-plain/actions/each", bkAll(map[string]any{"filter_status": "open"})).AssertFound()
	took := time.Since(start)
	selects := e.selects()
	t.Logf("%s: WithEach on %d rows: %v, %d SELECTs of bk_rows", e.driver, n, took, selects)
	if got := len(e.run.touched()); got != n {
		t.Fatalf("Each ran for %d rows, want %d", got, n)
	}
	if selects > 1+n/500+2 {
		t.Fatalf("%d SELECTs for %d rows; want about one per 500 rows", selects, n)
	}
	if took > 10*time.Second {
		t.Fatalf("WithEach on %d rows took %v", n, took)
	}
	if r := e.result(t, as, "bk-plain"); r.Done != n || r.Total != n || len(r.Entries) != 0 {
		t.Fatalf("result = done %d of %d with %d entries", r.Done, r.Total, len(r.Entries))
	}

	e.resetSQL()
	start = time.Now()
	as.PostJSON("/admin/bk-plain/bulk-delete", bkAll(map[string]any{})).AssertFound()
	took = time.Since(start)
	selects = e.selects()
	t.Logf("%s: bulk delete of %d rows: %v, %d SELECTs of bk_rows", e.driver, n, took, selects)
	var left int
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT COUNT(*) FROM bk_rows WHERE deleted_at IS NULL`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d rows are left after deleting all", left)
	}
	if selects > 1+n/500+3 {
		t.Fatalf("%d SELECTs to delete %d rows; want about one per 500 rows", selects, n)
	}
	if took > 10*time.Second {
		t.Fatalf("bulk delete of %d rows took %v", n, took)
	}
}

// 4c: a Resource whose key is a uuid takes the same selection and gives the same result.
// The model's Deleted event fires once for each deleted record, as before.
func TestBulkDeleteOfAUUIDResource(t *testing.T) {
	e := mbSetup(t)
	as := e.page("")
	for i := 1; i <= 6; i++ {
		e.http("").PostJSON("/admin/mb-tags", map[string]any{"name": fmt.Sprintf("tag-%d", i)}).AssertStatus(http.StatusFound)
		time.Sleep(2 * time.Millisecond)
	}
	tags, err := model.Query[MbTag]().Get(e.ctx)
	if err != nil || len(tags) != 6 {
		t.Fatalf("tags = %v err = %v", tags, err)
	}
	read := func() (r struct {
		Done, Rejected, Failed, Skipped, Total int
		Entries                                []bkEntry
	}) {
		var page struct {
			Props struct {
				BulkResult *struct {
					Done, Rejected, Failed, Skipped, Total int
					Entries                                []bkEntry
				} `json:"bulk_result"`
			} `json:"props"`
		}
		body := as.Get("/admin/mb-tags").AssertOK().Body
		if err := json.Unmarshal([]byte(body), &page); err != nil || page.Props.BulkResult == nil {
			t.Fatalf("no result on the list: %v", err)
		}
		return *page.Props.BulkResult
	}
	left := func() int {
		rows, _ := model.Query[MbTag]().Get(e.ctx)
		return len(rows)
	}

	// Picked: keys as strings; a number, text that is no uuid and a repeat are not keys of the model.
	picked := []any{tags[0].ID.String(), tags[1].ID.String(), tags[0].ID.String(), 42, "not-a-uuid", tags[2].ID.String()}
	as.PostJSON("/admin/mb-tags/bulk-delete", map[string]any{"selection": map[string]any{"mode": "ids", "ids": picked, "except": []string{tags[2].ID.String()}}}).AssertFound()
	if left() != 4 {
		t.Fatalf("tags left = %d, want 4", left())
	}
	if r := read(); r.Done != 2 || r.Skipped != 2 || r.Total != 4 || r.Rejected != 0 {
		t.Fatalf("result = %+v, want 2 done, 2 skipped (42 and not-a-uuid)", r)
	}
	if got := e.events.snapshot().tagDeleted; got != 2 {
		t.Fatalf("Deleted events = %d, want one for each deleted record", got)
	}

	// All, without the one that is excluded.
	as.PostJSON("/admin/mb-tags/bulk-delete", bkAllStrings(map[string]any{}, tags[3].ID.String())).AssertFound()
	rest, _ := model.Query[MbTag]().Get(e.ctx)
	if len(rest) != 1 || rest[0].ID != tags[3].ID {
		t.Fatalf("tags left = %v, want only the excluded one", rest)
	}
	if r := read(); r.Done != 3 || r.Total != 3 {
		t.Fatalf("result = %+v, want 3 done", r)
	}
	if got := e.events.snapshot().tagDeleted; got != 5 {
		t.Fatalf("Deleted events = %d, want 5", got)
	}
}

func bkAllStrings(query map[string]any, except ...string) map[string]any {
	return map[string]any{"selection": map[string]any{"mode": "all", "query": query, "except": except}}
}

func (e *bkEnv) activityCount(t *testing.T, like string) int {
	t.Helper()
	var n int
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT COUNT(*) FROM activity_logs WHERE action LIKE '`+like+`'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// C1 (server side): a header action takes no selection, whatever the body says.
func TestHeaderActionIgnoresAnySelectionInTheBody(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "b", "c")
	as.PostJSON("/admin/bk-plain/actions/head", map[string]any{
		"ids":       ids,
		"selection": map[string]any{"mode": "all", "query": map[string]any{}},
	}).AssertFound()
	ran := e.run.ran()
	if len(ran) != 1 || len(ran[0]) != 0 {
		t.Fatalf("a header action was given %v, want no ids", ran)
	}
}

// L7: a header action's Authorize is asked before the body is read or validated.
func TestHeaderActionAuthorizeComesBeforeTheBody(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	as.PostJSON("/admin/bk-plain/actions/head-denied", map[string]any{"data": map[string]any{}}).AssertForbidden()
}

// H1: the result carries the request id that the screen sent, so "continue" resends only the request it belongs to.
func TestBulkResultEchoesTheRequestID(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "protected")
	body := bkIDs(ids)
	body["request_id"] = "req-123"
	as.PostJSON("/admin/bk-plain/bulk-delete", body).AssertFound()
	if r := e.result(t, as, "bk-plain"); r.RequestID != "req-123" {
		t.Fatalf("request_id = %q, want the one that was sent", r.RequestID)
	}
	as.PostJSON("/admin/bk-plain/bulk-delete", bkIDs(ids)).AssertFound()
	if r := e.result(t, as, "bk-plain"); r.RequestID != "" {
		t.Fatalf("request_id = %q, want none", r.RequestID)
	}
}

// M2: a request that ended stops a WithEach run; the rest are skipped.
func TestWithEachStopsWhenTheRequestEnds(t *testing.T) {
	e := bkSetup(t)
	ids := e.seed(t, 1, "open", "a", "b", "c", "d")
	var cancel context.CancelFunc
	as := e.as("1").WithContext(func(ctx context.Context) context.Context {
		ctx, cancel = context.WithCancel(ctx)
		return ctx
	})
	e.run.afterEach = func(ctx context.Context, id int64) {
		if id == ids[1] {
			cancel()
			// v0.4.0's HTTP/1.1 connBody propagates parent cancellation via context.AfterFunc.
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
	as.PostJSON("/admin/bk-plain/actions/each", bkIDs(ids)).AssertFound()
	if got := e.run.touched(); !sameIDs(got, ids[:2]) {
		t.Fatalf("Each ran for %v, want it to stop after the request ended", got)
	}
	e.run.afterEach = nil
	r := e.result(t, e.as("1"), "bk-plain")
	if r.Done != 2 || r.Skipped != 2 {
		t.Fatalf("result = %+v, want 2 done and 2 skipped", r)
	}
}

// M3: a wrapped Reject is a rejection; an empty reason gets the default one.
func TestWithEachReadsWrappedAndEmptyRejects(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "wrapped", "emptyreject")
	as.PostJSON("/admin/bk-plain/actions/each", bkIDs(ids)).AssertFound()
	r := e.result(t, as, "bk-plain")
	if r.Rejected != 2 || r.Failed != 0 {
		t.Fatalf("result = %+v, want 2 rejected", r)
	}
	if en := r.entry(t, ids[0]); en.Reason != "Wrapped reason" {
		t.Fatalf("wrapped = %+v", en)
	}
	if en := r.entry(t, ids[1]); en.Reason != "Refused." {
		t.Fatalf("empty = %+v, want the default reason", en)
	}
}

// M5: an action can have a limit of its own.
func TestActionBulkLimit(t *testing.T) {
	e := bkSetup(t, func(p *asaka.Panel) { p.WithBulkLimit(3) })
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "b", "c", "d", "e")
	as.PostJSON("/admin/bk-plain/actions/each-big", bkIDs(ids)).AssertFound()
	if len(e.run.touched()) != 5 {
		t.Fatalf("each-big ran for %v, want all 5", e.run.touched())
	}
	as.PostJSON("/admin/bk-plain/actions/each", bkIDs(ids)).AssertStatus(http.StatusUnprocessableEntity)
	as.PostJSON("/admin/bk-plain/bulk-delete", bkIDs(ids)).AssertStatus(http.StatusUnprocessableEntity)
	e.run.reset()
	as.PostJSON("/admin/bk-plain/actions/each-small", bkIDs(ids[:3])).AssertStatus(http.StatusUnprocessableEntity)
	as.PostJSON("/admin/bk-plain/actions/each-small", bkIDs(ids[:2])).AssertFound()
	if len(e.run.touched()) != 2 {
		t.Fatalf("each-small ran for %v", e.run.touched())
	}
}

// L1: every delete path reads the rows first; a row that is already deleted or missing is skipped, never done, and not touched again.
func TestBulkDeleteSkipsDeletedAndMissingRows(t *testing.T) {
	for _, slug := range []string{"bk-model", "bk-plain", "bk-bare"} {
		t.Run(slug, func(t *testing.T) {
			e := bkSetup(t)
			as := e.as("1")
			ids := e.seed(t, 1, "open", "a", "trashed")
			before := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
			if _, err := db.Table("bk_rows").WhereEq("id", ids[1]).Update(e.ctx, db.Values{"deleted_at": before}); err != nil {
				t.Fatal(err)
			}
			as.PostJSON("/admin/"+slug+"/bulk-delete", bkIDs([]int64{ids[0], ids[1], 987654})).AssertFound()
			r := e.result(t, as, slug)
			if r.Done != 1 || r.Skipped != 2 || r.Rejected != 0 || r.Total != 3 {
				t.Fatalf("result = %+v, want 1 done and 2 skipped", r)
			}
			if !e.deleted(t, ids[0]) {
				t.Fatal("the live row was not deleted")
			}
			got := e.row(t, ids[1])
			if got.DeletedAt == nil || !got.DeletedAt.UTC().Truncate(time.Second).Equal(before) {
				t.Fatalf("the deleted row was touched again: %v, want %v", got.DeletedAt, before)
			}
		})
	}
}

// L2: a run that changed nothing writes no activity.
func TestRefusedBulkRunsWriteNoActivity(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "protected")
	as.PostJSON("/admin/bk-plain/actions/run", bkIDs(ids)).AssertFound()
	as.PostJSON("/admin/bk-plain/bulk-delete", bkIDs(ids)).AssertFound()
	if n := e.activityCount(t, "%"); n != 0 {
		t.Fatalf("%d activity rows after two refused runs, want none", n)
	}
	as.PostJSON("/admin/bk-plain/actions/run", bkIDs(ids[:1])).AssertFound()
	if n := e.activityCount(t, "action:run"); n != 1 {
		t.Fatalf("%d activity rows after a run that changed rows, want 1", n)
	}
}

// L4: if more rows match than the screen showed, the server refuses and asks to review.
func TestBulkSelectAllRefusesWhenTheListGrew(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "b", "c", "d", "e", "f")
	body := func(max int, except ...int64) map[string]any {
		b := bkAll(map[string]any{}, except...)
		b["selection"].(map[string]any)["expected_max"] = max
		return b
	}
	res := as.PostJSON("/admin/bk-plain/actions/each", body(5))
	res.AssertStatus(http.StatusConflict)
	if !strings.Contains(res.Body, "list changed") {
		t.Fatalf("the refusal does not say why: %s", res.Body)
	}
	as.PostJSON("/admin/bk-plain/bulk-delete", body(5)).AssertStatus(http.StatusConflict)
	if len(e.run.touched()) != 0 || e.deleted(t, ids[0]) {
		t.Fatal("something ran although the list had grown")
	}
	as.PostJSON("/admin/bk-plain/actions/each", body(5, ids[0])).AssertFound()
	if len(e.run.touched()) != 5 {
		t.Fatalf("each ran for %v, want 5", e.run.touched())
	}
	e.run.reset()
	as.PostJSON("/admin/bk-plain/actions/each", body(6)).AssertFound()
	if len(e.run.touched()) != 6 {
		t.Fatalf("each ran for %v, want 6", e.run.touched())
	}
}

// L8: repeats do not count against the limit.
func TestBulkLimitCountsDistinctIDs(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "a", "b")
	as.PostJSON("/admin/bk-small/actions/each", bkIDs([]int64{ids[0], ids[0], ids[0], ids[0], ids[1]})).AssertFound()
	if len(e.run.touched()) != 2 {
		t.Fatalf("each ran for %v, want 2", e.run.touched())
	}
}

// (a): refused_ids that would not fit are not sent at all, since a part of them would not let the run through.
func TestRefusedIDsAreCapped(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	rows := make([]db.Values, 0, 1100)
	for i := 0; i < 1100; i++ {
		rows = append(rows, db.Values{"title": "protected", "status": "open", "tenant_id": 1})
	}
	if err := db.Table("bk_rows").Insert(e.ctx, rows...); err != nil {
		t.Fatal(err)
	}
	as.PostJSON("/admin/bk-plain/bulk-delete", bkAll(map[string]any{})).AssertFound()
	r := e.result(t, as, "bk-plain")
	if r.Rejected != 1100 || !r.Blocked || len(r.Entries) != 100 || r.More != 1000 {
		t.Fatalf("result = rejected %d, %d entries, more %d", r.Rejected, len(r.Entries), r.More)
	}
	if len(r.RefusedIDs) != 0 {
		t.Fatalf("%d refused ids sent, want none past the cap", len(r.RefusedIDs))
	}
}

// The banner shows a mixed result; a success flash next to it would say the opposite.
func TestMixedBulkResultFlashesNoSuccessMessage(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	ids := e.seed(t, 1, "open", "ok1", "shipped")

	as.PostJSON("/admin/bk-plain/actions/each", bkIDs(ids)).AssertFound()
	page := as.Get("/admin/bk-plain").AssertOK()
	if f := page.Prop[string]("flash"); f != "" {
		t.Fatalf("a mixed result flashed %q next to its banner", f)
	}
	if page.Prop[float64]("bulk_result.rejected") < 1 {
		t.Fatal("the banner lost the refused row")
	}

	e.run.reset()
	ok := e.seed(t, 1, "open", "ok2")
	as.PostJSON("/admin/bk-plain/actions/each", bkIDs(ok)).AssertFound()
	if f := as.Get("/admin/bk-plain").AssertOK().Prop[string]("flash"); f == "" {
		t.Fatal("a clean run lost its message")
	}
}

// A header action whose Authorize refuses the user is not in the page's schema (it was shown and then refused).
func TestHeaderActionThatAuthorizeRefusesIsNotOnThePage(t *testing.T) {
	e := bkSetup(t)
	as := e.as("1")
	res := as.Get("/admin/bk-plain").AssertOK()
	res.AssertSee(`"name":"head"`).AssertDontSee(`"name":"head-denied"`)
}

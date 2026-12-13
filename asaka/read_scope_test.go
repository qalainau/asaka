package asaka_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	"go.laravel.com/webtest"
)

// v0.26: Abilities.Scope narrows every read and write of a Resource to the rows
// that the user may read. The rows of another owner are "not found" on every
// path, as the rows of another tenant are.

// RsUser is the user of the Scope tests.
type RsUser struct {
	ID     int64
	Banned bool
}

type RsDoc struct {
	ID        int64
	Title     string
	OwnerID   int64
	GroupID   *int64
	Amount    int64
	SortOrder int64
	TenantID  int64
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (RsDoc) TableName() string { return "rs_docs" }

type RsGroup struct {
	ID        int64
	Name      string
	OwnerID   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (RsGroup) TableName() string { return "rs_groups" }

type RsChild struct {
	ID        int64
	DocID     int64
	Name      string
	TenantID  int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (RsChild) TableName() string { return "rs_children" }

// rsSecret is the title of a row that user 1 may not read: it must not appear anywhere in what user 1 gets.
const rsSecret = "OTHERS-SECRET"

func rsOwned(_ context.Context, u *RsUser, q *model.Builder[RsDoc]) *model.Builder[RsDoc] {
	return q.Where("owner_id", "=", u.ID)
}

func rsOwnedGroups(_ context.Context, u *RsUser, q *model.Builder[RsGroup]) *model.Builder[RsGroup] {
	return q.Where("owner_id", "=", u.ID)
}

// rsRun records what the actions of the Resources ran for.
type rsRun struct {
	mu  sync.Mutex
	ran [][]int64
}

func (r *rsRun) take() [][]int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.ran
	r.ran = nil
	return out
}

// rsPDF records the rows that the PDF renderer was given.
type rsPDF struct {
	mu    sync.Mutex
	calls [][]map[string]any
}

func (p *rsPDF) take() [][]map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.calls
	p.calls = nil
	return out
}

func rsDocResource(slug string, abilities asaka.ModelAbilities, run *rsRun) *asaka.Resource {
	touch := asaka.Action{
		Name:  "touch",
		Label: "Touch",
		Run: func(_ context.Context, ids []int64) (string, error) {
			run.mu.Lock()
			defer run.mu.Unlock()
			run.ran = append(run.ran, ids)
			return "touched", nil
		},
	}
	return &asaka.Resource{
		Slug:          slug,
		Model:         asaka.Model[RsDoc](),
		Label:         "Docs",
		SingularLabel: "Doc",
		SoftDeletes:   true,
		ReorderColumn: "sort_order",
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title").MakeSearchable().MakeSortable(),
			asaka.MoneyColumn("amount", "Amount").SummarizeSum(),
			asaka.BelongsToColumn("group_id", "Group", "rs_groups", "name"),
		},
		Fields: []asaka.Field{
			asaka.TextInput("title", "Title").MakeRequired(),
			asaka.BelongsToSelect("group_id", "Group", "rs_groups", "name"),
		},
		Tabs: []asaka.TableTab{
			{Key: "all", Label: "All"},
			{Key: "big", Label: "Big", WhereSQL: `base."amount" > $1`, WhereArgs: []any{100}},
		},
		BulkActions: []asaka.Action{touch},
		Relations: []asaka.RelationTab{
			{Slug: "children", Label: "Children", Table: "rs_children", ForeignKey: "doc_id", CanCreate: true, CanUpdate: true, CanDelete: true,
				Columns: []asaka.Column{asaka.TextColumn("name", "Name")}, Fields: []asaka.Field{asaka.TextInput("name", "Name")}},
			{Slug: "groups", Label: "Groups", Type: "belongs_to_many", Table: "rs_groups", PivotTable: "rs_pivot", ParentPivotKey: "doc_id", RelatedPivotKey: "group_id", CanAttach: true, CanDetach: true,
				Columns: []asaka.Column{asaka.TextColumn("name", "Name")}},
		},
		Policy: asaka.ModelPolicy(abilities),
	}
}

type rsEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	panel  *asaka.Panel
	run    *rsRun
	pdf    *rsPDF
	driver string
	// scopeCalls counts the calls of the Scope of rs-docs.
	scopeCalls atomic.Int32
	// guestSaw is true when the Scope of rs-guests was called with a nil user.
	guestSaw atomic.Bool
}

func rsSetup(t *testing.T, mutate ...func(p *asaka.Panel)) *rsEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	rsSchema(t, driver, dsn)

	e := &rsEnv{run: &rsRun{}, pdf: &rsPDF{}, driver: driver}
	p := asaka.New("Scope Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(ctx context.Context) (any, bool) {
		if req, ok := ctx.(*web.Request); ok {
			if v := req.Header.Get("X-Tenant"); v != "" {
				n, _ := strconv.ParseInt(v, 10, 64)
				return n, true
			}
		}
		return asaka.AllTenants, true
	}
	p.WithBackupEnabled(true)
	p.WithPDFRenderer(func(_ *web.Request, _ *asaka.Resource, rows []map[string]any, _ bool) ([]byte, error) {
		e.pdf.mu.Lock()
		defer e.pdf.mu.Unlock()
		e.pdf.calls = append(e.pdf.calls, rows)
		return []byte("%PDF-1.4 test"), nil
	})

	counted := func(_ context.Context, u *RsUser, q *model.Builder[RsDoc]) *model.Builder[RsDoc] {
		e.scopeCalls.Add(1)
		return rsOwned(nil, u, q)
	}
	guestScope := func(_ context.Context, u *RsUser, q *model.Builder[RsDoc]) *model.Builder[RsDoc] {
		if u == nil {
			e.guestSaw.Store(true)
			return q.Where("owner_id", "=", 0)
		}
		return rsOwned(nil, u, q)
	}
	uniq := rsDocResource("rs-uniq", asaka.Abilities[RsDoc, RsUser]{Scope: rsOwned}, e.run)
	uniq.Fields = []asaka.Field{asaka.TextInput("title", "Title").MakeRequired().MakeUnique()}
	uniq.Columns = []asaka.Column{asaka.TextColumn("title", "Title")}
	gated := rsDocResource("rs-gated", asaka.Abilities[RsDoc, RsUser]{
		ViewAny: func() auth.Ability[RsUser] {
			return func(_ context.Context, u *RsUser) error { return auth.Allow(!u.Banned) }
		},
		Scope: rsOwned,
	}, e.run)

	p.Register(
		rsDocResource("rs-docs", asaka.Abilities[RsDoc, RsUser]{Scope: counted}, e.run),
		&asaka.Resource{
			Slug: "rs-groups", Model: asaka.Model[RsGroup](), Label: "Groups", SingularLabel: "Group", SkipTenant: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name")},
			Policy:  asaka.ModelPolicy(asaka.Abilities[RsGroup, RsUser]{Scope: rsOwnedGroups}),
		},
		rsDocResource("rs-guests", asaka.GuestAbilities[RsDoc, RsUser]{Scope: guestScope}, e.run),
		rsDocResource("rs-panic", asaka.Abilities[RsDoc, RsUser]{Scope: func(context.Context, *RsUser, *model.Builder[RsDoc]) *model.Builder[RsDoc] {
			panic("the scope is broken")
		}}, e.run),
		rsDocResource("rs-nil", asaka.Abilities[RsDoc, RsUser]{Scope: func(context.Context, *RsUser, *model.Builder[RsDoc]) *model.Builder[RsDoc] { return nil }}, e.run),
		rsDocResource("rs-open", asaka.Abilities[RsDoc, RsUser]{}, e.run),
		uniq,
		gated,
	)
	for _, m := range mutate {
		m(p)
	}
	e.panel = p

	e.client = laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Routes:  laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	e.ctx = e.client.Context()
	return e
}

func rsSchema(t *testing.T, driver, dsn string) {
	t.Helper()
	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatalf("open %s: %v", driver, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	idCol, ts := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	switch driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	tables := []string{"rs_docs", "rs_groups", "rs_children", "rs_pivot", "activity_logs"}
	var drop []string
	for _, tbl := range tables {
		drop = append(drop, `DROP TABLE IF EXISTS `+tbl)
	}
	create := []string{
		fmt.Sprintf(`CREATE TABLE rs_docs (id %s, title VARCHAR(190) NOT NULL, owner_id BIGINT NOT NULL DEFAULT 0, group_id BIGINT NULL, amount BIGINT NOT NULL DEFAULT 0, sort_order BIGINT NOT NULL DEFAULT 0, tenant_id BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts, ts),
		fmt.Sprintf(`CREATE TABLE rs_groups (id %s, name VARCHAR(190) NOT NULL, owner_id BIGINT NOT NULL DEFAULT 0, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts),
		// Equal names are read back by the index, with the newest id first: only an ORDER BY with the id after the name puts them in order.
		`CREATE INDEX rs_groups_by_name ON rs_groups (name, id DESC)`,
		fmt.Sprintf(`CREATE TABLE rs_children (id %s, doc_id BIGINT NOT NULL DEFAULT 0, name VARCHAR(190) NOT NULL DEFAULT '', tenant_id BIGINT NOT NULL DEFAULT 0, created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts),
		`CREATE TABLE rs_pivot (doc_id BIGINT NOT NULL, group_id BIGINT NOT NULL)`,
	}
	for _, s := range append(drop, create...) {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() {
		for _, s := range drop {
			_, _ = conn.ExecContext(ctx, s)
		}
	})
}

func (e *rsEnv) seed(t *testing.T, d RsDoc) RsDoc {
	t.Helper()
	if err := model.Create(event.Muted(e.ctx), &d); err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	return d
}

func (e *rsEnv) seedGroup(t *testing.T, g RsGroup) RsGroup {
	t.Helper()
	if err := model.Create(event.Muted(e.ctx), &g); err != nil {
		t.Fatalf("seed group: %v", err)
	}
	return g
}

func (e *rsEnv) seedChild(t *testing.T, c RsChild) RsChild {
	t.Helper()
	if err := model.Create(event.Muted(e.ctx), &c); err != nil {
		t.Fatalf("seed child: %v", err)
	}
	return c
}

func (e *rsEnv) doc(t *testing.T, id int64) RsDoc {
	t.Helper()
	d, err := model.Find[RsDoc](e.ctx, id)
	if err != nil {
		t.Fatalf("find doc %d: %v", id, err)
	}
	return d
}

func (e *rsEnv) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// as sends requests as user (nil is a guest). An Inertia client reads the props.
func (e *rsEnv) as(user *RsUser) *laraveltest.Client {
	c := e.client.ActingAs(user).WithoutRedirects()
	return c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

// rsSeeds is the data of most tests: user 1 owns mine1 and mine2, user 2 owns theirs.
type rsSeeds struct{ mine1, mine2, theirs RsDoc }

func rsSeed(t *testing.T, e *rsEnv) rsSeeds {
	t.Helper()
	return rsSeeds{
		mine1:  e.seed(t, RsDoc{Title: "mine one", OwnerID: 1, Amount: 10, TenantID: 1}),
		mine2:  e.seed(t, RsDoc{Title: "mine two", OwnerID: 1, Amount: 500, TenantID: 2}),
		theirs: e.seed(t, RsDoc{Title: rsSecret, OwnerID: 2, Amount: 1000, TenantID: 1}),
	}
}

type rsProps map[string]any

func rsPage(t *testing.T, res *webtest.Response) rsProps {
	t.Helper()
	var page struct {
		Props rsProps `json:"props"`
	}
	if err := json.Unmarshal([]byte(res.Body), &page); err != nil {
		t.Fatalf("decode page: %v\n%s", err, res.Body)
	}
	return page.Props
}

func rsIDs(t *testing.T, v any) []int64 {
	t.Helper()
	list, _ := v.([]any)
	out := make([]int64, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		n, _ := m["id"].(float64)
		out = append(out, int64(n))
	}
	return out
}

func rsEqualIDs(t *testing.T, what string, got []int64, want ...int64) {
	t.Helper()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: ids %v, want %v", what, got, want)
	}
}

func rsNoSecret(t *testing.T, what, body string) {
	t.Helper()
	if strings.Contains(body, rsSecret) {
		t.Errorf("%s shows a row outside the scope: %s", what, body)
	}
}

func rsStatus(t *testing.T, what string, res *webtest.Response, want int) {
	t.Helper()
	if res.Status != want {
		t.Errorf("%s: status %d, want %d (%.200s)", what, res.Status, want, res.Body)
	}
}

// 1: the list, its count, its summary, its tabs and the navigation count read only the rows in scope.
func TestReadScopeNarrowsTheListAndEveryCountOfIt(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	me := &RsUser{ID: 1}

	res := e.as(me).Get("/admin/rs-docs").AssertOK()
	rsNoSecret(t, "the list", res.Body)
	props := rsPage(t, res)
	rsEqualIDs(t, "records", rsIDs(t, props["records"]), s.mine1.ID, s.mine2.ID)

	meta, _ := props["meta"].(map[string]any)
	if meta["total"] != float64(2) {
		t.Errorf("meta.total = %v, want 2", meta["total"])
	}
	if sum, _ := props["summaries"].(map[string]any); sum["amount"] != float64(510) {
		t.Errorf("summaries.amount = %v, want 510 (the sum of my rows)", sum["amount"])
	}
	schema, _ := props["schema"].(map[string]any)
	tabs, _ := schema["tabs"].([]any)
	counts := map[string]float64{}
	for _, tab := range tabs {
		m := tab.(map[string]any)
		counts[m["key"].(string)], _ = m["count"].(float64)
	}
	if counts["all"] != 2 || counts["big"] != 1 {
		t.Errorf("tab counts = %v, want all 2 and big 1", counts)
	}
	nav, _ := props["navigation"].([]any)
	var navCount float64 = -1
	for _, item := range nav {
		m := item.(map[string]any)
		if m["slug"] == "rs-docs" {
			navCount, _ = m["count"].(float64)
		}
	}
	if navCount != 2 {
		t.Errorf("navigation count of rs-docs = %v, want 2", navCount)
	}

	// The search, a filter and the trash cannot reach the row either.
	for _, q := range []string{"?search=OTHERS", "?search=SECRET&filter_trashed=with", "?tab=big", "?filter_trashed=only"} {
		got := e.as(me).Get("/admin/rs-docs" + q).AssertOK()
		rsNoSecret(t, "the list"+q, got.Body)
	}
	if ids := rsIDs(t, rsPage(t, e.as(me).Get("/admin/rs-docs?tab=big").AssertOK())["records"]); !slices.Equal(ids, []int64{s.mine2.ID}) {
		t.Errorf("the big tab lists %v, want only my row %d", ids, s.mine2.ID)
	}
}

// 2: the same Scope on the other pagination modes.
func TestReadScopeNarrowsCursorAndSimplePagination(t *testing.T) {
	for _, mode := range []asaka.PaginationMode{asaka.PaginationCursor, asaka.PaginationSimple} {
		e := rsSetup(t, func(p *asaka.Panel) {
			for _, res := range p.Resources {
				res.PaginationMode = mode
			}
		})
		rsSeed(t, e)
		res := e.as(&RsUser{ID: 1}).Get("/admin/rs-docs").AssertOK()
		rsNoSecret(t, "the list in mode "+string(mode), res.Body)
		if n := len(rsIDs(t, rsPage(t, res)["records"])); n != 2 {
			t.Errorf("mode %s: %d records, want 2", mode, n)
		}
	}
}

// 3: a bulk action reaches the picked ids and "select all matching" only inside the scope.
func TestReadScopeNarrowsBulkIDsAndSelectAll(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})
	path := "/admin/rs-docs/actions/touch"

	as.PostJSON(path, map[string]any{"ids": []int64{s.theirs.ID}}).AssertStatus(http.StatusFound)
	if ran := e.run.take(); len(ran) != 0 {
		t.Fatalf("an action ran for a row outside the scope: %v", ran)
	}
	as.PostJSON(path, map[string]any{"ids": []int64{s.mine1.ID, s.theirs.ID}}).AssertStatus(http.StatusFound)
	if ran := e.run.take(); len(ran) != 1 || !slices.Equal(ran[0], []int64{s.mine1.ID}) {
		t.Fatalf("the action ran for %v, want only my row", ran)
	}
	as.PostJSON(path, map[string]any{"selection": map[string]any{"mode": "all", "query": map[string]any{}}}).AssertStatus(http.StatusFound)
	ran := e.run.take()
	if len(ran) != 1 {
		t.Fatalf("select all ran %v", ran)
	}
	rsEqualIDs(t, "select all", ran[0], s.mine1.ID, s.mine2.ID)

	// A bulk delete leaves the row outside the scope alone, and a "select all" delete too.
	as.PostJSON("/admin/rs-docs/bulk-delete", map[string]any{"ids": []int64{s.theirs.ID}}).AssertStatus(http.StatusFound)
	as.PostJSON("/admin/rs-docs/bulk-delete", map[string]any{"selection": map[string]any{"mode": "all", "query": map[string]any{}}}).AssertStatus(http.StatusFound)
	if e.doc(t, s.theirs.ID).DeletedAt != nil {
		t.Fatal("a bulk delete deleted a row outside the scope")
	}
	if e.doc(t, s.mine1.ID).DeletedAt == nil || e.doc(t, s.mine2.ID).DeletedAt == nil {
		t.Fatal("select all did not delete my rows")
	}
}

// 4: Cmd+K finds only rows in scope, by columns; and by the search engine.
func TestReadScopeNarrowsCmdKByColumns(t *testing.T) {
	e := rsSetup(t)
	rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})
	for _, q := range []string{"OTHERS", "SECRET", "mine"} {
		var page struct {
			Groups []struct {
				Slug  string `json:"slug"`
				Items []struct {
					Title string `json:"title"`
				} `json:"items"`
			} `json:"groups"`
		}
		body := as.Get("/admin/search?q=" + q).AssertOK().Body
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		for _, g := range page.Groups {
			for _, it := range g.Items {
				// rs-open has no Scope: it shows every row, as it did before.
				if it.Title == rsSecret && g.Slug != "rs-open" {
					t.Errorf("Cmd+K for %q shows a row outside the scope in %s", q, g.Slug)
				}
			}
		}
		if q == "mine" && !strings.Contains(body, "mine one") {
			t.Errorf("Cmd+K lost my own rows: %s", body)
		}
	}
}

func TestReadScopeNarrowsCmdKByTheSearchEngine(t *testing.T) {
	eng := &gsEngine{}
	scope := func(_ context.Context, u *RsUser, q *model.Builder[GsDoc]) *model.Builder[GsDoc] {
		return q.Where("body", "=", "open")
	}
	scoped := &asaka.Resource{
		Slug: "gs-scoped", Label: "Scoped", Model: asaka.Model[GsDoc](), SoftDeletes: true, GlobalSearch: asaka.SearchEngine,
		Columns: []asaka.Column{asaka.TextColumn("title", "Title").MakeSearchable()},
		Policy:  asaka.ModelPolicy(asaka.Abilities[GsDoc, RsUser]{Scope: scope}),
	}
	e := gsSetup(t, eng, scoped)
	e.seed(t, GsDoc{TenantID: 1, Title: "match open", Body: "open"}, GsDoc{TenantID: 1, Title: "match closed", Body: "closed"})
	as := e.client.ActingAs(&RsUser{ID: 1}).WithHeader("X-Tenant", "1")

	res := as.Get("/admin/search?q=match").AssertOK()
	var page struct {
		Groups []struct {
			Slug  string `json:"slug"`
			Items []struct {
				Title string `json:"title"`
			} `json:"items"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(res.Body), &page); err != nil {
		t.Fatalf("decode %s: %v", res.Body, err)
	}
	var titles []string
	for _, g := range page.Groups {
		if g.Slug == "gs-scoped" {
			for _, it := range g.Items {
				titles = append(titles, it.Title)
			}
		}
	}
	if !slices.Equal(titles, []string{"match open"}) {
		t.Errorf("Cmd+K by the engine shows %q, want only the row in scope", titles)
	}
}

// 5: the CSV and PDF exports.
func TestReadScopeNarrowsCSVAndPDF(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})

	csv := as.Get("/admin/rs-docs/export.csv").AssertOK()
	rsNoSecret(t, "the CSV", csv.Body)
	if !strings.Contains(csv.Body, "mine one") || !strings.Contains(csv.Body, "mine two") {
		t.Errorf("the CSV lost my rows: %s", csv.Body)
	}

	{
		as.Get("/admin/rs-docs/export.pdf").AssertOK()
		calls := e.pdf.take()
		if len(calls) != 1 {
			t.Fatalf("PDF list rendered %d times", len(calls))
		}
		var ids []int64
		for _, row := range calls[0] {
			n, _ := row["id"].(int64)
			ids = append(ids, n)
		}
		rsEqualIDs(t, "the PDF list", ids, s.mine1.ID, s.mine2.ID)
	}

	rsStatus(t, "the PDF of a row outside the scope", as.Get("/admin/rs-docs/"+fmt.Sprint(s.theirs.ID)+"/pdf"), http.StatusNotFound)
	if calls := e.pdf.take(); len(calls) != 0 {
		t.Fatalf("a PDF was rendered for a row outside the scope: %v", calls)
	}
	as.Get("/admin/rs-docs/" + fmt.Sprint(s.mine1.ID) + "/pdf").AssertOK()
	if calls := e.pdf.take(); len(calls) != 1 {
		t.Fatalf("the PDF of my row was not rendered")
	}
}

// 6: show and edit answer 404 for a row outside the scope, and a write does not reach it.
func TestReadScopeRefusesTheRowsOutsideItOnEveryRecordPath(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})
	other := "/admin/rs-docs/" + fmt.Sprint(s.theirs.ID)
	mine := "/admin/rs-docs/" + fmt.Sprint(s.mine1.ID)

	rsStatus(t, "show", as.Get(other), http.StatusNotFound)
	rsStatus(t, "edit", as.Get(other+"/edit"), http.StatusNotFound)
	rsStatus(t, "update", as.PutJSON(other, map[string]any{"title": "hacked"}), http.StatusNotFound)
	rsStatus(t, "inline", as.PatchJSON(other+"/inline", map[string]any{"field": "title", "value": "hacked"}), http.StatusNotFound)
	rsStatus(t, "delete", as.DeleteJSON(other), http.StatusNotFound)
	if got := e.doc(t, s.theirs.ID); got.Title != rsSecret || got.DeletedAt != nil {
		t.Fatalf("a request changed a row outside the scope: %+v", got)
	}

	rsStatus(t, "my show", as.Get(mine), http.StatusOK)
	rsStatus(t, "my edit", as.Get(mine+"/edit"), http.StatusOK)
	rsStatus(t, "my update", as.PutJSON(mine, map[string]any{"title": "renamed"}), http.StatusSeeOther)
	rsStatus(t, "my inline", as.PatchJSON(mine+"/inline", map[string]any{"field": "title", "value": "inline"}), http.StatusOK)
	if got := e.doc(t, s.mine1.ID).Title; got != "inline" {
		t.Fatalf("my own updates were not saved: %q", got)
	}
}

// 7: restore and force delete.
func TestReadScopeRefusesRestoreAndForceDeleteOutsideIt(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})
	if err := model.Update(event.Muted(e.ctx), &s.theirs, db.Values{"deleted_at": time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := model.Update(event.Muted(e.ctx), &s.mine1, db.Values{"deleted_at": time.Now()}); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprint(s.theirs.ID)

	rsStatus(t, "restore", as.PostJSON("/admin/rs-docs/_api/restore/"+id, nil), http.StatusNotFound)
	rsStatus(t, "force delete", as.DeleteJSON("/admin/rs-docs/_api/force-delete/"+id), http.StatusNotFound)
	if e.doc(t, s.theirs.ID).DeletedAt == nil {
		t.Fatal("a restore reached a row outside the scope")
	}

	as.PostJSON("/admin/rs-docs/_api/restore/"+fmt.Sprint(s.mine1.ID), nil).AssertStatus(http.StatusFound)
	if e.doc(t, s.mine1.ID).DeletedAt != nil {
		t.Fatal("my own restore did not work")
	}
}

// 8: reordering touches only the rows in scope (the SQL of a reorder is PostgreSQL's: the others refuse it).
func TestReadScopeReorderLeavesTheRowsOutsideItAlone(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})

	as.PostJSON("/admin/rs-docs/reorder", map[string]any{"ids": []int64{s.theirs.ID, s.mine1.ID}})
	if got := e.doc(t, s.theirs.ID).SortOrder; got != 0 {
		t.Fatalf("a reorder moved a row outside the scope to %d", got)
	}
	if e.driver == "postgres" {
		if got := e.doc(t, s.mine1.ID).SortOrder; got != 2 {
			t.Fatalf("a reorder did not move my row: %d", got)
		}
	}
}

// 9: the stale-data path reads the row through the scope too: a version check of a row outside it is a 404, not a 409 that says what changed.
func TestReadScopeStaleSavesOfRowsOutsideItAreNotFound(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})
	other := "/admin/rs-docs/" + fmt.Sprint(s.theirs.ID)

	res := as.PutJSON(other, map[string]any{"title": "x", "_version": "old", "_original": map[string]any{"title": "was"}})
	rsStatus(t, "a stale save", res, http.StatusNotFound)
	rsNoSecret(t, "a stale save", res.Body)
	res = as.PatchJSON(other+"/inline", map[string]any{"field": "title", "value": "x", "expected": "was"})
	rsStatus(t, "a stale inline edit", res, http.StatusNotFound)
	rsNoSecret(t, "a stale inline edit", res.Body)
}

// 10: the pages of the related records of a row outside the scope are not found, and nothing is written there.
func TestReadScopeRelationsOfARowOutsideItAreNotFound(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})
	child := e.seedChild(t, RsChild{DocID: s.theirs.ID, Name: "their child"})
	group := e.seedGroup(t, RsGroup{Name: "g", OwnerID: 1})
	if _, err := db.From(e.ctx).ExecContext(e.ctx, fmt.Sprintf(`INSERT INTO rs_pivot (doc_id, group_id) VALUES (%d, %d)`, s.theirs.ID, group.ID)); err != nil {
		t.Fatal(err)
	}
	base := "/admin/rs-docs/" + fmt.Sprint(s.theirs.ID) + "/related/"

	rsStatus(t, "list", as.Get(base+"children"), http.StatusNotFound)
	rsStatus(t, "list of the pivot", as.Get(base+"groups"), http.StatusNotFound)
	rsStatus(t, "create", as.PostJSON(base+"children", map[string]any{"name": "new"}), http.StatusNotFound)
	rsStatus(t, "update", as.PutJSON(base+"children/"+fmt.Sprint(child.ID), map[string]any{"name": "hacked"}), http.StatusNotFound)
	rsStatus(t, "destroy", as.DeleteJSON(base+"children/"+fmt.Sprint(child.ID)), http.StatusNotFound)
	rsStatus(t, "attach", as.PostJSON(base+"groups/attach", map[string]any{"related_id": group.ID}), http.StatusNotFound)
	rsStatus(t, "detach", as.DeleteJSON(base+"groups/detach/"+fmt.Sprint(group.ID)), http.StatusNotFound)
	if n := e.count(t, "rs_children"); n != 1 {
		t.Fatalf("%d children, want the one that was there", n)
	}
	var name string
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT name FROM rs_children`).Scan(&name); err != nil || name != "their child" {
		t.Fatalf("the child is %q (%v)", name, err)
	}
	if n := e.count(t, "rs_pivot"); n != 1 {
		t.Fatalf("%d pivot rows, want 1", n)
	}

	// My own row's relations are served.
	mineBase := "/admin/rs-docs/" + fmt.Sprint(s.mine1.ID) + "/related/"
	if res := as.Get(mineBase + "children"); res.Status == http.StatusNotFound || res.Status == http.StatusForbidden {
		t.Errorf("my own related list: %d", res.Status)
	}
}

// 11: the options of a select, a belongs_to and an attach list come from the rows that the Resource of the table lets the user read.
func TestReadScopeNarrowsOptionsByTheScopeOfTheTablesResource(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	mine := e.seedGroup(t, RsGroup{Name: "G-mine", OwnerID: 1})
	e.seedGroup(t, RsGroup{Name: "G-LEAK", OwnerID: 2})
	as := e.as(&RsUser{ID: 1})
	labels := func(v any) []string {
		var out []string
		list, _ := v.([]any)
		for _, o := range list {
			out = append(out, o.(map[string]any)["label"].(string))
		}
		return out
	}

	res := as.Get("/admin/rs-docs/_api/options/group_id").AssertOK()
	var async struct {
		Options []map[string]any `json:"options"`
	}
	if err := json.Unmarshal([]byte(res.Body), &async); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Body, "G-LEAK") || !strings.Contains(res.Body, "G-mine") {
		t.Errorf("the async options = %s, want only G-mine", res.Body)
	}

	for what, page := range map[string]rsProps{
		"the list":        rsPage(t, as.Get("/admin/rs-docs").AssertOK()),
		"the create page": rsPage(t, as.Get("/admin/rs-docs/create").AssertOK()),
		"the edit page":   rsPage(t, as.Get("/admin/rs-docs/"+fmt.Sprint(s.mine1.ID)+"/edit").AssertOK()),
	} {
		opts, _ := page["relation_options"].(map[string]any)
		if opts == nil {
			opts, _ = page["relation_options"].(map[string]any)
		}
		if got := labels(opts["group_id"]); !slices.Equal(got, []string{"G-mine"}) {
			t.Errorf("%s: the options of group_id are %v, want [G-mine]", what, got)
		}
	}

	attach := as.Get("/admin/rs-docs/" + fmt.Sprint(s.mine1.ID) + "/related/groups/attachable").AssertOK()
	// MySQL gives the label as bytes, so the options are told apart by their values.
	var attachable struct {
		Options []struct {
			Value string `json:"value"`
		} `json:"options"`
	}
	if err := json.Unmarshal([]byte(attach.Body), &attachable); err != nil || len(attachable.Options) != 1 || attachable.Options[0].Value != fmt.Sprint(mine.ID) {
		t.Errorf("the attachable options = %s, want only G-mine (%d)", attach.Body, mine.ID)
	}
}

// 12: a visitor who is not logged in gets no rows from Abilities, and its Scope is not called; GuestAbilities.Scope is called with a nil user.
func TestReadScopeGivesAGuestNoRowsAndCallsGuestScopeWithNil(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	public := e.seed(t, RsDoc{Title: "public", OwnerID: 0})
	guest := e.as(nil)

	before := e.scopeCalls.Load()
	res := guest.Get("/admin/rs-docs").AssertOK()
	if ids := rsIDs(t, rsPage(t, res)["records"]); len(ids) != 0 {
		t.Errorf("a guest reads %v from an Abilities Scope", ids)
	}
	rsStatus(t, "a guest's show", guest.Get("/admin/rs-docs/"+fmt.Sprint(public.ID)), http.StatusNotFound)
	rsStatus(t, "a guest's CSV rows", guest.Get("/admin/rs-docs/export.csv"), http.StatusOK)
	if e.scopeCalls.Load() != before {
		t.Errorf("the Scope of Abilities ran %d times for a guest", e.scopeCalls.Load()-before)
	}

	res = guest.Get("/admin/rs-guests").AssertOK()
	if !e.guestSaw.Load() {
		t.Error("the Scope of GuestAbilities was not called with a nil user")
	}
	rsEqualIDs(t, "a guest of GuestAbilities", rsIDs(t, rsPage(t, res)["records"]), public.ID)
	rsStatus(t, "a guest of GuestAbilities, a row of another owner", guest.Get("/admin/rs-guests/"+fmt.Sprint(s.theirs.ID)), http.StatusNotFound)
	rsEqualIDs(t, "a user of GuestAbilities", rsIDs(t, rsPage(t, e.as(&RsUser{ID: 1}).Get("/admin/rs-guests").AssertOK())["records"]), s.mine1.ID, s.mine2.ID)
}

// 13: a Scope that panics or returns nil reads no rows, and says so in the log.
func TestReadScopeThatPanicsOrReturnsNilReadsNothing(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	buf := capturedLog(t)
	as := e.as(&RsUser{ID: 1})

	for _, slug := range []string{"rs-panic", "rs-nil"} {
		res := as.Get("/admin/" + slug).AssertOK()
		if ids := rsIDs(t, rsPage(t, res)["records"]); len(ids) != 0 {
			t.Errorf("%s: a broken Scope reads %v", slug, ids)
		}
		rsStatus(t, slug+" show", as.Get("/admin/"+slug+"/"+fmt.Sprint(s.mine1.ID)), http.StatusNotFound)
		rsStatus(t, slug+" update", as.PutJSON("/admin/"+slug+"/"+fmt.Sprint(s.mine1.ID), map[string]any{"title": "x"}), http.StatusNotFound)
		rsStatus(t, slug+" CSV", as.Get("/admin/"+slug+"/export.csv"), http.StatusOK)
	}
	if got := e.doc(t, s.mine1.ID).Title; got != "mine one" {
		t.Fatalf("a broken Scope let a write through: %q", got)
	}
	logged := buf.String()
	for _, want := range []string{"Scope", "panicked", "returned nil"} {
		if !strings.Contains(logged, want) {
			t.Errorf("the log lacks %q: %s", want, logged)
		}
	}
	if csv := as.Get("/admin/rs-panic/export.csv").AssertOK().Body; strings.Contains(csv, "mine") {
		t.Errorf("the CSV of a broken Scope has rows: %s", csv)
	}
}

// 14: the check that a unique value is free sees every row, so that a row outside the scope is a 422, not a database error.
func TestReadScopeDoesNotScopeTheUniqueCheck(t *testing.T) {
	e := rsSetup(t)
	rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})

	res := as.PostJSON("/admin/rs-uniq", map[string]any{"title": rsSecret})
	rsStatus(t, "a create of a taken title", res, http.StatusUnprocessableEntity)
	if !strings.Contains(res.Body, "title") {
		t.Errorf("the 422 does not name the field: %s", res.Body)
	}
	if n := e.count(t, "rs_docs"); n != 3 {
		t.Fatalf("%d docs, want 3", n)
	}
	// Taken by my own row, the same.
	rsStatus(t, "a create of my own title", as.PostJSON("/admin/rs-uniq", map[string]any{"title": "mine one"}), http.StatusUnprocessableEntity)
	rsStatus(t, "a create of a free title", as.PostJSON("/admin/rs-uniq", map[string]any{"title": "free"}), http.StatusFound)
}

// 15: the tenant and the Scope both apply.
func TestReadScopeAndTheTenantApplyTogether(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	as := e.as(&RsUser{ID: 1})

	res := as.WithHeader("X-Tenant", "1").Get("/admin/rs-docs").AssertOK()
	rsEqualIDs(t, "tenant 1, user 1", rsIDs(t, rsPage(t, res)["records"]), s.mine1.ID)
	res = as.WithHeader("X-Tenant", "2").Get("/admin/rs-docs").AssertOK()
	rsEqualIDs(t, "tenant 2, user 1", rsIDs(t, rsPage(t, res)["records"]), s.mine2.ID)
	rsStatus(t, "my row of another tenant", as.WithHeader("X-Tenant", "1").Get("/admin/rs-docs/"+fmt.Sprint(s.mine2.ID)), http.StatusNotFound)
	rsStatus(t, "their row of my tenant", as.WithHeader("X-Tenant", "1").Get("/admin/rs-docs/"+fmt.Sprint(s.theirs.ID)), http.StatusNotFound)
	rsStatus(t, "update of the row of my tenant and scope", as.WithHeader("X-Tenant", "1").PutJSON("/admin/rs-docs/"+fmt.Sprint(s.mine1.ID), map[string]any{"title": "ok"}), http.StatusSeeOther)
	rsStatus(t, "update of their row in my tenant", as.WithHeader("X-Tenant", "1").PutJSON("/admin/rs-docs/"+fmt.Sprint(s.theirs.ID), map[string]any{"title": "x"}), http.StatusNotFound)
}

// 16: a user whom ViewAny refuses gets a 403 whatever the Scope says, and a user with no rows in scope sees an empty list.
func TestReadScopeForAUserWithNoPermissionAndAUserWithNoRows(t *testing.T) {
	e := rsSetup(t)
	rsSeed(t, e)

	e.as(&RsUser{ID: 1, Banned: true}).Get("/admin/rs-gated").AssertForbidden()
	e.as(&RsUser{ID: 1, Banned: true}).Get("/admin/rs-gated/export.csv").AssertForbidden()

	res := e.as(&RsUser{ID: 99}).Get("/admin/rs-gated").AssertOK()
	if ids := rsIDs(t, rsPage(t, res)["records"]); len(ids) != 0 {
		t.Errorf("a user who owns nothing reads %v", ids)
	}
	if got := rsIDs(t, rsPage(t, e.as(&RsUser{ID: 1}).Get("/admin/rs-gated").AssertOK())["records"]); len(got) != 2 {
		t.Errorf("a user with permission reads %v, want 2 rows", got)
	}
}

// 17: a Resource with no Scope behaves as before.
func TestReadScopeIsOptional(t *testing.T) {
	e := rsSetup(t)
	s := rsSeed(t, e)
	res := e.as(&RsUser{ID: 1}).Get("/admin/rs-open").AssertOK()
	rsEqualIDs(t, "a Resource with no Scope", rsIDs(t, rsPage(t, res)["records"]), s.mine1.ID, s.mine2.ID, s.theirs.ID)
	e.as(&RsUser{ID: 1}).PutJSON("/admin/rs-open/"+fmt.Sprint(s.theirs.ID), map[string]any{"title": "free"}).AssertStatus(http.StatusSeeOther)
}

// 18: the backup dumps only the rows in scope.
func TestReadScopeNarrowsTheBackup(t *testing.T) {
	// The other Resources on the table have Scopes of their own, which a dump
	// would AND: this test is about the Scope of this one.
	e := rsSetup(t, func(p *asaka.Panel) {
		keep := p.Resources[:0]
		for _, res := range p.Resources {
			if res.Slug == "rs-docs" || res.Slug == "rs-groups" {
				keep = append(keep, res)
			}
		}
		p.Resources = keep
	})
	rsSeed(t, e)
	res := e.as(&RsUser{ID: 1}).WithHeader("X-Tenant", "1").Get("/admin/backup.sql.gz").AssertOK()
	zr, err := gzip.NewReader(bytes.NewReader([]byte(res.Body)))
	if err != nil {
		t.Fatalf("the backup is not gzip: %v", err)
	}
	dump, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dump), "mine one") {
		t.Errorf("the backup lost my row: %s", dump)
	}
	if strings.Contains(string(dump), rsSecret) {
		t.Errorf("the backup holds a row outside the scope: %s", dump)
	}
	// The guest gets no row.
	guest := e.as(nil).WithHeader("X-Tenant", "1").Get("/admin/backup.sql.gz").AssertOK()
	zr, err = gzip.NewReader(bytes.NewReader([]byte(guest.Body)))
	if err != nil {
		t.Fatal(err)
	}
	dump, _ = io.ReadAll(zr)
	if strings.Contains(string(dump), "mine one") || strings.Contains(string(dump), rsSecret) {
		t.Errorf("the backup of a guest holds rows: %s", dump)
	}
}

// 19: A-3. Options with the same label come back in the order of their ids, whatever the database reads first.
func TestOptionsWithTheSameLabelAreOrderedByID(t *testing.T) {
	e := rsSetup(t)
	doc := e.seed(t, RsDoc{Title: "d", OwnerID: 1})
	var want []int64
	for i := 0; i < 60; i++ {
		g := e.seedGroup(t, RsGroup{Name: "same", OwnerID: 1})
		want = append(want, g.ID)
	}
	as := e.as(&RsUser{ID: 1})
	values := func(body string) []int64 {
		var page struct {
			Options []struct {
				Value string `json:"value"`
			} `json:"options"`
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		var out []int64
		for _, o := range page.Options {
			n, _ := strconv.ParseInt(o.Value, 10, 64)
			out = append(out, n)
		}
		return out
	}

	for what, path := range map[string]string{
		"the async options":      "/admin/rs-docs/_api/options/group_id",
		"the attachable options": "/admin/rs-docs/" + fmt.Sprint(doc.ID) + "/related/groups/attachable",
	} {
		first := values(as.Get(path).AssertOK().Body)
		second := values(as.Get(path).AssertOK().Body)
		if !slices.Equal(first, second) {
			t.Errorf("%s: two calls differ: %v and %v", what, first, second)
		}
		if len(first) != 50 || !slices.Equal(first, want[:50]) {
			t.Errorf("%s = %v, want the first 50 ids in order %v", what, first, want[:50])
		}
	}

	// The options that the pages load (500 at most) come in the same order.
	page := rsPage(t, as.Get("/admin/rs-docs/create").AssertOK())
	opts, _ := page["relation_options"].(map[string]any)
	var got []int64
	for _, o := range opts["group_id"].([]any) {
		n, _ := strconv.ParseInt(o.(map[string]any)["value"].(string), 10, 64)
		got = append(got, n)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the options of the create page = %v, want %v", got, want)
	}
}

// The navigation leaves out a Resource that ViewAny refuses, with its count, so the menu does not tell how many rows it holds.
func TestNavigationLeavesOutAResourceTheUserMayNotView(t *testing.T) {
	e := rsSetup(t)
	rsSeed(t, e)

	slugs := func(u *RsUser) map[string]bool {
		props := rsPage(t, e.as(u).Get("/admin/rs-docs").AssertOK())
		nav, _ := props["navigation"].([]any)
		out := map[string]bool{}
		for _, item := range nav {
			if s, ok := item.(map[string]any)["slug"].(string); ok {
				out[s] = true
			}
		}
		return out
	}
	if got := slugs(&RsUser{ID: 1, Banned: true}); got["rs-gated"] || !got["rs-docs"] {
		t.Errorf("navigation of a refused user = %v, want rs-docs and no rs-gated", got)
	}
	if got := slugs(&RsUser{ID: 1}); !got["rs-gated"] {
		t.Errorf("navigation of an allowed user = %v, want rs-gated", got)
	}
}

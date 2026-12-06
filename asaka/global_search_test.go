package asaka_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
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
	"go.laravel.com/search"
	"go.laravel.com/web"
)

// GsDoc is a searchable model with a tenant column that a search may filter by.
type GsDoc struct {
	ID        int64
	TenantID  int64  `search:"filterable"`
	Title     string `search:"text,weight=3"`
	Body      string `search:"text"`
	DeletedAt *time.Time
}

func (GsDoc) TableName() string { return "gs_docs" }

// GsUID has a uuid key.
type GsUID struct {
	ID        uuid.UUID
	TenantID  int64  `search:"filterable"`
	Title     string `search:"text"`
	Body      string `search:"text"`
	DeletedAt *time.Time
}

func (GsUID) TableName() string { return "gs_uids" }

// GsShadow takes its search tags from its SearchDocument, as the framework
// asks: the tags are on GsShadowDocument, not on the model.
type GsShadow struct {
	ID        int64
	TenantID  int64
	Title     string
	Body      string
	DeletedAt *time.Time
}

func (GsShadow) TableName() string { return "gs_docs" }

// SearchIndex keeps the name apart from GsDoc, which has the same table.
func (GsShadow) SearchIndex() string { return "gs_shadow" }

type GsShadowDocument struct {
	ID       int64
	TenantID int64  `search:"filterable"`
	Title    string `search:"text"`
}

func (s GsShadow) SearchDocument(context.Context) (GsShadowDocument, error) {
	return GsShadowDocument{ID: s.ID, TenantID: s.TenantID, Title: s.Title}, nil
}

// GsShadowLoose is GsShadow whose document cannot filter by the tenant.
type GsShadowLoose struct {
	ID       int64
	TenantID int64
	Title    string
}

func (GsShadowLoose) TableName() string { return "gs_docs" }

type GsShadowLooseDocument struct {
	ID       int64
	TenantID int64
	Title    string `search:"text"`
}

func (s GsShadowLoose) SearchDocument(context.Context) (GsShadowLooseDocument, error) {
	return GsShadowLooseDocument{ID: s.ID, TenantID: s.TenantID, Title: s.Title}, nil
}

// GsNoted is a searchable model whose notes the engine indexes as text.
type GsNoted struct {
	ID        int64
	TenantID  int64  `search:"filterable"`
	Title     string `search:"text"`
	Body      string
	Notes     string `search:"text"`
	DeletedAt *time.Time
}

func (GsNoted) TableName() string { return "gs_docs" }

// SearchIndex keeps the name apart from GsDoc, which has the same table.
func (GsNoted) SearchIndex() string { return "gs_noted" }

// GsUnlisted is a model that the application did not list in Searchable.
type GsUnlisted struct {
	ID        int64
	TenantID  int64  `search:"filterable"`
	Title     string `search:"text"`
	Body      string
	DeletedAt *time.Time
}

func (GsUnlisted) TableName() string { return "gs_docs" }

// GsLoose has a tenant column that a search cannot filter by.
type GsLoose struct {
	ID       int64
	TenantID int64
	Title    string `search:"text"`
}

func (GsLoose) TableName() string { return "gs_docs" }

// gsEntry is what the engine holds of one row.
type gsEntry struct {
	key         string
	tenant      int64
	title, body string
}

// gsEngine is a search engine that ranks the documents it holds: a match in
// the title counts 3 and a match in the body 1, as weight=3 asks. It compares
// a filter's value with its type, as Turbopuffer does: a string "1" never
// equals the integer 1.
type gsEngine struct {
	mu      sync.Mutex
	entries map[string][]gsEntry // by index name
	leaky   bool                 // ignores the filters of the request, as an engine that is wrong or stale might
	hang    bool                 // blocks until the context is done
	fail    error                // is returned by every search
	calls   []search.Request
	indexes []string // the index of every search
}

func (e *gsEngine) Search(ctx context.Context, index *search.Index, req search.Request) (search.Hits, error) {
	e.mu.Lock()
	e.calls = append(e.calls, req)
	e.indexes = append(e.indexes, index.Name)
	hang, fail := e.hang, e.fail
	entries := slices.Clone(e.entries[index.Name])
	e.mu.Unlock()
	if hang {
		<-ctx.Done()
		return search.Hits{}, ctx.Err()
	}
	if fail != nil {
		return search.Hits{}, fail
	}
	type scored struct {
		key   string
		score int
	}
	var hits []scored
	for _, d := range entries {
		keep := true
		for _, f := range req.Filters {
			if !e.leaky && f.Column == "tenant_id" && f.Op == search.Equal {
				if v, ok := f.Value.(int64); !ok || v != d.tenant {
					keep = false
				}
			}
		}
		score := 0
		if strings.Contains(strings.ToLower(d.title), strings.ToLower(req.Terms)) {
			score += 3
		}
		if strings.Contains(strings.ToLower(d.body), strings.ToLower(req.Terms)) {
			score++
		}
		if keep && score > 0 {
			hits = append(hits, scored{d.key, score})
		}
	}
	// The newest key first among equal scores: the order of seeding, reversed.
	slices.Reverse(hits)
	slices.SortStableFunc(hits, func(a, b scored) int { return b.score - a.score })
	keys := []string{}
	for _, h := range hits {
		keys = append(keys, h.key)
	}
	if req.Limit > 0 && len(keys) > req.Limit {
		keys = keys[:req.Limit]
	}
	return search.Hits{Keys: keys}, nil
}

func (e *gsEngine) Upsert(context.Context, *search.Index, []search.Document) error { return nil }
func (e *gsEngine) Delete(context.Context, *search.Index, []any) error             { return nil }
func (e *gsEngine) Flush(context.Context, *search.Index) error                     { return nil }
func (e *gsEngine) SyncIndex(context.Context, *search.Index) error                 { return nil }
func (e *gsEngine) DeleteIndex(context.Context, string) (bool, error)              { return false, nil }

func (e *gsEngine) requests() []search.Request {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.calls)
}

func (e *gsEngine) searchedIndexes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.indexes)
}

func (e *gsEngine) hold(index string, entries ...gsEntry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.entries == nil {
		e.entries = map[string][]gsEntry{}
	}
	e.entries[index] = append(e.entries[index], entries...)
}

type gsEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	eng    *gsEngine
}

func gsResources() []*asaka.Resource {
	cols := []asaka.Column{asaka.TextColumn("title", "Title").MakeSearchable(), asaka.TextColumn("body", "Body").MakeSearchable()}
	res := func(slug string, mode asaka.GlobalSearchMode) *asaka.Resource {
		return &asaka.Resource{Slug: slug, Label: slug, Model: asaka.Model[GsDoc](), SoftDeletes: true, Columns: cols, GlobalSearch: mode}
	}
	denied := res("gs-denied", asaka.SearchEngine)
	denied.Policy = asaka.Policy{CanView: func(*web.Request) bool { return false }}
	return []*asaka.Resource{res("gs-docs", asaka.SearchEngine), res("gs-plain", asaka.SearchColumns), denied}
}

// gsSetup serves a panel with gs-docs (SearchEngine), gs-plain (SearchColumns,
// the default) and gs-denied (SearchEngine, but CanView refuses). The panel
// scopes by tenant_id, which the X-Tenant header sets. With eng nil the
// application searches with the database engine.
func gsSetup(t *testing.T, eng *gsEngine, extra ...*asaka.Resource) *gsEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	gsSchema(t, driver, dsn)

	p := asaka.New("Search Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.WithTenantScope("tenant_id", func(ctx context.Context) (any, bool) {
		r, ok := ctx.(*web.Request)
		if !ok {
			return asaka.AllTenants, true
		}
		// A string, as the tenant of WithTenancy is: the engine has to be given the column's type.
		if v := r.Header.Get("X-Tenant"); v != "" {
			return v, true
		}
		return asaka.AllTenants, true
	})
	p.Register(append(gsResources(), extra...)...)

	env := map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}
	opts := laravel.Options{
		Drivers:    []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Searchable: []any{GsDoc{}, GsUID{}, GsShadow{}, GsNoted{}},
		Routes:     laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}
	if eng != nil {
		opts.SearchEngines = map[string]search.Engine{"gs": eng}
		env["SEARCH_ENGINE"] = "gs"
	}
	client := laraveltest.New(t, opts, laraveltest.Env(env))
	return &gsEnv{client: client, ctx: client.Context(), eng: eng}
}

func gsSchema(t *testing.T, driver, dsn string) {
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
	drop, dropUIDs := `DROP TABLE IF EXISTS gs_docs`, `DROP TABLE IF EXISTS gs_uids`
	uuidCol := "UUID"
	switch driver {
	case "mysql":
		uuidCol = "CHAR(36)"
	case "sqlite":
		uuidCol = "TEXT"
	}
	for _, s := range []string{
		drop, dropUIDs,
		fmt.Sprintf(`CREATE TABLE gs_uids (id %s PRIMARY KEY, tenant_id BIGINT NOT NULL DEFAULT 0, title VARCHAR(190) NOT NULL DEFAULT '', body TEXT NOT NULL, deleted_at %s NULL)`, uuidCol, ts),
		fmt.Sprintf(`CREATE TABLE gs_docs (id %s, tenant_id BIGINT NOT NULL DEFAULT 0, title VARCHAR(190) NOT NULL DEFAULT '', body TEXT NOT NULL, notes VARCHAR(190) NOT NULL DEFAULT '', deleted_at %s NULL)`, idCol, ts),
	} {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() { _, _ = conn.ExecContext(ctx, drop); _, _ = conn.ExecContext(ctx, dropUIDs) })
}

// seed creates the docs, which the engine of the test then holds.
func (e *gsEnv) seed(t *testing.T, docs ...GsDoc) []GsDoc {
	t.Helper()
	out := make([]GsDoc, len(docs))
	for i, d := range docs {
		if err := model.Create(event.Muted(e.ctx), &d); err != nil {
			t.Fatalf("seed doc: %v", err)
		}
		out[i] = d
	}
	if e.eng != nil {
		for _, d := range out {
			e.eng.hold("gs_docs", gsEntry{key: strconv.FormatInt(d.ID, 10), tenant: d.TenantID, title: d.Title, body: d.Body})
		}
	}
	return out
}

// seedUIDs creates rows with a uuid key.
func (e *gsEnv) seedUIDs(t *testing.T, docs ...GsUID) []GsUID {
	t.Helper()
	out := make([]GsUID, len(docs))
	for i, d := range docs {
		d.ID = uuid.New()
		if err := model.Create(event.Muted(e.ctx), &d); err != nil {
			t.Fatalf("seed uid doc: %v", err)
		}
		out[i] = d
		if e.eng != nil {
			e.eng.hold("gs_uids", gsEntry{key: d.ID.String(), tenant: d.TenantID, title: d.Title, body: d.Body})
		}
	}
	return out
}

// search returns the titles that Cmd+K found for q, by Resource slug.
func (e *gsEnv) search(t *testing.T, tenant int64, q string) map[string][]string {
	t.Helper()
	c := e.client
	if tenant != 0 {
		c = c.WithHeader("X-Tenant", strconv.FormatInt(tenant, 10))
	}
	body := c.Get("/admin/search?q=" + q).AssertOK().Body
	var page struct {
		Groups []struct {
			Slug  string `json:"slug"`
			Items []struct {
				Title string `json:"title"`
			} `json:"items"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	out := map[string][]string{}
	for _, g := range page.Groups {
		for _, it := range g.Items {
			out[g.Slug] = append(out[g.Slug], it.Title)
		}
	}
	return out
}

func gsEqual(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

// 1: SearchEngine lists the rows in the engine's order (a title match, which
// weighs 3, before a body match), and 5 of them. SearchColumns keeps ILIKE's
// newest-first order.
func TestGlobalSearchEngineOrdersByTheEnginesRanking(t *testing.T) {
	e := gsSetup(t, &gsEngine{})
	e.seed(t,
		GsDoc{Title: "Notes", Body: "carbonara recipe"},
		GsDoc{Title: "Carbonara"},
		GsDoc{Title: "Lunch", Body: "carbonara carbonara"},
		GsDoc{Title: "Carbonara night", Body: "carbonara"},
		GsDoc{Title: "Misc 5", Body: "carbonara"},
		GsDoc{Title: "Misc 6", Body: "carbonara"},
		GsDoc{Title: "Misc 7", Body: "carbonara"},
		GsDoc{Title: "Misc 8", Body: "carbonara"},
	)

	got := e.search(t, 0, "carbonara")
	gsEqual(t, "gs-docs (engine)", got["gs-docs"], []string{"Carbonara night", "Carbonara", "Misc 8", "Misc 7", "Misc 6"})
	gsEqual(t, "gs-plain (ILIKE)", got["gs-plain"], []string{"Misc 8", "Misc 7", "Misc 6", "Misc 5", "Carbonara night"})
}

// 2: a tenant sees only its own rows. The engine gets the tenant as a filter and
// Limit 20, and Asaka's SQL filters again, so an engine that ignores the filter
// leaks nothing; with the database engine, the engine's own filter keeps the
// other tenant's newer rows from filling the 20 keys.
func TestGlobalSearchEngineNeverShowsAnotherTenant(t *testing.T) {
	t.Run("the request carries the tenant and the limit", func(t *testing.T) {
		e := gsSetup(t, &gsEngine{})
		e.seed(t, GsDoc{TenantID: 1, Title: "mine carbonara"}, GsDoc{TenantID: 2, Title: "theirs carbonara"})

		gsEqual(t, "tenant 1", e.search(t, 1, "carbonara")["gs-docs"], []string{"mine carbonara"})
		var req *search.Request
		for _, r := range e.eng.requests() {
			req = &r
		}
		if req == nil || len(req.Filters) != 1 || req.Filters[0].Column != "tenant_id" || req.Filters[0].Op != search.Equal || req.Filters[0].Value != int64(1) {
			t.Fatalf("the engine got %+v, want one filter tenant_id = int64(1)", req)
		}
		if req.Limit != 20 || req.Terms != "carbonara" {
			t.Errorf("the engine got limit %d and terms %q, want 20 and carbonara", req.Limit, req.Terms)
		}
	})

	t.Run("an engine that ignores the filter leaks nothing", func(t *testing.T) {
		e := gsSetup(t, &gsEngine{leaky: true})
		e.seed(t, GsDoc{TenantID: 1, Title: "mine carbonara"}, GsDoc{TenantID: 2, Title: "theirs carbonara"})

		gsEqual(t, "tenant 1", e.search(t, 1, "carbonara")["gs-docs"], []string{"mine carbonara"})
		gsEqual(t, "tenant 2", e.search(t, 2, "carbonara")["gs-docs"], []string{"theirs carbonara"})
	})

	t.Run("the database engine, with another tenant's newer rows", func(t *testing.T) {
		e := gsSetup(t, nil)
		docs := []GsDoc{{TenantID: 1, Title: "mine carbonara"}}
		for i := range 25 {
			docs = append(docs, GsDoc{TenantID: 2, Title: fmt.Sprintf("theirs carbonara %d", i)})
		}
		e.seed(t, docs...)

		gsEqual(t, "tenant 1", e.search(t, 1, "carbonara")["gs-docs"], []string{"mine carbonara"})
		if got := e.search(t, 2, "carbonara")["gs-docs"]; len(got) != 5 {
			t.Errorf("tenant 2 got %d rows, want 5", len(got))
		}
	})
}

// 3: a row that the index still holds but the table deleted (soft) is not shown,
// and a Resource whose Policy refuses the view is not shown at all.
func TestGlobalSearchEngineDropsDeletedRowsAndDeniedResources(t *testing.T) {
	e := gsSetup(t, &gsEngine{})
	docs := e.seed(t, GsDoc{Title: "alive carbonara"}, GsDoc{Title: "gone carbonara"})
	gone := docs[1]
	if err := model.Update(event.Muted(e.ctx), &gone, db.Values{"deleted_at": time.Now()}); err != nil {
		t.Fatal(err)
	}

	got := e.search(t, 0, "carbonara")
	gsEqual(t, "gs-docs", got["gs-docs"], []string{"alive carbonara"})
	if _, ok := got["gs-denied"]; ok {
		t.Errorf("the denied Resource is in the results: %v", got["gs-denied"])
	}
}

// 4: the tenant column must be filterable, and the Resource needs a Model.
func TestGlobalSearchEngineNeedsAFilterableTenantAndAModel(t *testing.T) {
	build := func(tenant string, res *asaka.Resource) *asaka.Panel {
		p := asaka.New("P", "/p").WithoutAuth()
		if tenant != "" {
			p.TenantColumn = tenant
		}
		p.Resources = append(p.Resources, res) // appended directly: Register would fill Table of a Model first
		return p
	}
	loose := &asaka.Resource{Slug: "loose", Table: "gs_docs", Model: asaka.Model[GsLoose](), GlobalSearch: asaka.SearchEngine}
	bare := &asaka.Resource{Slug: "bare", Table: "gs_docs", GlobalSearch: asaka.SearchEngine}
	fine := &asaka.Resource{Slug: "fine", Table: "gs_docs", Model: asaka.Model[GsDoc](), GlobalSearch: asaka.SearchEngine}
	plain := &asaka.Resource{Slug: "plain", Table: "gs_docs", Model: asaka.Model[GsLoose](), GlobalSearch: asaka.SearchColumns}

	for _, tc := range []struct {
		res  *asaka.Resource
		want []string
	}{
		{loose, []string{`resource "loose"`, "tenant_id", "filterable"}},
		{bare, []string{`resource "bare"`, "Model"}},
	} {
		_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(build("tenant_id", tc.res))}})
		if err == nil {
			t.Fatalf("Package accepted %q", tc.res.Slug)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("error %q lacks %q", err, w)
			}
		}
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), tc.res.Slug) {
					t.Fatalf("Mount of %q panicked with %v, want a panic that names it", tc.res.Slug, r)
				}
			}()
			build("tenant_id", tc.res).Mount(routing.New())
		}()
	}

	// A panel with no tenant column does not need a filterable one, and a Resource
	// that keeps the default SearchColumns needs neither.
	build("", &asaka.Resource{Slug: "loose", Table: "gs_docs", Model: asaka.Model[GsLoose](), GlobalSearch: asaka.SearchEngine}).Mount(routing.New())
	build("tenant_id", fine).Mount(routing.New())
	build("tenant_id", plain).Mount(routing.New())
}

// slogCapture collects what the default logger writes while the test runs.
type slogCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *slogCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func (c *slogCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// 5: an engine that fails sends that Resource back to ILIKE, with a log; the
// rest of Cmd+K is not stopped.
func TestGlobalSearchEngineFallsBackToColumnsWhenTheEngineFails(t *testing.T) {
	logs := &slogCapture{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	e := gsSetup(t, &gsEngine{fail: errors.New("meilisearch is down")})
	e.seed(t, GsDoc{Title: "Carbonara old"}, GsDoc{Title: "Carbonara new"})

	e.search(t, 0, "carbonara")
	got := e.search(t, 0, "carbonara")
	gsEqual(t, "gs-docs (fell back)", got["gs-docs"], []string{"Carbonara new", "Carbonara old"})
	gsEqual(t, "gs-plain", got["gs-plain"], []string{"Carbonara new", "Carbonara old"})
	if !strings.Contains(logs.String(), "meilisearch is down") || !strings.Contains(logs.String(), "gs-docs") {
		t.Errorf("the failure was not logged with the Resource: %q", logs.String())
	}
	if n := strings.Count(logs.String(), "meilisearch is down"); n != 1 {
		t.Errorf("the failure was logged %d times for 2 searches, want once per Resource", n)
	}
	if n := len(e.eng.requests()); n != 2 {
		t.Errorf("the engine was asked %d times, want 2 (gs-docs, twice)", n)
	}
}

// 6: SearchColumns, the default, does not ask the engine and searches as before.
func TestGlobalSearchColumnsIsTheDefaultAndSkipsTheEngine(t *testing.T) {
	if (asaka.Resource{}).GlobalSearch != asaka.SearchColumns {
		t.Fatal("the zero value of GlobalSearch is not SearchColumns")
	}
	e := gsSetup(t, &gsEngine{})
	e.seed(t, GsDoc{Title: "Carbonara", Body: ""}, GsDoc{Title: "Pasta", Body: "with CARBONARA"}, GsDoc{Title: "Salad"})

	got := e.search(t, 0, "carbonara")
	gsEqual(t, "gs-plain", got["gs-plain"], []string{"Pasta", "Carbonara"})
	// gs-docs asked the engine once; gs-plain never did.
	if n := len(e.eng.requests()); n != 1 {
		t.Errorf("the engine was asked %d times, want 1", n)
	}
}

func gsCapture(t *testing.T) *slogCapture {
	t.Helper()
	logs := &slogCapture{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return logs
}

// 8: an engine that hangs gets its own short deadline, so the columns of that
// Resource, and the Resources after it, are still searched.
func TestGlobalSearchEngineHasItsOwnDeadline(t *testing.T) {
	gsCapture(t)
	e := gsSetup(t, &gsEngine{hang: true})
	e.seed(t, GsDoc{Title: "Carbonara old"}, GsDoc{Title: "Carbonara new"})

	started := time.Now()
	got := e.search(t, 0, "carbonara")
	gsEqual(t, "gs-docs (fell back)", got["gs-docs"], []string{"Carbonara new", "Carbonara old"})
	gsEqual(t, "gs-plain (after it)", got["gs-plain"], []string{"Carbonara new", "Carbonara old"})
	if d := time.Since(started); d > 5*time.Second {
		t.Errorf("Cmd+K took %v for a hanging engine, want about 2s", d)
	}
}

// 9: the tenant of the tenancy mode is a string; the engine is given the type of
// the column (the strict engine of the test finds nothing for "1").
func TestGlobalSearchEngineGetsTheTenantInTheColumnsType(t *testing.T) {
	e := gsSetup(t, &gsEngine{})
	e.seed(t, GsDoc{TenantID: 7, Title: "seven carbonara"}, GsDoc{TenantID: 8, Title: "eight carbonara"})

	gsEqual(t, "tenant 7", e.search(t, 7, "carbonara")["gs-docs"], []string{"seven carbonara"})
	req := e.eng.requests()[0]
	if v, ok := req.Filters[0].Value.(int64); !ok || v != 7 {
		t.Errorf("the engine was given %#v, want int64(7)", req.Filters[0].Value)
	}

	// A tenant that is not a number for an integer column cannot be given to the
	// engine: the Resource is searched with its columns.
	gsCapture(t)
	if got := e.client.WithHeader("X-Tenant", "seven").Get("/admin/search?q=carbonara").AssertOK().Body; strings.Contains(got, "seven carbonara") || strings.Contains(got, "eight carbonara") {
		t.Errorf("a tenant that is not a number found rows: %s", got)
	}
}

// 10: when the engine's keys are all rows that the table has deleted (they fill
// its top 20), the Resource is searched with its columns instead of showing nothing.
func TestGlobalSearchEngineFallsBackWhenEveryKeyIsGone(t *testing.T) {
	logs := gsCapture(t)
	e := gsSetup(t, &gsEngine{})
	alive := e.seed(t, GsDoc{Title: "alive carbonara roll"})
	var gone []GsDoc
	for i := range 22 {
		gone = append(gone, GsDoc{Title: fmt.Sprintf("carbonara %d", i)})
	}
	for _, d := range e.seed(t, gone...) {
		if err := model.Update(event.Muted(e.ctx), &d, db.Values{"deleted_at": time.Now()}); err != nil {
			t.Fatal(err)
		}
	}

	// The engine ranks the deleted rows first (a title match each, newest first).
	got := e.search(t, 0, "carbonara")
	gsEqual(t, "gs-docs", got["gs-docs"], []string{alive[0].Title})
	_ = logs
}

// 11: a model whose tags are on its SearchDocument is checked and searched
// through the document.
func TestGlobalSearchEngineReadsTheTagsOfTheSearchDocument(t *testing.T) {
	shadow := &asaka.Resource{Slug: "gs-shadow", Label: "Shadow", Model: asaka.Model[GsShadow](), SoftDeletes: true,
		Columns: []asaka.Column{asaka.TextColumn("title", "Title").MakeSearchable()}, GlobalSearch: asaka.SearchEngine}
	e := gsSetup(t, nil, shadow)
	e.seed(t, GsDoc{TenantID: 1, Title: "mine carbonara"}, GsDoc{TenantID: 2, Title: "theirs carbonara"})
	gsEqual(t, "gs-shadow", e.search(t, 1, "carbonara")["gs-shadow"], []string{"mine carbonara"})

	build := func(res *asaka.Resource) error {
		p := asaka.New("P", "/p").WithoutAuth()
		p.TenantColumn = "tenant_id"
		p.Resources = append(p.Resources, res)
		_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
		return err
	}
	fine := &asaka.Resource{Slug: "fine", Table: "gs_docs", Model: asaka.Model[GsShadow](), GlobalSearch: asaka.SearchEngine}
	if err := build(fine); err != nil {
		t.Errorf("Package refused a model whose SearchDocument has a filterable tenant: %v", err)
	}
	loose := &asaka.Resource{Slug: "loose", Table: "gs_docs", Model: asaka.Model[GsShadowLoose](), GlobalSearch: asaka.SearchEngine}
	if err := build(loose); err == nil || !strings.Contains(err.Error(), "filterable") {
		t.Errorf("Package accepted a SearchDocument whose tenant is not filterable: %v", err)
	}
}

// 12: a Resource with a uuid key is found through the engine too.
func TestGlobalSearchEngineWorksWithAUUIDKey(t *testing.T) {
	uids := &asaka.Resource{Slug: "gs-uids", Label: "Uids", Model: asaka.Model[GsUID](), SoftDeletes: true,
		Columns: []asaka.Column{asaka.TextColumn("title", "Title").MakeSearchable()}, GlobalSearch: asaka.SearchEngine}
	e := gsSetup(t, &gsEngine{}, uids)
	e.seedUIDs(t,
		GsUID{TenantID: 1, Title: "Notes", Body: "carbonara"},
		GsUID{TenantID: 1, Title: "Carbonara"},
		GsUID{TenantID: 2, Title: "theirs carbonara"},
	)
	gsEqual(t, "gs-uids", e.search(t, 1, "carbonara")["gs-uids"], []string{"Carbonara", "Notes"})
}

// 13: a model that is not in Searchable is an error of the search, which sends
// that Resource back to its columns.
func TestGlobalSearchEngineFallsBackForAModelThatIsNotSearchable(t *testing.T) {
	logs := gsCapture(t)
	unlisted := &asaka.Resource{Slug: "gs-unlisted", Label: "Unlisted", Model: asaka.Model[GsUnlisted](), SoftDeletes: true,
		Columns: []asaka.Column{asaka.TextColumn("title", "Title").MakeSearchable()}, GlobalSearch: asaka.SearchEngine}
	e := gsSetup(t, nil, unlisted)
	e.seed(t, GsDoc{Title: "Carbonara old"}, GsDoc{Title: "Carbonara new"})

	gsEqual(t, "gs-unlisted", e.search(t, 0, "carbonara")["gs-unlisted"], []string{"Carbonara new", "Carbonara old"})
	if !strings.Contains(logs.String(), "gs-unlisted") || !strings.Contains(logs.String(), "Searchable") {
		t.Errorf("the error was not logged: %q", logs.String())
	}
}

// 5: when the user may not see a field that the engine indexes as text, Cmd+K
// does not ask the engine (a search for the field's words would tell whether a
// row holds them); it searches the visible columns.
func TestGlobalSearchEngineIsSkippedForAHiddenTextField(t *testing.T) {
	seeNotes := func(r *web.Request) bool { return r.Header.Get("X-Notes") != "" }
	noted := &asaka.Resource{
		Slug: "gs-noted", Label: "gs-noted", Model: asaka.Model[GsNoted](), SoftDeletes: true, GlobalSearch: asaka.SearchEngine,
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title").MakeSearchable(),
			asaka.TextColumn("notes", "Notes").MakeSearchable().VisibleFor(seeNotes),
		},
	}
	e := gsSetup(t, &gsEngine{}, noted)
	row := GsNoted{Title: "Plain", Notes: "carbonara secret"}
	if err := model.Create(event.Muted(e.ctx), &row); err != nil {
		t.Fatal(err)
	}
	e.eng.hold("gs_noted", gsEntry{key: strconv.FormatInt(row.ID, 10), title: row.Title, body: row.Notes})

	titles := func(c *laraveltest.Client) []string {
		var page struct {
			Groups []struct {
				Slug  string `json:"slug"`
				Items []struct {
					Title string `json:"title"`
				} `json:"items"`
			} `json:"groups"`
		}
		if err := json.Unmarshal([]byte(c.Get("/admin/search?q=carbonara").AssertOK().Body), &page); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range page.Groups {
			if g.Slug == "gs-noted" {
				for _, it := range g.Items {
					out = append(out, it.Title)
				}
			}
		}
		return out
	}

	gsEqual(t, "a user who may not see notes", titles(e.client), nil)
	if slices.Contains(e.eng.searchedIndexes(), "gs_noted") {
		t.Errorf("the engine was asked for a Resource with a hidden text field: %v", e.eng.searchedIndexes())
	}

	gsEqual(t, "a user who may see notes", titles(e.client.WithHeader("X-Notes", "1")), []string{"Plain"})
	if !slices.Contains(e.eng.searchedIndexes(), "gs_noted") {
		t.Errorf("the engine was not asked for a user who may see every field: %v", e.eng.searchedIndexes())
	}
}

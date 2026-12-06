package asaka_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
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
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// v0.26: VisibleFor hides a column, a field or an infolist entry from the users
// who may not see it, on every exit; EditableFor shows a field read only.

// FpUser is the user of the field permission tests. Admin may see and edit what the others may not.
type FpUser struct {
	ID    int64
	Admin bool
}

type FpItem struct {
	ID        int64
	Name      string
	Wholesale string
	Margin    int64
	Note      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (FpItem) TableName() string { return "fp_items" }

// The secrets: a value, a number and the labels of the columns that hold them.
const (
	fpSecret      = "WSALE-4242"
	fpMargin      = "7654321"
	fpSecretLabel = "Wholesale Price"
	fpMarginLabel = "Margin Amount"
	fpMessage     = "You may not change this field."
)

func fpAdminOnly() auth.Ability[FpUser] {
	return func(_ context.Context, u *FpUser) error { return auth.Allow(u.Admin) }
}

func fpGuestAdminOnly() auth.GuestAbility[FpUser] {
	return func(_ context.Context, u *FpUser) error { return auth.Allow(u != nil && u.Admin) }
}

type fpPDF struct {
	mu    sync.Mutex
	calls [][]map[string]any
}

func fpResource(slug string, run *rsRun, mutate ...func(*asaka.Resource)) *asaka.Resource {
	touch := asaka.Action{Name: "touch", Label: "Touch", Run: func(_ context.Context, ids []int64) (string, error) {
		run.mu.Lock()
		defer run.mu.Unlock()
		run.ran = append(run.ran, ids)
		return "touched", nil
	}}
	res := &asaka.Resource{
		Slug: slug, Model: asaka.Model[FpItem](), Label: "Items", SingularLabel: "Item", DefaultSort: "id", DefaultDir: "desc", HasViewPage: true,
		Columns: []asaka.Column{
			asaka.TextColumn("name", "Name").MakeSearchable().MakeSortable(),
			asaka.TextColumn("wholesale", fpSecretLabel).MakeSearchable().MakeSortable().VisibleFor(asaka.Allows(fpAdminOnly)),
			asaka.MoneyColumn("margin", fpMarginLabel).SummarizeSum().VisibleFor(asaka.Allows(fpAdminOnly)),
			asaka.TextColumn("note", "Note"),
		},
		Fields: []asaka.Field{
			asaka.TextInput("name", "Name").MakeRequired(),
			asaka.TextInput("wholesale", fpSecretLabel).VisibleFor(asaka.Allows(fpAdminOnly)),
			asaka.TextInput("margin", fpMarginLabel).VisibleFor(asaka.Allows(fpAdminOnly)),
			asaka.TextInput("note", "Note").EditableFor(asaka.Allows(fpAdminOnly)),
		},
		Filters:     []asaka.Filter{asaka.SelectFilter("wholesale", fpSecretLabel, []asaka.Option{{Value: fpSecret, Label: fpSecret}})},
		Groups:      []asaka.TableGroup{{Column: "wholesale", Label: fpSecretLabel}},
		BulkActions: []asaka.Action{touch},
	}
	for _, m := range mutate {
		m(res)
	}
	return res
}

type fpEnv struct {
	driver string
	client *laraveltest.Client
	ctx    context.Context
	run    *rsRun
	pdf    *fpPDF
}

func fpSetup(t *testing.T, resources ...func(run *rsRun) *asaka.Resource) *fpEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	dctx := conn.Context(context.Background())
	idCol, ts := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	switch driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	for _, s := range []string{
		`DROP TABLE IF EXISTS fp_items`, `DROP TABLE IF EXISTS activity_logs`,
		fmt.Sprintf(`CREATE TABLE fp_items (id %s, name VARCHAR(190) NOT NULL, wholesale VARCHAR(190) NOT NULL DEFAULT '', margin BIGINT NOT NULL DEFAULT 0, note VARCHAR(190) NOT NULL DEFAULT '', created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts),
	} {
		if _, err := conn.ExecContext(dctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() { _, _ = conn.ExecContext(dctx, `DROP TABLE IF EXISTS fp_items`) })

	e := &fpEnv{driver: driver, run: &rsRun{}, pdf: &fpPDF{}}
	p := asaka.New("Field Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	p.WithPDFRenderer(func(_ *web.Request, _ *asaka.Resource, rows []map[string]any, _ bool) ([]byte, error) {
		e.pdf.mu.Lock()
		defer e.pdf.mu.Unlock()
		e.pdf.calls = append(e.pdf.calls, rows)
		return []byte("%PDF-1.4 test"), nil
	})
	p.Register(fpResource("fp-items", e.run))
	for _, mk := range resources {
		p.Register(mk(e.run))
	}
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

func (e *fpEnv) as(admin bool) *laraveltest.Client {
	return e.client.ActingAs(&FpUser{ID: 1, Admin: admin}).WithoutRedirects().WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

// visitor is a request with no login.
func (e *fpEnv) visitor() *laraveltest.Client {
	return e.client.WithoutRedirects().WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

func (e *fpEnv) seed(t *testing.T, items ...FpItem) []FpItem {
	t.Helper()
	for i := range items {
		if err := model.Create(event.Muted(e.ctx), &items[i]); err != nil {
			t.Fatal(err)
		}
	}
	return items
}

func (e *fpEnv) item(t *testing.T, id int64) FpItem {
	t.Helper()
	m, err := model.Find[FpItem](e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// fpSeed makes three rows whose wholesale order is the reverse of their id order.
func fpSeed(t *testing.T, e *fpEnv) []FpItem {
	return e.seed(t,
		FpItem{Name: "Widget A", Wholesale: fpSecret + "-c", Margin: 7654321, Note: "n1"},
		FpItem{Name: "Widget B", Wholesale: fpSecret + "-b", Margin: 7654322, Note: "n2"},
		FpItem{Name: "Widget C", Wholesale: fpSecret + "-a", Margin: 7654323, Note: "n3"},
	)
}

// fpNoLeak fails when body says what only an admin may know: a value, a number or the name of a hidden column.
func fpNoLeak(t *testing.T, what, body string) {
	t.Helper()
	for _, secret := range []string{fpSecret, fpMargin[:6], fpSecretLabel, fpMarginLabel, `"wholesale"`, `"margin"`, "Wholesale", "WSALE"} {
		if strings.Contains(body, secret) {
			t.Errorf("%s leaks %q: %.400s", what, secret, body)
			return
		}
	}
}

// 1: every exit of a Resource leaves out what the user may not see.
func TestHiddenColumnsAndFieldsLeakOnNoExit(t *testing.T) {
	e := fpSetup(t)
	items := fpSeed(t, e)
	as := e.as(false)
	id := fmt.Sprint(items[0].ID)

	exits := map[string]string{
		"list":          "/admin/fp-items",
		"list sorted":   "/admin/fp-items?sort=wholesale&dir=asc",
		"list searched": "/admin/fp-items?search=Widget",
		"list grouped":  "/admin/fp-items?group=wholesale",
		"view":          "/admin/fp-items/" + id,
		"edit":          "/admin/fp-items/" + id + "/edit",
		"create":        "/admin/fp-items/create",
		"csv":           "/admin/fp-items/export.csv",
		"cmd+k":         "/admin/search?q=Widget",
	}
	exits["pdf list"] = "/admin/fp-items/export.pdf"
	wantPDFs := 2
	for what, path := range exits {
		fpNoLeak(t, what, as.Get(path).AssertOK().Body)
	}

	as.Get("/admin/fp-items/" + id + "/pdf").AssertOK()
	e.pdf.mu.Lock()
	for _, rows := range e.pdf.calls {
		for _, row := range rows {
			b, _ := json.Marshal(row)
			fpNoLeak(t, "pdf", string(b))
		}
	}
	if len(e.pdf.calls) != wantPDFs {
		t.Errorf("%d PDFs rendered, want %d", len(e.pdf.calls), wantPDFs)
	}
	e.pdf.mu.Unlock()

	// An admin sees all of it, so the test above is not empty by accident.
	admin := e.as(true)
	for what, path := range map[string]string{"list": "/admin/fp-items", "view": "/admin/fp-items/" + id, "edit": "/admin/fp-items/" + id + "/edit", "csv": "/admin/fp-items/export.csv"} {
		body := admin.Get(path).AssertOK().Body
		if !strings.Contains(body, fpSecret) || !strings.Contains(body, fpSecretLabel) {
			t.Errorf("an admin does not see the hidden column in the %s: %.300s", what, body)
		}
	}
}

// 2: the results of a write say nothing either: a bulk run, a stale 409 and an inline edit.
func TestHiddenColumnsAndFieldsLeakOnNoWriteResponse(t *testing.T) {
	e := fpSetup(t)
	items := fpSeed(t, e)
	as := e.as(false)
	id := fmt.Sprint(items[0].ID)

	res := as.PostJSON("/admin/fp-items/actions/touch", map[string]any{"ids": []int64{items[0].ID, items[1].ID}})
	fpNoLeak(t, "a bulk run", res.Body)
	res = as.PostJSON("/admin/fp-items/bulk-delete", map[string]any{"ids": []int64{items[2].ID}})
	fpNoLeak(t, "a bulk delete", res.Body)

	// A save of a stale form: someone changed the hidden value, the user's form is older.
	res = as.PutJSON("/admin/fp-items/"+id, map[string]any{"name": "Renamed", "_version": "stale", "_original": map[string]any{"name": "Widget A", "note": "old"}})
	rsStatus(t, "a stale save", res, http.StatusConflict)
	fpNoLeak(t, "a stale 409", res.Body)

	res = as.PatchJSON("/admin/fp-items/"+id+"/inline", map[string]any{"field": "name", "value": "Inline"})
	rsStatus(t, "an inline edit", res, http.StatusOK)
	fpNoLeak(t, "an inline edit", res.Body)
	rsStatus(t, "an inline edit of a hidden field", as.PatchJSON("/admin/fp-items/"+id+"/inline", map[string]any{"field": "wholesale", "value": "x"}), http.StatusUnprocessableEntity)
	if got := e.item(t, items[0].ID); got.Wholesale != fpSecret+"-c" || got.Name != "Inline" {
		t.Fatalf("the row is %+v", got)
	}
}

// 3: the hidden values cannot be guessed by sorting, searching, filtering or grouping: the request is as if the column were not there.
func TestHiddenColumnsAreNotUsedToSortSearchFilterOrGroup(t *testing.T) {
	e := fpSetup(t)
	items := fpSeed(t, e)
	as := e.as(false)
	ids := func(path string) []int64 {
		return rsIDs(t, rsPage(t, as.Get(path).AssertOK())["records"])
	}

	// Sorting by a hidden column is sorting by a column that does not exist: the default order. The wholesale order is the reverse of it.
	want := ids("/admin/fp-items?sort=bogus&dir=asc")
	if !slices.Equal(want, []int64{items[0].ID, items[1].ID, items[2].ID}) {
		t.Fatalf("the default order is %v", want)
	}
	for _, path := range []string{"/admin/fp-items?sort=wholesale&dir=asc", "/admin/fp-items?sort=margin&dir=asc"} {
		if got := ids(path); !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v", path, got, want)
		}
	}
	// A search for the secret finds nothing (the column is not searched), a filter on it filters nothing.
	if got := ids("/admin/fp-items?search=" + fpSecret); len(got) != 0 {
		t.Errorf("a search for the hidden value finds %v", got)
	}
	if got := ids("/admin/fp-items?filter_wholesale=" + fpSecret + "-a"); len(got) != 3 {
		t.Errorf("a filter on the hidden column leaves %v", got)
	}
	// The admin does search, sort and filter by it.
	admin := e.as(true)
	if got := rsIDs(t, rsPage(t, admin.Get("/admin/fp-items?search="+fpSecret+"-a").AssertOK())["records"]); !slices.Equal(got, []int64{items[2].ID}) {
		t.Errorf("an admin searching the column finds %v", got)
	}
	if got := rsIDs(t, rsPage(t, admin.Get("/admin/fp-items?sort=wholesale&dir=asc").AssertOK())["records"]); !slices.Equal(got, []int64{items[2].ID, items[1].ID, items[0].ID}) {
		t.Errorf("an admin sorting by the column gets %v", got)
	}
}

// 4: the summary of a hidden column is not sent either.
func TestHiddenColumnSummaryIsNotSent(t *testing.T) {
	e := fpSetup(t)
	fpSeed(t, e)
	page := rsPage(t, e.as(false).Get("/admin/fp-items").AssertOK())
	if sum, _ := page["summaries"].(map[string]any); len(sum) != 0 {
		t.Errorf("summaries = %v, want none", sum)
	}
	if sum, _ := rsPage(t, e.as(true).Get("/admin/fp-items").AssertOK())["summaries"].(map[string]any); sum["margin"] == nil {
		t.Errorf("an admin has no summary of the margin: %v", sum)
	}
}

// 5: a form with a field that the user may not edit shows it read only, and a save may not change it.
func TestNotEditableFieldIsReadOnlyAndASaveCannotChangeIt(t *testing.T) {
	e := fpSetup(t)
	items := fpSeed(t, e)
	as := e.as(false)
	id := fmt.Sprint(items[0].ID)
	base := "/admin/fp-items/"

	// The edit and create forms say which fields are read only.
	for _, path := range []string{base + id + "/edit", base + "create"} {
		body := as.Get(path).AssertOK().Body
		var page struct {
			Props struct {
				Resource struct {
					Fields []struct {
						Name        string `json:"name"`
						NotEditable bool   `json:"not_editable"`
					} `json:"fields"`
				} `json:"resource"`
			} `json:"props"`
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, f := range page.Props.Resource.Fields {
			seen[f.Name] = f.NotEditable
		}
		if v, ok := seen["note"]; !ok || !v {
			t.Errorf("%s: the note is %v (present %v), want read only", path, v, ok)
		}
		if v, ok := seen["name"]; !ok || v {
			t.Errorf("%s: the name is read only", path)
		}
	}

	// A different value is a 422 on that field, and nothing is saved.
	res := as.PutJSON(base+id, map[string]any{"name": "New name", "note": "changed"})
	rsStatus(t, "a save with a changed read only field", res, http.StatusUnprocessableEntity)
	if !strings.Contains(res.Body, fpMessage) || !strings.Contains(res.Body, `"note"`) {
		t.Errorf("the 422 = %s, want the message under note", res.Body)
	}
	if got := e.item(t, items[0].ID); got.Name != "Widget A" || got.Note != "n1" {
		t.Fatalf("a refused save changed the row: %+v", got)
	}
	// The same value, or none, is saved.
	rsStatus(t, "a save with the same value", as.PutJSON(base+id, map[string]any{"name": "Same", "note": "n1"}), http.StatusSeeOther)
	rsStatus(t, "a save with none", as.PutJSON(base+id, map[string]any{"name": "None"}), http.StatusSeeOther)
	if got := e.item(t, items[0].ID); got.Name != "None" || got.Note != "n1" {
		t.Fatalf("the row is %+v", got)
	}
	// A create may not carry it; an inline edit is a 403.
	rsStatus(t, "a create with it", as.PostJSON("/admin/fp-items", map[string]any{"name": "New", "note": "x"}), http.StatusUnprocessableEntity)
	rsStatus(t, "a create without it", as.PostJSON("/admin/fp-items", map[string]any{"name": "New"}), http.StatusFound)
	rsStatus(t, "an inline edit", as.PatchJSON(base+id+"/inline", map[string]any{"field": "note", "value": "x"}), http.StatusForbidden)
	if got := e.item(t, items[0].ID); got.Note != "n1" {
		t.Fatalf("an inline edit changed it: %+v", got)
	}

	// An admin may.
	admin := e.as(true)
	rsStatus(t, "an admin's save", admin.PutJSON(base+id, map[string]any{"name": "Admin", "note": "by admin"}), http.StatusSeeOther)
	rsStatus(t, "an admin's inline edit", admin.PatchJSON(base+id+"/inline", map[string]any{"field": "note", "value": "inline admin"}), http.StatusOK)
	if got := e.item(t, items[0].ID); got.Note != "inline admin" {
		t.Fatalf("the admin's edits are lost: %+v", got)
	}
}

// 6: a hidden field is not editable either, and a value for it is ignored as for a field that does not exist.
func TestHiddenFieldIsIgnoredByASave(t *testing.T) {
	e := fpSetup(t)
	items := fpSeed(t, e)
	as := e.as(false)
	res := as.PutJSON("/admin/fp-items/"+fmt.Sprint(items[0].ID), map[string]any{"name": "X", "wholesale": "hacked", "margin": 1})
	rsStatus(t, "a save with hidden fields", res, http.StatusSeeOther)
	fpNoLeak(t, "the answer to a save with hidden fields", res.Body)
	if got := e.item(t, items[0].ID); got.Wholesale != fpSecret+"-c" || got.Margin != 7654321 || got.Name != "X" {
		t.Fatalf("a hidden field was written: %+v", got)
	}
}

// 7: the infolist: an entry of a hidden column is absent, and a node can hide itself.
func TestInfolistEntriesFollowTheirColumnsAndNodes(t *testing.T) {
	e := fpSetup(t, func(run *rsRun) *asaka.Resource {
		return fpResource("fp-info", run, func(res *asaka.Resource) {
			res.InfolistSchema = []asaka.InfolistNode{
				asaka.InfoSection("Details",
					asaka.EntryNode(asaka.InfolistEntry{Name: "name", Label: "Name", Type: "text"}),
					asaka.EntryNode(asaka.InfolistEntry{Name: "wholesale", Label: fpSecretLabel, Type: "text"}),
				),
				asaka.InfoSection("Money",
					asaka.EntryNode(asaka.InfolistEntry{Name: "margin", Label: fpMarginLabel, Type: "text"}),
				),
				asaka.InfoSection("Admin only",
					asaka.EntryNode(asaka.InfolistEntry{Name: "note", Label: "Admin note", Type: "text"}),
				).VisibleFor(asaka.Allows(fpAdminOnly)),
			}
		})
	})
	items := fpSeed(t, e)
	path := "/admin/fp-info/" + fmt.Sprint(items[0].ID)

	body := e.as(false).Get(path).AssertOK().Body
	fpNoLeak(t, "the custom infolist", body)
	for _, gone := range []string{"Money", "Admin only", "Admin note"} {
		if strings.Contains(body, gone) {
			t.Errorf("a node that has nothing to show remains: %s", gone)
		}
	}
	if !strings.Contains(body, "Details") || !strings.Contains(body, "Widget A") {
		t.Errorf("the infolist lost what the user may see: %.300s", body)
	}
	if admin := e.as(true).Get(path).AssertOK().Body; !strings.Contains(admin, "Admin only") || !strings.Contains(admin, fpSecretLabel) || !strings.Contains(admin, "Money") {
		t.Errorf("an admin does not see the whole infolist: %.300s", admin)
	}
}

// 8: Allows and AllowsGuest turn an ability of the application into a rule; a visitor and a panic are a no.
func TestAllowsBridgesTheAbilitiesOfTheApplication(t *testing.T) {
	e := fpSetup(t, func(run *rsRun) *asaka.Resource {
		return fpResource("fp-guest", run, func(res *asaka.Resource) {
			res.Columns[1] = asaka.TextColumn("wholesale", fpSecretLabel).VisibleFor(asaka.AllowsGuest(fpGuestAdminOnly))
		})
	})
	fpSeed(t, e)

	// A guest of Allows (no login) is refused; a user is judged by the ability.
	if body := e.visitor().Get("/admin/fp-items").AssertOK().Body; strings.Contains(body, fpSecret) {
		t.Errorf("a visitor reads the hidden column: %.300s", body)
	}
	if body := e.visitor().Get("/admin/fp-guest").AssertOK().Body; strings.Contains(body, fpSecret) {
		t.Errorf("a visitor reads a column that AllowsGuest refuses: %.300s", body)
	}
	if body := e.as(true).Get("/admin/fp-guest").AssertOK().Body; !strings.Contains(body, fpSecret) {
		t.Errorf("an admin does not read a column that AllowsGuest allows")
	}
	broken := asaka.Allows(func() auth.Ability[FpUser] { panic("broken") })
	if broken(nil) {
		t.Error("an ability that panics allows")
	}
}

// 9: the queued CSV export carries the hidden columns of the user who asked, as the job has no user.
func TestQueuedExportLeavesOutTheColumnsHiddenFromTheUser(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	p.Resources[0].Columns = append(p.Resources[0].Columns, asaka.TextColumn("tenant_id", "Tenant Secret").VisibleFor(asaka.Allows(fpAdminOnly)))
	e := qcSetupPanel(t, p)
	pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
	queued := queuetest.New(e.client)

	user := e.client.ActingAs(&FpUser{ID: 1}).WithoutRedirects().WithHeader("X-User", "7").WithHeader("X-Tenant", "1")
	name := user.PostJSON("/admin/pk-items/export-async", nil).AssertAccepted().JSON[map[string]any]()["filename"].(string)
	job := queued.Pushed[asaka.ExportCSV]()[0].Job
	if !slices.Equal(job.Hidden, []string{"tenant_id"}) {
		t.Fatalf("the job hides %v, want tenant_id", job.Hidden)
	}
	e.client.Attempt(job).AssertSucceeded()
	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK().Body
	if !strings.Contains(got, "Mine") || strings.Contains(got, "Tenant Secret") {
		t.Fatalf("download = %q, want the name and no hidden column", got)
	}
}

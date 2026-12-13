package asaka_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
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

// MpUser is the application's user, the type of its auth.Ability policies.
type MpUser struct {
	ID     int64
	Banned bool
	Editor bool
}

// MpDoc keeps what its policies read (OwnerID, Locked, Private) in columns
// that no Column or Field of the Resource shows.
type MpDoc struct {
	ID        int64
	Title     string
	OwnerID   int64
	Locked    bool
	Private   bool
	SortOrder int64
	DeletedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (MpDoc) TableName() string { return "mp_docs" }

// MpTyped has a column of each type whose value the display map of a list
// would change (JSON, bytes, a time with a zone, an empty string, ciphertext).
type MpTyped struct {
	ID      int64
	Label   string
	Meta    db.JSON[map[string]string]
	Payload []byte
	Due     *time.Time
	Note    *string
	Secret  crypt.Encrypted[string]
}

func (MpTyped) TableName() string { return "mp_typed" }

// MpLong has a column whose name leaves no room for a long alias in PostgreSQL.
type MpLong struct {
	ID   int64
	Long string `db:"a_column_with_a_name_of_sixty_characters_in_total_for_the_alias"`
}

func (MpLong) TableName() string { return "mp_long" }

// MpClash has a column that looks like an alias of the panel.
type MpClash struct {
	ID int64
	X  string `db:"__ap1"`
}

func (MpClash) TableName() string { return "mp_clash" }

// MpOther is a model that is not MpDoc.
type MpOther struct {
	ID   int64
	Name string
}

func mpViewAny() auth.Ability[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(!u.Banned) }
}

func mpView(d *MpDoc) auth.Ability[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(!d.Private || d.OwnerID == u.ID) }
}

func mpCreate() auth.Ability[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(u.Editor) }
}

func mpUpdate(d *MpDoc) auth.Ability[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(d.OwnerID == u.ID && !d.Locked) }
}

func mpDelete(d *MpDoc) auth.Ability[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(d.OwnerID == u.ID) }
}

func mpFailing(*MpDoc) auth.Ability[MpUser] {
	return func(context.Context, *MpUser) error { return errors.New("the database is down") }
}

// The guest versions decide for a visitor who is not logged in (a nil user).
func mpGuestViewAny() auth.GuestAbility[MpUser] {
	return func(context.Context, *MpUser) error { return nil }
}

func mpGuestView(d *MpDoc) auth.GuestAbility[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(!d.Private) }
}

func mpGuestUpdate(d *MpDoc) auth.GuestAbility[MpUser] {
	return func(_ context.Context, u *MpUser) error { return auth.Allow(u != nil && d.OwnerID == u.ID) }
}

// mpHide denies another user's record as not found.
func mpHide(d *MpDoc) auth.Ability[MpUser] {
	return func(_ context.Context, u *MpUser) error {
		if d.OwnerID != u.ID {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}

var (
	mpDue  = time.Date(2026, 6, 1, 12, 34, 56, 0, time.UTC)
	mpBlob = []byte{0, 'a', 'b', 0xff}
)

// The abilities of MpTyped read values that must come back exactly as stored.
func mpTypedView(d *MpTyped) auth.Ability[MpUser] {
	return func(context.Context, *MpUser) error {
		return auth.Allow(d.Due != nil && d.Due.Equal(mpDue) && d.Note != nil && *d.Note == "")
	}
}

func mpTypedUpdate(d *MpTyped) auth.Ability[MpUser] {
	return func(context.Context, *MpUser) error { return auth.Allow(d.Meta.V["tier"] == "gold") }
}

func mpTypedDelete(d *MpTyped) auth.Ability[MpUser] {
	return func(context.Context, *MpUser) error { return auth.Allow(bytes.Equal(d.Payload, mpBlob)) }
}

func mpTypedSecret(d *MpTyped) auth.Ability[MpUser] {
	return func(context.Context, *MpUser) error { return auth.Allow(d.Secret.Value == "open sesame") }
}

// mpRun records what the actions ran for and what the callbacks of the
// Resource were given.
type mpRun struct {
	mu    sync.Mutex
	ran   [][]int64
	leaks []string
	seen  map[string][]*MpDoc
}

func (m *mpRun) leak(where string, record map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range record {
		if strings.HasPrefix(key, "__") {
			m.leaks = append(m.leaks, where+": "+key)
			return
		}
	}
}

func (m *mpRun) see(ability string, d *MpDoc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[string][]*MpDoc{}
	}
	m.seen[ability] = append(m.seen[ability], d)
}

func (m *mpRun) runs() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.ran)
}

func mpDocResource(slug string, policy asaka.Policy, run *mpRun) *asaka.Resource {
	touch := asaka.Action{
		Name:  "touch",
		Label: "Touch",
		Run: func(_ context.Context, ids []int64) (string, error) {
			run.mu.Lock()
			defer run.mu.Unlock()
			run.ran = append(run.ran, ids)
			return "touched", nil
		},
		Visible:   func(record map[string]any) bool { run.leak("Visible", record); return true },
		URLFunc:   func(record map[string]any) string { run.leak("URLFunc", record); return "" },
		Authorize: func(_ *web.Request, record map[string]any) bool { run.leak("Authorize", record); return true },
	}
	return &asaka.Resource{
		Slug:          slug,
		Model:         asaka.Model[MpDoc](),
		Label:         "Docs",
		SingularLabel: "Doc",
		SoftDeletes:   true,
		ReorderColumn: "sort_order",
		Columns:       []asaka.Column{asaka.TextColumn("title", "Title")},
		Fields:        []asaka.Field{asaka.TextInput("title", "Title").MakeRequired()},
		RowActions:    []asaka.Action{touch},
		BulkActions:   []asaka.Action{touch},
		Relations: []asaka.RelationTab{
			{Slug: "children", Label: "Children", Table: "mp_children", ForeignKey: "doc_id", CanCreate: true, CanUpdate: true, CanDelete: true,
				Columns: []asaka.Column{asaka.TextColumn("name", "Name")}, Fields: []asaka.Field{asaka.TextInput("name", "Name")}},
			{Slug: "tags", Label: "Tags", Type: "belongs_to_many", Table: "mp_children", PivotTable: "mp_pivot", ParentPivotKey: "doc_id", RelatedPivotKey: "child_id", CanAttach: true, CanDetach: true,
				Columns: []asaka.Column{asaka.TextColumn("name", "Name")}},
		},
		Policy: policy,
	}
}

func mpTypedResource(slug string, policy asaka.Policy) *asaka.Resource {
	return &asaka.Resource{
		Slug:    slug,
		Model:   asaka.Model[MpTyped](),
		Columns: []asaka.Column{asaka.TextColumn("label", "Label")},
		Fields:  []asaka.Field{asaka.TextInput("label", "Label")},
		Policy:  policy,
	}
}

type mpEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	panel  *asaka.Panel
	run    *mpRun
	driver string
}

func mpSetup(t *testing.T, mutate ...func(p *asaka.Panel)) *mpEnv {
	t.Helper()
	driver, dsn, dialect := mbDriver(t)
	mpSchema(t, driver, dsn)

	run := &mpRun{}
	p := asaka.New("Policy Admin", "/admin").WithDialect(dialect)
	p.Guard = func(*web.Request) *web.Response { return nil }
	once := func(name string) func(*MpDoc) auth.Ability[MpUser] {
		return func(d *MpDoc) auth.Ability[MpUser] {
			run.see(name, d)
			return func(context.Context, *MpUser) error { return nil }
		}
	}
	p.Register(
		mpDocResource("mp-docs", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{
			ViewAny: mpViewAny, View: mpView, Create: mpCreate, Update: mpUpdate, Delete: mpDelete,
		}), run),
		mpDocResource("mp-failing", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{Update: mpFailing, Delete: mpFailing}), run),
		mpDocResource("mp-guests", asaka.ModelPolicy(asaka.GuestAbilities[MpDoc, MpUser]{
			ViewAny: mpGuestViewAny, View: mpGuestView, Update: mpGuestUpdate,
		}), run),
		mpDocResource("mp-hidden", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{View: mpHide, Update: mpHide, Delete: mpHide}), run),
		mpDocResource("mp-once", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{View: once("view"), Update: once("update"), Delete: once("delete")}), run),
		mpDocResource("mp-plain", asaka.Policy{
			CanViewRecord:   func(_ *web.Request, record map[string]any) bool { return fmt.Sprint(record["title"]) != "hidden" },
			CanUpdateRecord: func(_ *web.Request, record map[string]any) bool { return fmt.Sprint(record["title"]) != "protected" },
		}, run),
		mpTypedResource("mp-typed", asaka.ModelPolicy(asaka.Abilities[MpTyped, MpUser]{View: mpTypedView, Update: mpTypedUpdate, Delete: mpTypedDelete})),
		mpTypedResource("mp-secret", asaka.ModelPolicy(asaka.Abilities[MpTyped, MpUser]{Update: mpTypedSecret})),
		&asaka.Resource{Slug: "mp-long", Model: asaka.Model[MpLong](), Columns: []asaka.Column{asaka.TextColumn("id", "Id")},
			Policy: asaka.ModelPolicy(asaka.Abilities[MpLong, MpUser]{Update: func(l *MpLong) auth.Ability[MpUser] {
				return func(context.Context, *MpUser) error { return auth.Allow(l.Long == "long") }
			}})},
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
	}, laraveltest.Env(map[string]string{"DATABASE_URL": dsn, "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	return &mpEnv{client: client, ctx: client.Context(), panel: p, run: run, driver: driver}
}

func mpSchema(t *testing.T, driver, dsn string) {
	t.Helper()
	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver, mysql.Driver, sqlite.Driver)
	if err != nil {
		t.Fatalf("open %s: %v", driver, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())

	idCol, ts, boolCol, jsonCol, blobCol := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ", "BOOLEAN", "JSONB", "BYTEA"
	switch driver {
	case "mysql":
		idCol, ts, jsonCol, blobCol = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)", "JSON", "BLOB"
	case "sqlite":
		idCol, ts, jsonCol, blobCol = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME", "TEXT", "BLOB"
	}
	tables := []string{"mp_docs", "mp_typed", "mp_long", "mp_clash", "mp_children", "mp_pivot", "activity_logs"}
	var drop []string
	for _, tbl := range tables {
		drop = append(drop, `DROP TABLE IF EXISTS `+tbl)
	}
	create := []string{
		fmt.Sprintf(`CREATE TABLE mp_docs (id %s, title VARCHAR(190) NOT NULL, owner_id BIGINT NOT NULL DEFAULT 0, locked %s NOT NULL DEFAULT FALSE, private %s NOT NULL DEFAULT FALSE, sort_order BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL, created_at %s NULL, updated_at %s NULL)`, idCol, boolCol, boolCol, ts, ts, ts),
		fmt.Sprintf(`CREATE TABLE mp_typed (id %s, label VARCHAR(190) NOT NULL DEFAULT '', meta %s NULL, payload %s NULL, due %s NULL, note TEXT NULL, secret TEXT NULL)`, idCol, jsonCol, blobCol, ts),
		fmt.Sprintf(`CREATE TABLE mp_long (id %s, a_column_with_a_name_of_sixty_characters_in_total_for_the_alias VARCHAR(190) NOT NULL DEFAULT '')`, idCol),
		fmt.Sprintf(`CREATE TABLE mp_clash (id %s, __ap1 VARCHAR(190) NOT NULL DEFAULT '')`, idCol),
		fmt.Sprintf(`CREATE TABLE mp_children (id %s, doc_id BIGINT NOT NULL DEFAULT 0, name VARCHAR(190) NOT NULL DEFAULT '', created_at %s NULL, updated_at %s NULL)`, idCol, ts, ts),
		`CREATE TABLE mp_pivot (doc_id BIGINT NOT NULL, child_id BIGINT NOT NULL)`,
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

func (e *mpEnv) seed(t *testing.T, d MpDoc) MpDoc {
	t.Helper()
	if err := model.Create(event.Muted(e.ctx), &d); err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	return d
}

func (e *mpEnv) doc(t *testing.T, id int64) MpDoc {
	t.Helper()
	d, err := model.Find[MpDoc](e.ctx, id)
	if err != nil {
		t.Fatalf("find doc %d: %v", id, err)
	}
	return d
}

// as sends requests as user (nil is a guest). An Inertia client reads the props.
func (e *mpEnv) as(user *MpUser) *laraveltest.Client {
	c := e.client.ActingAs(user).WithoutRedirects()
	return c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

type mpPage struct {
	Props struct {
		Records       []map[string]any          `json:"records"`
		Record        map[string]any            `json:"record"`
		RawRecordMeta json.RawMessage           `json:"record_meta"`
		RecordMeta    map[string]map[string]any `json:"-"`
		Meta          map[string]any            `json:"-"`
	} `json:"props"`
}

func mpDecode(t *testing.T, body string) mpPage {
	t.Helper()
	var p mpPage
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("decode page: %v\n%s", err, body)
	}
	if len(p.Props.RawRecordMeta) > 0 {
		_ = json.Unmarshal(p.Props.RawRecordMeta, &p.Props.RecordMeta)
		_ = json.Unmarshal(p.Props.RawRecordMeta, &p.Props.Meta)
	}
	return p
}

// noHiddenColumns fails when a record carries a column that the Resource does not show.
func noHiddenColumns(t *testing.T, where string, record map[string]any) {
	t.Helper()
	for key := range record {
		if key == "owner_id" || key == "locked" || key == "private" || strings.HasPrefix(key, "__") {
			t.Errorf("%s sends the hidden column %q to the browser: %v", where, key, record)
		}
	}
}

func mpID(id int64) string { return fmt.Sprint(id) }

// 1: the rows of a list get can_update and can_delete from the policy, which
// reads columns that the list does not show.
func TestModelPolicyDecidesEveryRowOfTheList(t *testing.T) {
	e := mpSetup(t)
	me := &MpUser{ID: 1, Editor: true}
	mine := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	theirs := e.seed(t, MpDoc{Title: "theirs", OwnerID: 2})
	locked := e.seed(t, MpDoc{Title: "locked", OwnerID: 1, Locked: true})

	page := mpDecode(t, e.as(me).Get("/admin/mp-docs").AssertOK().Body)
	want := map[int64][2]bool{mine.ID: {true, true}, theirs.ID: {false, false}, locked.ID: {false, true}}
	if len(page.Props.RecordMeta) != 3 {
		t.Fatalf("record_meta has %d rows, want 3", len(page.Props.RecordMeta))
	}
	for id, w := range want {
		meta := page.Props.RecordMeta[mpID(id)]
		if meta["can_update"] != w[0] || meta["can_delete"] != w[1] {
			t.Errorf("doc %d: can_update=%v can_delete=%v, want %v", id, meta["can_update"], meta["can_delete"], w)
		}
	}
	for _, rec := range page.Props.Records {
		noHiddenColumns(t, "the list", rec)
	}
}

// 2: show, edit, update, inline update, delete, restore and bulk delete refuse a record that the policy refuses.
func TestModelPolicyRefusesTheRecordsItDenies(t *testing.T) {
	e := mpSetup(t)
	me := &MpUser{ID: 1, Editor: true}
	mine := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	secret := e.seed(t, MpDoc{Title: "secret", OwnerID: 2, Private: true})
	locked := e.seed(t, MpDoc{Title: "locked", OwnerID: 1, Locked: true})
	base := "/admin/mp-docs/"
	as := e.as(me)

	as.Get(base + mpID(secret.ID)).AssertForbidden()
	as.Get(base + mpID(secret.ID) + "/edit").AssertForbidden()
	as.PutJSON(base+mpID(secret.ID), map[string]any{"title": "x"}).AssertForbidden()
	as.PutJSON(base+mpID(locked.ID), map[string]any{"title": "x"}).AssertForbidden()
	as.PatchJSON(base+mpID(locked.ID)+"/inline", map[string]any{"field": "title", "value": "x"}).AssertForbidden()
	as.DeleteJSON(base + mpID(secret.ID)).AssertForbidden()
	if e.doc(t, secret.ID).DeletedAt != nil || e.doc(t, locked.ID).Title != "locked" {
		t.Fatal("a refused request changed a record")
	}

	as.Get(base + mpID(mine.ID)).AssertOK()
	as.Get(base + mpID(mine.ID) + "/edit").AssertOK()
	as.PutJSON(base+mpID(mine.ID), map[string]any{"title": "renamed"}).AssertStatus(http.StatusSeeOther)
	if e.doc(t, mine.ID).Title != "renamed" {
		t.Fatal("an allowed update was not saved")
	}

	// Restore is an update: it needs Update on the record.
	now := time.Now()
	if err := model.Update(event.Muted(e.ctx), &locked, db.Values{"deleted_at": now}); err != nil {
		t.Fatal(err)
	}
	as.PostJSON(base+"_api/restore/"+mpID(locked.ID), nil).AssertForbidden()
	if e.doc(t, locked.ID).DeletedAt == nil {
		t.Fatal("a refused restore restored the record")
	}
	// A permanent delete is a delete: it needs Delete on the record.
	if err := model.Update(event.Muted(e.ctx), &secret, db.Values{"deleted_at": now}); err != nil {
		t.Fatal(err)
	}
	as.DeleteJSON(base + "_api/force-delete/" + mpID(secret.ID)).AssertForbidden()
	if _, err := model.Find[MpDoc](e.ctx, secret.ID); err != nil {
		t.Fatalf("a refused permanent delete removed the record: %v", err)
	}

	// A bulk delete with one refused row is refused as a whole, as it is for a Policy of functions.
	// (a refusal is a redirect with a result now, not a 403; v0.24)
	as.PostJSON(base+"bulk-delete", map[string]any{"ids": []int64{mine.ID, secret.ID}}).AssertStatus(http.StatusFound)
	if e.doc(t, mine.ID).DeletedAt != nil {
		t.Fatal("a bulk delete with a refused row deleted the allowed one")
	}
	as.PostJSON(base+"bulk-delete", map[string]any{"ids": []int64{mine.ID}}).AssertStatus(http.StatusFound)
	if e.doc(t, mine.ID).DeletedAt == nil {
		t.Fatal("an allowed bulk delete did not delete")
	}
}

// 3: ViewAny and Create refuse the whole Resource.
func TestModelPolicyViewAnyAndCreateGateTheResource(t *testing.T) {
	e := mpSetup(t)
	banned := &MpUser{ID: 1, Banned: true, Editor: true}
	reader := &MpUser{ID: 2}
	editor := &MpUser{ID: 3, Editor: true}
	e.seed(t, MpDoc{Title: "a", OwnerID: 1})

	e.as(banned).Get("/admin/mp-docs").AssertForbidden()
	e.as(reader).Get("/admin/mp-docs").AssertOK()

	e.as(reader).Get("/admin/mp-docs/create").AssertForbidden()
	e.as(reader).PostJSON("/admin/mp-docs", map[string]any{"title": "new"}).AssertForbidden()
	if n, _ := model.Query[MpDoc]().Count(e.ctx); n != 1 {
		t.Fatalf("a refused create stored a record: %d docs", n)
	}
	e.as(editor).Get("/admin/mp-docs/create").AssertOK()
	e.as(editor).PostJSON("/admin/mp-docs", map[string]any{"title": "new"}).AssertStatus(http.StatusFound)
	if n, _ := model.Query[MpDoc]().Count(e.ctx); n != 2 {
		t.Fatalf("an allowed create stored %d docs, want 2", n)
	}
}

// 4: the policy reads columns that no Column or Field shows, on every page that reads one record, and none of them reaches the browser.
func TestModelPolicyReadsHiddenColumnsAndDoesNotSendThem(t *testing.T) {
	e := mpSetup(t)
	me := &MpUser{ID: 1, Editor: true}
	mine := e.seed(t, MpDoc{Title: "mine", OwnerID: 1, Private: true})
	locked := e.seed(t, MpDoc{Title: "locked", OwnerID: 1, Locked: true})
	as := e.as(me)

	view := mpDecode(t, as.Get("/admin/mp-docs/"+mpID(mine.ID)).AssertOK().Body)
	noHiddenColumns(t, "the view page", view.Props.Record)
	if view.Props.Meta["can_update"] != true || view.Props.Meta["can_delete"] != true {
		t.Errorf("view page meta = %v, want can_update and can_delete", view.Props.Meta)
	}
	edit := mpDecode(t, as.Get("/admin/mp-docs/"+mpID(mine.ID)+"/edit").AssertOK().Body)
	noHiddenColumns(t, "the edit page", edit.Props.Record)
	if edit.Props.Meta["can_update"] != true {
		t.Errorf("edit page meta = %v, want can_update", edit.Props.Meta)
	}
	as.Get("/admin/mp-docs/" + mpID(locked.ID) + "/edit").AssertForbidden()

	// With a BeforeFill hook that returns a new map, the page still decides with all the columns.
	e2 := mpSetup(t, func(p *asaka.Panel) {
		p.Resources[0].Hooks.BeforeFill = func(_ context.Context, record map[string]any) map[string]any {
			return map[string]any{"id": record["id"], "title": record["title"]}
		}
	})
	own := e2.seed(t, MpDoc{Title: "own", OwnerID: 1})
	hooked := mpDecode(t, e2.as(me).Get("/admin/mp-docs/"+mpID(own.ID)+"/edit").AssertOK().Body)
	noHiddenColumns(t, "the edit page with BeforeFill", hooked.Props.Record)
	if hooked.Props.Meta["can_update"] != true {
		t.Errorf("edit page meta with BeforeFill = %v, want can_update", hooked.Props.Meta)
	}
}

// 5: a failing policy, a guest and a request with no authentication all deny.
func TestModelPolicyDeniesAnErrorAGuestAndAMissingLogin(t *testing.T) {
	e := mpSetup(t)
	me := &MpUser{ID: 1, Editor: true}
	d := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	path := "/admin/mp-failing/" + mpID(d.ID)

	// auth.Can returns an error that is not a denial: the row is denied and the error is logged.
	page := mpDecode(t, e.as(me).Get("/admin/mp-failing").AssertOK().Body)
	if m := page.Props.RecordMeta[mpID(d.ID)]; m["can_update"] != false || m["can_delete"] != false {
		t.Errorf("a failing policy allowed: %v", m)
	}
	e.as(me).PutJSON(path, map[string]any{"title": "x"}).AssertForbidden()
	e.as(me).DeleteJSON(path).AssertForbidden()
	if got := e.doc(t, d.ID); got.Title != "mine" || got.DeletedAt != nil {
		t.Fatalf("a failing policy let a write through: %+v", got)
	}

	// A guest is denied an Ability without running it.
	guest := e.as(nil)
	guest.Get("/admin/mp-docs").AssertForbidden()
	guest.PutJSON("/admin/mp-docs/"+mpID(d.ID), map[string]any{"title": "x"}).AssertForbidden()
	guest.DeleteJSON("/admin/mp-docs/" + mpID(d.ID)).AssertForbidden()

	// A request that has no authentication at all (a WithoutAuth panel) is denied, not a panic.
	bare := e.client.WithoutRedirects()
	bare.Get("/admin/mp-docs").AssertForbidden()
	bare.DeleteJSON("/admin/mp-docs/" + mpID(d.ID)).AssertForbidden()
}

// 5b: a GuestAbility decides for a guest itself, and a logged-in user is judged by it too.
func TestModelPolicyGuestAbilitiesDecideForGuests(t *testing.T) {
	e := mpSetup(t)
	me := &MpUser{ID: 1, Editor: true}
	g := e.seed(t, MpDoc{Title: "public", OwnerID: 1})
	private := e.seed(t, MpDoc{Title: "private", OwnerID: 1, Private: true})
	base := "/admin/mp-guests/"

	e.as(nil).Get(base[:len(base)-1]).AssertOK()
	e.as(nil).Get(base + mpID(g.ID)).AssertOK()
	e.as(nil).Get(base + mpID(private.ID)).AssertForbidden()
	e.as(nil).PutJSON(base+mpID(g.ID), map[string]any{"title": "x"}).AssertForbidden()
	if e.doc(t, g.ID).Title != "public" {
		t.Fatal("a guest changed a record")
	}
	e.as(me).PutJSON(base+mpID(g.ID), map[string]any{"title": "by owner"}).AssertStatus(http.StatusSeeOther)
	if e.doc(t, g.ID).Title != "by owner" {
		t.Fatal("the owner's update was not saved")
	}
}

// 6: a policy of another model, and a policy with no Model, stop the application at startup.
func TestModelPolicyNeedsTheModelOfItsResource(t *testing.T) {
	wrongType := mpDocResource("wrong", asaka.ModelPolicy(asaka.Abilities[MpOther, MpUser]{ViewAny: mpViewAny}), &mpRun{})
	noModel := &asaka.Resource{Slug: "bare", Table: "mp_docs", Policy: asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{ViewAny: mpViewAny})}
	fine := mpDocResource("fine", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{ViewAny: mpViewAny}), &mpRun{})
	wrongType.Table, fine.Table = "mp_docs", "mp_docs"

	build := func(res ...*asaka.Resource) *asaka.Panel {
		p := asaka.New("P", "/p").WithoutAuth()
		p.Resources = append(p.Resources, res...) // appended directly: Register would fill Table of a Model first
		return p
	}

	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(build(wrongType, noModel, fine))}})
	if err == nil {
		t.Fatal("Package accepted a ModelPolicy of another model and one with no Model")
	}
	for _, want := range []string{`resource "wrong"`, "MpOther", "MpDoc", `resource "bare"`, "Model"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if strings.Contains(err.Error(), `resource "fine"`) {
		t.Errorf("error %q names a resource that is fine", err)
	}

	for _, res := range []*asaka.Resource{wrongType, noModel} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), res.Slug) {
					t.Fatalf("Mount of %q panicked with %v, want a panic that names it", res.Slug, r)
				}
			}()
			build(res).Mount(routing.New())
		}()
	}
	build(fine).Mount(routing.New())
}

// 7: the roles of the panel still apply: a user with no role is refused although the policy allows.
func TestModelPolicyAndRBACBothHaveToAllow(t *testing.T) {
	e := mpSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
	})
	me := &MpUser{ID: 1, Editor: true}
	d := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	as := e.as(me).WithHeader("X-User", "1")

	// The policy allows all of this; the user has no role.
	as.Get("/admin/mp-docs").AssertForbidden()
	as.Get("/admin/mp-docs/create").AssertForbidden()
	as.Get("/admin/mp-docs/" + mpID(d.ID) + "/edit").AssertForbidden()
	as.PutJSON("/admin/mp-docs/"+mpID(d.ID), map[string]any{"title": "x"}).AssertForbidden()
	as.DeleteJSON("/admin/mp-docs/" + mpID(d.ID)).AssertForbidden()
	as.PostJSON("/admin/mp-docs/bulk-delete", map[string]any{"ids": []int64{d.ID}}).AssertForbidden()
	if got := e.doc(t, d.ID); got.Title != "mine" || got.DeletedAt != nil {
		t.Fatalf("RBAC let a write through: %+v", got)
	}
}

// mpCase is a Resource with record callbacks, a record that they allow and the
// records that they refuse to update and to view.
type mpCase struct {
	slug                         string
	ok, updateDenied, viewDenied int64
}

func (e *mpEnv) cases(t *testing.T) []mpCase {
	t.Helper()
	mine := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	theirs := e.seed(t, MpDoc{Title: "theirs", OwnerID: 2})
	secret := e.seed(t, MpDoc{Title: "secret", OwnerID: 2, Private: true})
	ok := e.seed(t, MpDoc{Title: "ok", OwnerID: 1})
	protected := e.seed(t, MpDoc{Title: "protected", OwnerID: 1})
	hidden := e.seed(t, MpDoc{Title: "hidden", OwnerID: 1})
	return []mpCase{
		{"mp-docs", mine.ID, theirs.ID, secret.ID},
		{"mp-plain", ok.ID, protected.ID, hidden.ID},
	}
}

// notRefused fails when the response is the refusal of the policy.
func notRefused(t *testing.T, what string, res *webtest.Response) {
	t.Helper()
	if res.Status == http.StatusForbidden || res.Status == http.StatusNotFound {
		t.Errorf("%s: an allowed record got %d", what, res.Status)
	}
}

// H1: a row or bulk action runs only when the policy lets the user update every selected record.
func TestActionsNeedTheUpdatePolicyOfEverySelectedRecord(t *testing.T) {
	e := mpSetup(t)
	as := e.as(&MpUser{ID: 1, Editor: true})
	for _, c := range e.cases(t) {
		path := "/admin/" + c.slug + "/actions/touch"
		before := e.run.runs()
		as.PostJSON(path, map[string]any{"ids": []int64{c.ok, c.updateDenied}}).AssertStatus(http.StatusFound)
		as.PostJSON(path, map[string]any{"ids": []int64{c.updateDenied}}).AssertStatus(http.StatusFound)
		if e.run.runs() != before {
			t.Fatalf("%s: an action ran for a record that the policy refuses", c.slug)
		}
		as.PostJSON(path, map[string]any{"ids": []int64{c.ok}})
		if e.run.runs() != before+1 {
			t.Fatalf("%s: the action did not run for an allowed record", c.slug)
		}
	}
}

// H2: a relation manager acts on its parent, so the parent's record policy applies.
func TestRelationManagersNeedThePolicyOfTheParent(t *testing.T) {
	e := mpSetup(t)
	as := e.as(&MpUser{ID: 1, Editor: true})
	for _, c := range e.cases(t) {
		base := "/admin/" + c.slug + "/"
		as.Get(base + fmt.Sprint(c.viewDenied) + "/related/children").AssertForbidden()
		denied := base + fmt.Sprint(c.updateDenied) + "/related/"
		as.PostJSON(denied+"children", map[string]any{"name": "x"}).AssertForbidden()
		as.PutJSON(denied+"children/1", map[string]any{"name": "x"}).AssertForbidden()
		as.DeleteJSON(denied + "children/1").AssertForbidden()
		as.PostJSON(denied+"tags/attach", map[string]any{"id": 1}).AssertForbidden()
		as.DeleteJSON(denied + "tags/detach/1").AssertForbidden()

		allowed := base + fmt.Sprint(c.ok) + "/related/"
		notRefused(t, c.slug+" list", as.Get(allowed+"children"))
		notRefused(t, c.slug+" create", as.PostJSON(allowed+"children", map[string]any{"name": "x"}))
		notRefused(t, c.slug+" destroy", as.DeleteJSON(allowed+"children/1"))
	}
}

// M1: reordering is an update of every record in the list.
func TestReorderNeedsTheUpdatePolicyOfEveryRecord(t *testing.T) {
	e := mpSetup(t)
	as := e.as(&MpUser{ID: 1, Editor: true})
	for _, c := range e.cases(t) {
		path := "/admin/" + c.slug + "/reorder"
		as.PostJSON(path, map[string]any{"ids": []int64{c.ok, c.updateDenied}}).AssertForbidden()
		notRefused(t, c.slug+" reorder", as.PostJSON(path, map[string]any{"ids": []int64{c.ok}}))
	}
}

// M2-M4, L1, L2: the policy sees the stored values, not the ones the list shows.
func TestModelPolicySeesTheStoredValues(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("JST", 9*3600)
	t.Cleanup(func() { time.Local = old })
	e := mpSetup(t)
	empty := ""
	due := mpDue
	d := MpTyped{Label: "x", Meta: db.NewJSON(map[string]string{"tier": "gold"}), Payload: mpBlob, Due: &due, Note: &empty,
		Secret: crypt.Encrypted[string]{Value: "open sesame"}}
	if err := model.Create(event.Muted(e.ctx), &d); err != nil {
		t.Fatal(err)
	}
	as := e.as(&MpUser{ID: 1})
	meta := func(slug string) map[string]any {
		return mpDecode(t, as.Get("/admin/"+slug).AssertOK().Body).Props.RecordMeta[mpID(d.ID)]
	}
	m := meta("mp-typed")
	if m["can_view"] != true {
		t.Errorf("a time and an empty string: can_view = %v, want true", m["can_view"])
	}
	if m["can_update"] != true {
		t.Errorf("a JSON column: can_update = %v, want true", m["can_update"])
	}
	if m["can_delete"] != true {
		t.Errorf("a bytes column: can_delete = %v, want true", m["can_delete"])
	}
	if got := meta("mp-secret")["can_update"]; got != true {
		t.Errorf("an encrypted column: can_update = %v, want true (the policy reads the plain text)", got)
	}
}

// M5: the meta of the edit page comes from the record as stored, not from what BeforeFill made of it.
func TestEditPageMetaIgnoresWhatBeforeFillChanged(t *testing.T) {
	e := mpSetup(t, func(p *asaka.Panel) {
		for _, res := range p.Resources {
			if res.Slug == "mp-plain" {
				res.Hooks.BeforeFill = func(_ context.Context, record map[string]any) map[string]any {
					record["title"] = "protected"
					return record
				}
			}
		}
	})
	d := e.seed(t, MpDoc{Title: "ok", OwnerID: 1})
	page := mpDecode(t, e.as(&MpUser{ID: 1}).Get("/admin/mp-plain/"+mpID(d.ID)+"/edit").AssertOK().Body)
	if page.Props.Record["title"] != "protected" {
		t.Fatalf("record = %v, want the hook's title", page.Props.Record)
	}
	if page.Props.Meta["can_update"] != true {
		t.Errorf("meta = %v, want can_update from the stored record", page.Props.Meta)
	}
}

// M6: auth.Can never sees a user of Asaka's own login.
func TestModelPolicyRefusesAsakasOwnAuth(t *testing.T) {
	p := asaka.New("P", "/p").WithAuth(asaka.AuthConfig{})
	res := mpDocResource("docs", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{ViewAny: mpViewAny}), &mpRun{})
	res.Table = "mp_docs"
	p.Resources = append(p.Resources, res)

	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "auth.Session") || !strings.Contains(err.Error(), `"docs"`) {
		t.Fatalf("Package returned %v, want an error that names the resource and auth.Session", err)
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "auth.Session") {
			t.Fatalf("Mount panicked with %v, want a panic about auth.Session", r)
		}
	}()
	p.Mount(routing.New())
}

// A column that looks like an alias of the panel is refused at startup.
func TestModelPolicyRefusesAColumnThatLooksLikeItsAlias(t *testing.T) {
	p := asaka.New("P", "/p").WithoutAuth()
	p.Resources = append(p.Resources, &asaka.Resource{Slug: "clash", Table: "mp_clash", Model: asaka.Model[MpClash](),
		Policy: asaka.ModelPolicy(asaka.Abilities[MpClash, MpUser]{ViewAny: func() auth.Ability[MpUser] { return nil }})})
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "__ap1") {
		t.Fatalf("Package returned %v, want an error that names the column", err)
	}
}

// M8: the model is built once for a row, whatever number of abilities ask.
func TestModelPolicyBuildsTheModelOncePerRow(t *testing.T) {
	e := mpSetup(t)
	e.seed(t, MpDoc{Title: "a", OwnerID: 1})
	e.as(&MpUser{ID: 1}).Get("/admin/mp-once").AssertOK()
	seen := e.run.seen
	if len(seen["view"]) != 1 || len(seen["update"]) != 1 || len(seen["delete"]) != 1 {
		t.Fatalf("abilities saw %d, %d, %d models, want 1 each", len(seen["view"]), len(seen["update"]), len(seen["delete"]))
	}
	if seen["view"][0] != seen["update"][0] || seen["update"][0] != seen["delete"][0] {
		t.Fatal("the three abilities got three different models for one row")
	}
}

// L3: a denial as not found answers 404 on the record's endpoints, and the list only says no.
func TestModelPolicyAnswersNotFoundWhenTheAbilityDoesNot(t *testing.T) {
	e := mpSetup(t)
	as := e.as(&MpUser{ID: 1})
	theirs := e.seed(t, MpDoc{Title: "theirs", OwnerID: 2})
	mine := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	path := "/admin/mp-hidden/" + mpID(theirs.ID)

	as.Get(path).AssertNotFound()
	as.Get(path + "/edit").AssertNotFound()
	as.PutJSON(path, map[string]any{"title": "x"}).AssertNotFound()
	as.DeleteJSON(path).AssertNotFound()
	// A hidden row is skipped as not found; the rows the user may delete are deleted.
	as.PostJSON("/admin/mp-hidden/bulk-delete", map[string]any{"ids": []int64{mine.ID, theirs.ID}}).AssertStatus(http.StatusFound)
	if e.doc(t, theirs.ID).DeletedAt != nil {
		t.Error("a bulk delete removed the row that the ability hides")
	}
	if e.doc(t, mine.ID).DeletedAt == nil {
		t.Error("a bulk delete did not remove the user's own row next to the hidden one")
	}
	as.PostJSON("/admin/mp-hidden/_api/restore/"+mpID(theirs.ID), nil).AssertNotFound()

	page := mpDecode(t, as.Get("/admin/mp-hidden").AssertOK().Body)
	if m := page.Props.RecordMeta[mpID(theirs.ID)]; m["can_update"] != false || m["can_delete"] != false {
		t.Errorf("list meta of a hidden row = %v", m)
	}
	as.Get("/admin/mp-hidden/" + mpID(mine.ID)).AssertOK()
}

// L4: a long column name is read, because the aliases are short.
func TestModelPolicyReadsAColumnWithALongName(t *testing.T) {
	e := mpSetup(t)
	l := MpLong{Long: "long"}
	if err := model.Create(event.Muted(e.ctx), &l); err != nil {
		t.Fatal(err)
	}
	page := mpDecode(t, e.as(&MpUser{ID: 1}).Get("/admin/mp-long").AssertOK().Body)
	if m := page.Props.RecordMeta[mpID(l.ID)]; m["can_update"] != true {
		t.Errorf("meta = %v, want can_update", m)
	}
}

// L5: callbacks of the Resource never see the columns that only the policy reads.
func TestCallbacksNeverSeeThePolicyColumns(t *testing.T) {
	e := mpSetup(t)
	as := e.as(&MpUser{ID: 1, Editor: true})
	for _, c := range e.cases(t) {
		as.Get("/admin/" + c.slug).AssertOK()
		as.Get("/admin/" + c.slug + "/" + mpID(c.ok)).AssertOK()
		as.Get("/admin/" + c.slug + "/" + mpID(c.ok) + "/edit").AssertOK()
		as.PostJSON("/admin/"+c.slug+"/actions/touch", map[string]any{"ids": []int64{c.ok}})
	}
	if len(e.run.leaks) > 0 {
		t.Fatalf("callbacks got policy columns: %v", e.run.leaks)
	}
}

// capturedLog collects what slog writes while the test runs.
func capturedLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// L8: a request with no authentication is denied by recovering a panic; a guest is denied without one.
func TestModelPolicyDeniesAMissingLoginByTheRecoveredPanic(t *testing.T) {
	e := mpSetup(t)
	buf := capturedLog(t)
	e.as(nil).Get("/admin/mp-docs").AssertForbidden()
	if strings.Contains(buf.String(), "panicked") {
		t.Fatalf("a guest went through the panic path: %s", buf)
	}
	e.client.WithoutRedirects().Get("/admin/mp-docs").AssertForbidden()
	if !strings.Contains(buf.String(), "panicked") {
		t.Fatalf("a request with no authentication was not denied by the recovered panic: %q", buf)
	}
}

// L8: an allowed restore restores.
func TestModelPolicyAllowsTheRestoreOfAnOwnRecord(t *testing.T) {
	e := mpSetup(t)
	d := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	if err := model.Update(event.Muted(e.ctx), &d, db.Values{"deleted_at": time.Now()}); err != nil {
		t.Fatal(err)
	}
	e.as(&MpUser{ID: 1}).PostJSON("/admin/mp-docs/_api/restore/"+mpID(d.ID), nil).AssertStatus(http.StatusFound)
	if e.doc(t, d.ID).DeletedAt != nil {
		t.Fatal("an allowed restore did not restore")
	}
}

// L8: with roles that allow, the policy still decides record by record (PostgreSQL: the roles tables use jsonb).
func TestModelPolicyStillDecidesWhenTheRolesAllow(t *testing.T) {
	e := mpSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
	})
	if e.driver != "postgres" {
		t.Skip("the roles tables are PostgreSQL-only")
	}
	id, err := asaka.EnsureRole(e.ctx, "mp-editor", "mp-editor", asaka.RolePermissions{"mp-docs": {"view": true, "create": true, "update": true, "delete": true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := asaka.AssignRole(e.ctx, "mp-rbac-1", id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.From(e.ctx).ExecContext(e.ctx, `DELETE FROM "asaka_user_roles" WHERE "role_id" = $1`, id)
		_, _ = db.From(e.ctx).ExecContext(e.ctx, `DELETE FROM "asaka_roles" WHERE "id" = $1`, id)
	})
	mine := e.seed(t, MpDoc{Title: "mine", OwnerID: 1})
	theirs := e.seed(t, MpDoc{Title: "theirs", OwnerID: 2})
	as := e.as(&MpUser{ID: 1, Editor: true}).WithHeader("X-User", "mp-rbac-1")

	as.Get("/admin/mp-docs").AssertOK()
	as.PutJSON("/admin/mp-docs/"+mpID(mine.ID), map[string]any{"title": "renamed"}).AssertStatus(http.StatusSeeOther)
	as.PutJSON("/admin/mp-docs/"+mpID(theirs.ID), map[string]any{"title": "x"}).AssertForbidden()
	// The policy would allow user 2 on its own record; the roles do not.
	e.as(&MpUser{ID: 2, Editor: true}).WithHeader("X-User", "mp-rbac-2").PutJSON("/admin/mp-docs/"+mpID(theirs.ID), map[string]any{"title": "x"}).AssertForbidden()
}

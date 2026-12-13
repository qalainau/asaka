package asaka_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// v0.27 A: Replicate opens the create form filled from a row. The tests run on
// the table path (v27-raw*) and on the Model path (v27-model*), over rs_docs.

type v27Calls struct {
	mu          sync.Mutex
	createKeys  [][]string
	relationsOf [][2]any
}

func (c *v27Calls) created(d map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	c.createKeys = append(c.createKeys, keys)
}

func v27Hide(r *web.Request) bool  { return r.Header.Get("X-Hide") == "" }
func v27Never(r *web.Request) bool { return false }

// v27Copies copies the children of a doc to its replica, and fails after the
// first one when failAfter is set.
func v27Copies(calls *v27Calls, failAfter bool) func(ctx context.Context, from, to any) error {
	return func(ctx context.Context, from, to any) error {
		calls.mu.Lock()
		calls.relationsOf = append(calls.relationsOf, [2]any{from, to})
		calls.mu.Unlock()
		kids, err := model.Query[RsChild]().Where("doc_id", "=", from).Get(ctx)
		if err != nil {
			return err
		}
		for _, k := range kids {
			c := RsChild{DocID: to.(int64), Name: k.Name, TenantID: k.TenantID}
			if err := model.Create(ctx, &c); err != nil {
				return err
			}
			if failAfter {
				return errors.New("lines could not be copied")
			}
		}
		return nil
	}
}

func v27DocFields(unique bool) []asaka.Field {
	title := asaka.TextInput("title", "Title").MakeRequired()
	if unique {
		title = title.MakeUnique()
	}
	return []asaka.Field{
		title,
		asaka.NumberInput("amount", "Amount").VisibleFor(v27Hide),
		asaka.NumberInput("owner_id", "Owner"),
		asaka.NumberInput("sort_order", "Order").EditableFor(v27Never),
		asaka.BelongsToSelect("group_id", "Group", "rs_groups", "name"),
	}
}

func v27DocColumns() []asaka.Column {
	return []asaka.Column{
		asaka.TextColumn("title", "Title").MakeSearchable(),
		asaka.TextColumn("amount", "Amount").VisibleFor(v27Hide),
	}
}

type v27Kind struct {
	slug      string
	model     bool
	noCreate  bool
	unique    bool
	failAfter bool
	plain     bool
}

func v27Resource(k v27Kind, calls *v27Calls) *asaka.Resource {
	res := &asaka.Resource{
		Slug: k.slug, Label: "Docs", SingularLabel: "Doc", SoftDeletes: true,
		Columns: v27DocColumns(),
		Fields:  v27DocFields(k.unique),
		Hooks: asaka.ResourceHooks{
			BeforeCreate: func(_ context.Context, d map[string]any) (map[string]any, error) {
				calls.created(d)
				return d, nil
			},
		},
	}
	if !k.plain {
		res.Replicate = &asaka.Replication{
			Exclude: []string{"group_id"},
			Mutate: func(_ context.Context, v map[string]any) {
				v["title"] = fmt.Sprint(v["title"]) + " (copy)"
			},
			Relations: v27Copies(calls, k.failAfter),
		}
	}
	if k.model {
		res.Model = asaka.Model[RsDoc]()
		ab := asaka.Abilities[RsDoc, RsUser]{
			Scope: rsOwned,
			View: func(d *RsDoc) auth.Ability[RsUser] {
				return func(context.Context, *RsUser) error { return auth.Allow(d.Title != "noview") }
			},
		}
		if k.noCreate {
			ab.Create = func() auth.Ability[RsUser] {
				return func(context.Context, *RsUser) error { return auth.Allow(false) }
			}
		}
		res.Policy = asaka.ModelPolicy(ab)
	} else {
		res.Table = "rs_docs"
		res.Policy = asaka.Policy{
			CanViewRecord: func(_ *web.Request, rec map[string]any) bool { return rec["title"] != "noview" },
		}
		if k.noCreate {
			res.Policy.CanCreate = func(*web.Request) bool { return false }
		}
	}
	return res
}

var v27Kinds = []v27Kind{
	{slug: "v27-model", model: true},
	{slug: "v27-raw"},
	{slug: "v27-model-nocreate", model: true, noCreate: true},
	{slug: "v27-raw-nocreate", noCreate: true},
	{slug: "v27-model-unique", model: true, unique: true},
	{slug: "v27-raw-unique", unique: true},
	{slug: "v27-model-fail", model: true, failAfter: true},
	{slug: "v27-raw-fail", failAfter: true},
	{slug: "v27-model-plain", model: true, plain: true},
}

func v27Create(t *testing.T, e *rsEnv) {
	t.Helper()
	ts := "TIMESTAMPTZ"
	idCol := "BIGSERIAL PRIMARY KEY"
	switch e.driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	q := fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(190) NOT NULL, record_id BIGINT NULL, action VARCHAR(190) NOT NULL, summary TEXT NOT NULL, changes TEXT NULL, created_at %s NULL)`, idCol, ts)
	if _, err := db.From(e.ctx).ExecContext(e.ctx, q); err != nil {
		t.Fatalf("activity_logs: %v", err)
	}
}

func v27Setup(t *testing.T, extra ...*asaka.Resource) (*rsEnv, *v27Calls) {
	t.Helper()
	calls := &v27Calls{}
	e := rsSetup(t, func(p *asaka.Panel) {
		p.EnableActivityLog = true
		for _, k := range v27Kinds {
			p.Register(v27Resource(k, calls))
		}
		p.Register(extra...)
	})
	v27Create(t, e)
	return e, calls
}

// v27As is a request of user 1 in tenant 1.
func v27As(e *rsEnv, hide bool) *laraveltest.Client {
	c := e.as(&RsUser{ID: 1}).WithHeader("X-Tenant", "1")
	if hide {
		c = c.WithHeader("X-Hide", "1")
	}
	return c
}

func v27Seed(t *testing.T, e *rsEnv) (src, other, noview, tenant2 RsDoc) {
	t.Helper()
	g := e.seedGroup(t, RsGroup{Name: "g", OwnerID: 1})
	src = e.seed(t, RsDoc{Title: "Widget", OwnerID: 1, Amount: 250, SortOrder: 7, TenantID: 1, GroupID: &g.ID})
	other = e.seed(t, RsDoc{Title: "Others", OwnerID: 2, Amount: 1, TenantID: 1})
	noview = e.seed(t, RsDoc{Title: "noview", OwnerID: 1, Amount: 1, TenantID: 1})
	tenant2 = e.seed(t, RsDoc{Title: "Elsewhere", OwnerID: 1, Amount: 1, TenantID: 2})
	e.seedChild(t, RsChild{DocID: src.ID, Name: "line one", TenantID: 1})
	e.seedChild(t, RsChild{DocID: src.ID, Name: "line two", TenantID: 1})
	return
}

// 1: the create page is filled with what the user may see and edit, Exclude and Mutate applied.
func TestReplicateFillsTheCreatePage(t *testing.T) {
	e, _ := v27Setup(t)
	src, _, _, _ := v27Seed(t, e)
	for _, slug := range []string{"v27-model", "v27-raw"} {
		t.Run(slug, func(t *testing.T) {
			res := v27As(e, false).Get(fmt.Sprintf("/admin/%s/create?replicate=%d", slug, src.ID)).AssertOK()
			props := rsPage(t, res)
			vals, _ := props["initial_values"].(map[string]any)
			if vals["title"] != "Widget (copy)" {
				t.Errorf("title = %v, want Mutate applied", vals["title"])
			}
			if vals["amount"] != float64(250) || vals["owner_id"] != float64(1) {
				t.Errorf("values = %v, want amount 250 and owner 1", vals)
			}
			for _, name := range []string{"sort_order", "group_id", "id", "tenant_id", "created_at", "updated_at", "deleted_at"} {
				if _, ok := vals[name]; ok {
					t.Errorf("%s is prefilled (%v): not editable, excluded, key, tenant or timestamp", name, vals[name])
				}
			}
			of, _ := props["replicate_of"].(map[string]any)
			if fmt.Sprint(of["key"]) != fmt.Sprint(src.ID) {
				t.Errorf("replicate_of = %v", of)
			}

			// A hidden field is not copied.
			hidden := rsPage(t, v27As(e, true).Get(fmt.Sprintf("/admin/%s/create?replicate=%d", slug, src.ID)).AssertOK())
			if hv, _ := hidden["initial_values"].(map[string]any); hv["amount"] != nil || hv["title"] != "Widget (copy)" {
				t.Errorf("hidden amount: values = %v", hv)
			}
			if strings.Contains(res.Body, "line one") {
				t.Error("the lines are not part of the form")
			}

			// A plain create page has no values.
			plain := rsPage(t, v27As(e, false).Get("/admin/"+slug+"/create").AssertOK())
			if _, ok := plain["initial_values"]; ok && plain["initial_values"] != nil {
				t.Errorf("a plain create page has initial_values %v", plain["initial_values"])
			}
		})
	}
}

// 2: the action stands on the rows and the record pages for a user who may create and read.
func TestReplicateActionShowsOnRowsAndRecordPages(t *testing.T) {
	e, _ := v27Setup(t)
	src, _, noview, _ := v27Seed(t, e)
	for _, slug := range []string{"v27-model", "v27-raw", "v27-model-nocreate", "v27-raw-nocreate"} {
		t.Run(slug, func(t *testing.T) {
			canCreate := !strings.HasSuffix(slug, "nocreate")
			meta := func(m any, id int64) map[string]any {
				all, _ := m.(map[string]any)
				row, _ := all[fmt.Sprint(id)].(map[string]any)
				acts, _ := row["actions"].(map[string]any)
				rep, _ := acts["replicate"].(map[string]any)
				return rep
			}
			props := rsPage(t, v27As(e, false).Get("/admin/"+slug).AssertOK())
			rep := meta(props["record_meta"], src.ID)
			if rep["visible"] != canCreate {
				t.Errorf("row action visible = %v, want %v", rep["visible"], canCreate)
			}
			if canCreate {
				want := fmt.Sprintf("/admin/%s/create?replicate=%d", slug, src.ID)
				if rep["url"] != want {
					t.Errorf("url = %v, want %s", rep["url"], want)
				}
				if v := meta(props["record_meta"], noview.ID); v["visible"] != false {
					t.Errorf("a row that View refuses has the action: %v", v)
				}
			}
			names := []string{}
			schema, _ := props["schema"].(map[string]any)
			ra, _ := schema["row_actions"].([]any)
			for _, a := range ra {
				names = append(names, a.(map[string]any)["name"].(string))
			}
			if strings.Join(names, ",") != "replicate" {
				t.Errorf("row_actions = %v, want one replicate action added at the end", names)
			}

			edit := rsPage(t, v27As(e, false).Get(fmt.Sprintf("/admin/%s/%d/edit", slug, src.ID)).AssertOK())
			rm, _ := edit["record_meta"].(map[string]any)
			acts, _ := rm["actions"].(map[string]any)
			er, _ := acts["replicate"].(map[string]any)
			if er["visible"] != canCreate {
				t.Errorf("record page action visible = %v, want %v", er["visible"], canCreate)
			}
		})
	}
}

// 3: the create page asks again: who may create, and which source may be read.
func TestReplicateCreatePageChecksPermissionAndSource(t *testing.T) {
	e, _ := v27Setup(t)
	src, other, noview, tenant2 := v27Seed(t, e)
	get := func(slug string, id any, hide bool) int {
		return v27As(e, hide).Get(fmt.Sprintf("/admin/%s/create?replicate=%v", slug, id)).Status
	}
	for _, slug := range []string{"v27-model-nocreate", "v27-raw-nocreate"} {
		if s := get(slug, src.ID, false); s != http.StatusForbidden {
			t.Errorf("%s: no create = %d, want 403", slug, s)
		}
	}
	for _, slug := range []string{"v27-model", "v27-raw"} {
		if s := get(slug, src.ID, false); s != http.StatusOK {
			t.Errorf("%s: readable source = %d, want 200", slug, s)
		}
		if s := get(slug, tenant2.ID, false); s != http.StatusNotFound {
			t.Errorf("%s: another tenant's row = %d, want 404", slug, s)
		}
		if s := get(slug, noview.ID, false); s != http.StatusForbidden {
			t.Errorf("%s: a row that View refuses = %d, want 403", slug, s)
		}
		if s := get(slug, 999999, false); s != http.StatusNotFound {
			t.Errorf("%s: a missing row = %d, want 404", slug, s)
		}
		if s := get(slug, "abc", false); s != http.StatusNotFound {
			t.Errorf("%s: a bad key = %d, want 404", slug, s)
		}
	}
	if s := get("v27-model", other.ID, false); s != http.StatusNotFound {
		t.Errorf("a row outside the Scope = %d, want 404", s)
	}
	if s := get("v27-model-plain", src.ID, false); s != http.StatusNotFound {
		t.Errorf("a Resource without Replicate = %d, want 404", s)
	}
}

func v27Count(t *testing.T, e *rsEnv, table string) int { return e.count(t, table) }

// 4: the save is the ordinary create, with the source re-checked; the lines are copied in its transaction.
func TestReplicateSaveCopiesTheRelationsAndLogsTheSource(t *testing.T) {
	e, calls := v27Setup(t)
	src, _, _, _ := v27Seed(t, e)
	for _, slug := range []string{"v27-model", "v27-raw"} {
		t.Run(slug, func(t *testing.T) {
			docs, kids := v27Count(t, e, "rs_docs"), v27Count(t, e, "rs_children")
			res := v27As(e, false).PostJSON("/admin/"+slug, map[string]any{
				"title": "Widget (copy)", "amount": 250, "owner_id": 1, "_replicate_of": src.ID,
			})
			rsStatus(t, "replicate", res, http.StatusFound)
			if got := v27Count(t, e, "rs_docs"); got != docs+1 {
				t.Fatalf("docs = %d, want %d", got, docs+1)
			}
			if got := v27Count(t, e, "rs_children"); got != kids+2 {
				t.Errorf("children = %d, want %d (both lines copied)", got, kids+2)
			}
			var newID int64
			if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT MAX(id) FROM rs_docs`).Scan(&newID); err != nil {
				t.Fatal(err)
			}
			if d := e.doc(t, newID); d.TenantID != 1 || d.Title != "Widget (copy)" {
				t.Errorf("the new doc = %+v", d)
			}
			var summary string
			q := fmt.Sprintf(`SELECT summary FROM activity_logs WHERE resource_slug = '%s' AND action = 'created' ORDER BY id DESC LIMIT 1`, slug)
			if err := db.From(e.ctx).QueryRowContext(e.ctx, q).Scan(&summary); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(summary, fmt.Sprintf("Replicated from #%d", src.ID)) {
				t.Errorf("activity = %q, want the source named", summary)
			}
			calls.mu.Lock()
			defer calls.mu.Unlock()
			if len(calls.relationsOf) == 0 {
				t.Fatal("Relations did not run")
			}
			last := calls.relationsOf[len(calls.relationsOf)-1]
			if last[0] != src.ID || last[1] != newID {
				t.Errorf("Relations(%v, %v), want (%d, %d)", last[0], last[1], src.ID, newID)
			}
			for _, keys := range calls.createKeys {
				for _, k := range keys {
					if strings.HasPrefix(k, "_") {
						t.Errorf("BeforeCreate saw %q", k)
					}
				}
			}
		})
	}
}

// 5: an error of Relations saves nothing, not the row and not the lines already copied.
func TestReplicateRelationsErrorRollsEverythingBack(t *testing.T) {
	e, _ := v27Setup(t)
	src, _, _, _ := v27Seed(t, e)
	for _, slug := range []string{"v27-model-fail", "v27-raw-fail"} {
		t.Run(slug, func(t *testing.T) {
			docs, kids := v27Count(t, e, "rs_docs"), v27Count(t, e, "rs_children")
			res := v27As(e, false).PostJSON("/admin/"+slug, map[string]any{
				"title": "Copy", "amount": 1, "owner_id": 1, "_replicate_of": src.ID,
			})
			rsStatus(t, "replicate with a failing Relations", res, http.StatusUnprocessableEntity)
			if !strings.Contains(res.Body, "lines could not be copied") {
				t.Errorf("the error is not shown: %s", res.Body)
			}
			if got := v27Count(t, e, "rs_docs"); got != docs {
				t.Errorf("docs = %d, want %d: the row of a failed copy stays", got, docs)
			}
			if got := v27Count(t, e, "rs_children"); got != kids {
				t.Errorf("children = %d, want %d: a copied line stays", got, kids)
			}
		})
	}
}

// 6: the save reads the source again; an unreadable one creates nothing.
func TestReplicateSaveRechecksTheSource(t *testing.T) {
	e, _ := v27Setup(t)
	_, other, noview, tenant2 := v27Seed(t, e)
	post := func(slug string, id any) int {
		return v27As(e, false).PostJSON("/admin/"+slug, map[string]any{"title": "x", "amount": 1, "owner_id": 1, "_replicate_of": id}).Status
	}
	docs := v27Count(t, e, "rs_docs")
	for _, c := range []struct {
		slug string
		id   any
		why  string
		want int
	}{
		{"v27-model", other.ID, "outside the Scope", http.StatusForbidden},
		{"v27-model", noview.ID, "View refuses", http.StatusForbidden},
		{"v27-model", tenant2.ID, "another tenant", http.StatusForbidden},
		{"v27-model", 999999, "missing", http.StatusForbidden},
		{"v27-raw", noview.ID, "CanViewRecord refuses", http.StatusForbidden},
		{"v27-raw", tenant2.ID, "another tenant", http.StatusForbidden},
		{"v27-model-plain", other.ID, "no Replicate", http.StatusUnprocessableEntity},
	} {
		if s := post(c.slug, c.id); s != c.want {
			t.Errorf("%s with a source %s = %d, want %d", c.slug, c.why, s, c.want)
		}
	}
	if got := v27Count(t, e, "rs_docs"); got != docs {
		t.Errorf("docs = %d, want %d: a refused copy created a row", got, docs)
	}
}

// 7: a unique field collides until the user changes it; nothing invents a value.
func TestReplicateKeepsTheUniqueCheck(t *testing.T) {
	e, _ := v27Setup(t)
	src, _, _, _ := v27Seed(t, e)
	for _, slug := range []string{"v27-model-unique", "v27-raw-unique"} {
		t.Run(slug, func(t *testing.T) {
			docs := v27Count(t, e, "rs_docs")
			res := v27As(e, false).PostJSON("/admin/"+slug, map[string]any{"title": "Widget", "amount": 250, "owner_id": 1, "_replicate_of": src.ID})
			rsStatus(t, "same title", res, http.StatusUnprocessableEntity)
			if !strings.Contains(res.Body, `"title"`) {
				t.Errorf("the collision is not on the title: %s", res.Body)
			}
			if got := v27Count(t, e, "rs_docs"); got != docs {
				t.Errorf("docs = %d, want %d", got, docs)
			}
			rsStatus(t, "new title", v27As(e, false).PostJSON("/admin/"+slug, map[string]any{"title": "Widget " + slug, "amount": 250, "owner_id": 1, "_replicate_of": src.ID}), http.StatusFound)
		})
	}
}

// 8: ReplicateAction puts the action where the Resource wants it; Replicate alone adds one at the end.
func TestReplicateActionPositionAndStartupErrors(t *testing.T) {
	calls := &v27Calls{}
	placed := v27Resource(v27Kind{slug: "v27-placed", model: true}, calls)
	placed.RowActions = []asaka.Action{
		asaka.ReplicateAction(),
		asaka.NewAction("open", "Open").WithURL("/somewhere"),
	}
	e, _ := v27Setup(t, placed)
	src, _, _, _ := v27Seed(t, e)
	props := rsPage(t, v27As(e, false).Get("/admin/v27-placed").AssertOK())
	schema, _ := props["schema"].(map[string]any)
	var names []string
	ra, _ := schema["row_actions"].([]any)
	for _, a := range ra {
		names = append(names, a.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "replicate,open" {
		t.Errorf("row_actions = %v, want replicate first and no second one", names)
	}
	page := rsPage(t, v27As(e, false).Get(fmt.Sprintf("/admin/v27-placed/create?replicate=%d", src.ID)).AssertOK())
	if page["replicate_of"] == nil {
		t.Error("the create page does not say what it copies")
	}
}

// 9: the Authorize and Visible of ReplicateAction bind the link and the save, not only the button.
func TestReplicateActionAuthorizeAndVisibleBindTheEntryPoints(t *testing.T) {
	calls := &v27Calls{}
	var seen []map[string]any
	var smu sync.Mutex
	mk := func(slug string, model bool) *asaka.Resource {
		res := v27Resource(v27Kind{slug: slug, model: model}, calls)
		res.RowActions = []asaka.Action{
			asaka.ReplicateAction().
				WithAuthorize(func(r *web.Request, _ map[string]any) bool { return r.Header.Get("X-NoCopy") == "" }).
				WithVisible(func(rec map[string]any) bool {
					smu.Lock()
					seen = append(seen, rec)
					smu.Unlock()
					return rec["title"] != "Locked"
				}),
		}
		return res
	}
	e, _ := v27Setup(t, mk("v27-act-raw", false), mk("v27-act-model", true))
	src, _, _, _ := v27Seed(t, e)
	locked := e.seed(t, RsDoc{Title: "Locked", OwnerID: 1, Amount: 1, TenantID: 1})
	for _, slug := range []string{"v27-act-raw", "v27-act-model"} {
		t.Run(slug, func(t *testing.T) {
			docs := v27Count(t, e, "rs_docs")
			relations := len(calls.relationsOf)
			body := func(id any) map[string]any {
				return map[string]any{"title": "c " + slug, "amount": 1, "owner_id": 1, "_replicate_of": id}
			}
			rsStatus(t, "page: Authorize false", v27As(e, false).WithHeader("X-NoCopy", "1").Get(fmt.Sprintf("/admin/%s/create?replicate=%d", slug, src.ID)), http.StatusForbidden)
			rsStatus(t, "page: Visible false", v27As(e, false).Get(fmt.Sprintf("/admin/%s/create?replicate=%d", slug, locked.ID)), http.StatusForbidden)
			rsStatus(t, "save: Authorize false", v27As(e, false).WithHeader("X-NoCopy", "1").PostJSON("/admin/"+slug, body(src.ID)), http.StatusForbidden)
			rsStatus(t, "save: Visible false", v27As(e, false).PostJSON("/admin/"+slug, body(locked.ID)), http.StatusForbidden)
			if got := v27Count(t, e, "rs_docs"); got != docs {
				t.Errorf("docs = %d, want %d: a refused copy created a row", got, docs)
			}
			if len(calls.relationsOf) != relations {
				t.Errorf("Relations ran for a refused copy")
			}
			rsStatus(t, "page: allowed", v27As(e, false).Get(fmt.Sprintf("/admin/%s/create?replicate=%d", slug, src.ID)), http.StatusOK)
			rsStatus(t, "save: allowed", v27As(e, false).PostJSON("/admin/"+slug, body(src.ID)), http.StatusFound)
		})
	}
	smu.Lock()
	defer smu.Unlock()
	for _, rec := range seen {
		for k := range rec {
			if strings.HasPrefix(k, "__") {
				t.Errorf("Visible got the policy column %q", k)
			}
		}
	}
}

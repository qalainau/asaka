package asaka_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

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
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
	"go.laravel.com/workflow"
	"go.laravel.com/workflowtest"
)

// WfItem is the record that testApproval decides on.
type WfItem struct {
	ID        int64
	Title     string
	Status    string
	TenantID  int64
	DeletedAt *time.Time
}

func (WfItem) TableName() string { return "wf_items" }

func wfDecision(id int64) workflow.Token[string] {
	return workflow.Token[string](fmt.Sprintf("items.%d.decision", id))
}

// testApproval waits for a decision and, once approved, marks the row.
type testApproval struct {
	ItemID int64 `json:"item_id"`
}

func (a testApproval) Handle(run *workflow.Run) error {
	decision, err := run.WaitFor(wfDecision(a.ItemID))
	if err != nil {
		return err
	}
	if decision == "approved" {
		return run.Do("mark approved", a.markApproved)
	}
	return nil
}

func (a testApproval) markApproved(ctx context.Context) error {
	_, err := db.Table("wf_items").WhereEq("id", a.ItemID).Update(ctx, db.Values{"status": "approved"})
	return err
}

// testSleepyApproval sleeps before it waits, so a token that it claimed at the
// start is owned by a run that is not waiting for it yet.
type testSleepyApproval struct {
	ItemID int64 `json:"item_id"`
}

func (a testSleepyApproval) Handle(run *workflow.Run) error {
	if err := run.Sleep(time.Hour); err != nil {
		return err
	}
	_, err := run.WaitFor(wfDecision(a.ItemID))
	return err
}

type wfEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	driver string
}

func wfApproveAction() asaka.Action {
	return asaka.ResumeAction("approve", "Approve", func(rec map[string]any) workflow.Token[string] {
		return wfDecision(asaka.RecordInt(rec, "id"))
	}, "approved").WithTone("emerald").WithConfirm("Approve this record?")
}

func wfResource() *asaka.Resource {
	return &asaka.Resource{
		Slug:          "wf-items",
		Model:         asaka.Model[WfItem](),
		Label:         "Items",
		SingularLabel: "Item",
		SoftDeletes:   true,
		HasViewPage:   true,
		Columns:       []asaka.Column{asaka.TextColumn("title", "Title"), asaka.TextColumn("status", "Status")},
		Fields:        []asaka.Field{asaka.TextInput("title", "Title").MakeRequired(), asaka.TextInput("status", "Status")},
		RowActions: []asaka.Action{
			wfApproveAction().WithAuthorize(func(_ *web.Request, record map[string]any) bool {
				return fmt.Sprint(record["title"]) != "no-authorize"
			}),
		},
		Policy: asaka.Policy{
			CanUpdateRecord: func(_ *web.Request, record map[string]any) bool { return fmt.Sprint(record["title"]) != "protected" },
		},
	}
}

func wfSetup(t *testing.T, mutate ...func(p *asaka.Panel)) *wfEnv {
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
	drop := []string{`DROP TABLE IF EXISTS wf_items`, `DROP TABLE IF EXISTS activity_logs`}
	create := []string{
		fmt.Sprintf(`CREATE TABLE wf_items (id %s, title VARCHAR(190) NOT NULL, status VARCHAR(40) NOT NULL DEFAULT '', tenant_id BIGINT NOT NULL DEFAULT 0, deleted_at %s NULL)`, idCol, ts),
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

	p := asaka.New("Workflow Admin", "/admin").WithDialect(dialect)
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
	p.Register(wfResource())
	for _, m := range mutate {
		m(p)
	}

	client := laraveltest.New(t, laravel.Options{
		Drivers:   []db.Driver{postgres.Driver, mysql.Driver, sqlite.Driver},
		Workflows: []any{testApproval{}, testSleepyApproval{}},
		Routes:    laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}, laraveltest.Env(map[string]string{
		"DATABASE_URL":     dsn,
		"APP_KEY":          "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		"WORKFLOW_STORE":   "memory",
		"QUEUE_CONNECTION": "sync",
	}))
	return &wfEnv{client: client, ctx: client.Context(), driver: driver}
}

func (e *wfEnv) http(tenant string) *webtest.Client {
	c := e.client.Client.WithoutRedirects()
	if tenant != "" {
		c = c.WithHeader("X-Tenant", tenant)
	}
	return c
}

func (e *wfEnv) page(tenant string) *webtest.Client {
	return e.http(tenant).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

func (e *wfEnv) seed(t *testing.T, title string) WfItem {
	t.Helper()
	item := WfItem{Title: title, TenantID: 1}
	if err := model.Create(event.Muted(e.ctx), &item); err != nil {
		t.Fatalf("seed item: %v", err)
	}
	return item
}

func (e *wfEnv) item(t *testing.T, id int64) WfItem {
	t.Helper()
	item, err := model.Find[WfItem](e.ctx, id)
	if err != nil {
		t.Fatalf("find item %d: %v", id, err)
	}
	return item
}

// press posts the action's request for ids, as ActionModal does.
func (e *wfEnv) press(tenant string, ids ...int64) *webtest.Response {
	return e.http(tenant).PostJSON("/admin/wf-items/actions/approve", map[string]any{"ids": ids})
}

func (e *wfEnv) flash(t *testing.T, id int64) string {
	t.Helper()
	return e.page("1").Get(fmt.Sprintf("/admin/wf-items/%d/edit", id)).AssertOK().Prop[string]("flash")
}

func (e *wfEnv) activity(t *testing.T) []activityRow {
	t.Helper()
	rows, err := db.From(e.ctx).QueryContext(e.ctx, `SELECT action, summary, changes, record_id FROM activity_logs WHERE resource_slug = 'wf-items' ORDER BY id`)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	defer rows.Close()
	var out []activityRow
	for rows.Next() {
		var r activityRow
		if err := rows.Scan(&r.Action, &r.Summary, &r.Changes, &r.Record); err != nil {
			t.Fatalf("scan activity: %v", err)
		}
		out = append(out, r)
	}
	return out
}

func (e *wfEnv) waiting(id int64) bool {
	_, found, err := workflow.WaitingFor(e.ctx, wfDecision(id))
	return err == nil && found
}

func TestResumeActionIsVisibleOnlyWhereTheRunWaits(t *testing.T) {
	e := wfSetup(t)
	waiting := e.seed(t, "waiting")
	idle := e.seed(t, "idle")
	workflowtest.Start(e.client, testApproval{ItemID: waiting.ID}).AssertWaitingFor(wfDecision(waiting.ID))

	visible := func(path string, want bool) {
		t.Helper()
		e.page("1").Get(path).AssertOK().AssertProp("record_meta.actions.approve.visible", want)
	}
	visible(fmt.Sprintf("/admin/wf-items/%d/edit", waiting.ID), true)
	visible(fmt.Sprintf("/admin/wf-items/%d", waiting.ID), true)
	visible(fmt.Sprintf("/admin/wf-items/%d/edit", idle.ID), false)
	visible(fmt.Sprintf("/admin/wf-items/%d", idle.ID), false)

	e.page("1").Get(fmt.Sprintf("/admin/wf-items/%d/edit", waiting.ID)).AssertOK().
		AssertProp("resource.row_actions.0.on_record_page", true)

	// The index never asks the workflow store, even for the record that waits.
	e.page("1").Get("/admin/wf-items").AssertOK().
		AssertProp(fmt.Sprintf("record_meta.%d.actions.approve.visible", waiting.ID), false).
		AssertProp(fmt.Sprintf("record_meta.%d.actions.approve.visible", idle.ID), false)
}

func TestResumeActionAdvancesTheRun(t *testing.T) {
	e := wfSetup(t)
	item := e.seed(t, "approve me")
	run := workflowtest.Start(e.client, testApproval{ItemID: item.ID}).AssertWaitingFor(wfDecision(item.ID))

	e.press("1", item.ID).AssertFound()

	run.Advance().AssertCompleted().AssertStepRan("mark approved")
	if got := e.item(t, item.ID).Status; got != "approved" {
		t.Fatalf("status = %q, want approved", got)
	}
	if got := e.flash(t, item.ID); got != "Approve: done." {
		t.Fatalf("flash = %q", got)
	}
}

func TestResumeActionWhenTheRunIsNotWaitingDoesNothing(t *testing.T) {
	e := wfSetup(t)
	pushed := queuetest.New(e.client)

	t.Run("no run", func(t *testing.T) {
		item := e.seed(t, "no run")
		e.press("1", item.ID).AssertFound()
		pushed.AssertNothingPushed()
		if got := e.flash(t, item.ID); got != "This record is not waiting for approval." {
			t.Fatalf("flash = %q", got)
		}
	})

	t.Run("claimed but not waiting yet", func(t *testing.T) {
		item := e.seed(t, "claimed")
		run := workflowtest.Start(e.client, testSleepyApproval{ItemID: item.ID}, workflowtest.ClaimToken(wfDecision(item.ID))).AssertSleeping()
		if e.waiting(item.ID) {
			t.Fatal("a run that has not reached WaitFor must not be waiting")
		}

		e.press("1", item.ID).AssertFound()
		if got := e.flash(t, item.ID); got != "This record is not waiting for approval." {
			t.Fatalf("flash = %q", got)
		}

		// The press was not queued for later: the run now reaches its wait and keeps waiting.
		e.client.Travel(2 * time.Hour)
		run.Advance().AssertWaitingFor(wfDecision(item.ID))
		if !e.waiting(item.ID) {
			t.Fatal("the run should wait for the decision; the press must not have been delivered")
		}
	})
}

func TestResumeActionPressedTwiceDeliversOnce(t *testing.T) {
	e := wfSetup(t)
	item := e.seed(t, "twice")
	run := workflowtest.Start(e.client, testApproval{ItemID: item.ID})

	e.press("1", item.ID).AssertFound()
	run.Advance().AssertCompleted()

	// The run is over, so the second press finds nothing that waits.
	e.press("1", item.ID).AssertFound()
	if got := e.flash(t, item.ID); got != "This record is not waiting for approval." {
		t.Fatalf("flash = %q", got)
	}
}

// A run can be decided between the check and the press. The token function is
// called for each of them, so the second call names a token that nobody owns.
func TestResumeActionDecidedBetweenTheCheckAndThePressSaysAlreadyDecided(t *testing.T) {
	calls := 0
	e := wfSetup(t, func(p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug:       "wf-race",
			Model:      asaka.Model[WfItem](),
			SkipTenant: true,
			Columns:    []asaka.Column{asaka.TextColumn("title", "Title")},
			Fields:     []asaka.Field{asaka.TextInput("title", "Title")},
			RowActions: []asaka.Action{asaka.ResumeAction("approve", "Approve", func(rec map[string]any) workflow.Token[string] {
				calls++
				if calls > 1 {
					return "items.decided-elsewhere"
				}
				return wfDecision(asaka.RecordInt(rec, "id"))
			}, "approved")},
		})
	})
	item := e.seed(t, "race")
	workflowtest.Start(e.client, testApproval{ItemID: item.ID})

	e.http("1").PostJSON("/admin/wf-race/actions/approve", map[string]any{"ids": []int64{item.ID}}).AssertFound()
	if got := e.flash(t, item.ID); got != "Already decided." {
		t.Fatalf("flash = %q", got)
	}
	if !e.waiting(item.ID) {
		t.Fatal("the run must not have received a value")
	}
}

func TestResumeActionRefusesWhatItShouldNotResume(t *testing.T) {
	e := wfSetup(t)
	stays := func(t *testing.T, item WfItem) {
		t.Helper()
		if !e.waiting(item.ID) {
			t.Fatal("the run must still be waiting")
		}
		if got := e.item(t, item.ID).Status; got != "" {
			t.Fatalf("status = %q, want it untouched", got)
		}
	}
	start := func(item WfItem) { workflowtest.Start(e.client, testApproval{ItemID: item.ID}) }

	t.Run("another tenant", func(t *testing.T) {
		item := e.seed(t, "mine")
		start(item)
		e.press("2", item.ID).AssertNotFound()
		stays(t, item)
	})
	t.Run("missing record", func(t *testing.T) {
		e.press("1", 987654).AssertNotFound()
	})
	t.Run("soft deleted", func(t *testing.T) {
		item := e.seed(t, "gone")
		start(item)
		if _, err := db.Table("wf_items").WhereEq("id", item.ID).Update(e.ctx, db.Values{"deleted_at": time.Now()}); err != nil {
			t.Fatalf("soft delete: %v", err)
		}
		e.press("1", item.ID).AssertNotFound()
		stays(t, item)
	})
	t.Run("the record policy refuses", func(t *testing.T) {
		item := e.seed(t, "protected")
		start(item)
		e.press("1", item.ID).AssertForbidden()
		stays(t, item)
	})
	t.Run("Authorize refuses", func(t *testing.T) {
		item := e.seed(t, "no-authorize")
		start(item)
		e.press("1", item.ID).AssertForbidden()
		stays(t, item)
		e.page("1").Get(fmt.Sprintf("/admin/wf-items/%d/edit", item.ID)).AssertOK().
			AssertProp("record_meta.actions.approve.visible", false)
	})
	t.Run("not exactly one id", func(t *testing.T) {
		a, b := e.seed(t, "a"), e.seed(t, "b")
		start(a)
		start(b)
		e.press("1", a.ID, b.ID).AssertUnprocessable()
		e.press("1").AssertUnprocessable()
		stays(t, a)
		stays(t, b)
	})
}

// Without the RBAC tables the roles cannot be read, so every user is refused.
// This is the refusal of a panel that was never set up, not of a role that
// lacks the permission: that one is TestResumeActionFollowsTheRolesOfTheUser.
func TestResumeActionRefusesWhenTheRolesCannotBeRead(t *testing.T) {
	e := wfSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
	})
	if e.driver == "postgres" {
		t.Skip("PostgreSQL creates the RBAC tables on first use; TestResumeActionFollowsTheRolesOfTheUser covers it")
	}
	item := e.seed(t, "rbac")
	workflowtest.Start(e.client, testApproval{ItemID: item.ID})

	e.http("1").WithHeader("X-User", "nobody").PostJSON("/admin/wf-items/actions/approve", map[string]any{"ids": []int64{item.ID}}).
		AssertStatus(http.StatusForbidden)
	if !e.waiting(item.ID) {
		t.Fatal("the run must still be waiting")
	}
}

// The roles are read with PostgreSQL SQL, so a granted role is a PostgreSQL test.
func TestResumeActionFollowsTheRolesOfTheUser(t *testing.T) {
	e := wfSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
	})
	if e.driver != "postgres" {
		t.Skip("roles are read with PostgreSQL SQL")
	}
	editor, err := asaka.EnsureRole(e.ctx, "wf-editor", "Editor", asaka.RolePermissions{"wf-items": {"view": true, "update": true}})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := asaka.EnsureRole(e.ctx, "wf-viewer", "Viewer", asaka.RolePermissions{"wf-items": {"view": true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := asaka.AssignRole(e.ctx, "wf-user-editor", editor); err != nil {
		t.Fatal(err)
	}
	if err := asaka.AssignRole(e.ctx, "wf-user-viewer", viewer); err != nil {
		t.Fatal(err)
	}
	item := e.seed(t, "rbac")
	run := workflowtest.Start(e.client, testApproval{ItemID: item.ID})
	post := func(user string) *webtest.Response {
		return e.http("1").WithHeader("X-User", user).PostJSON("/admin/wf-items/actions/approve", map[string]any{"ids": []int64{item.ID}})
	}

	post("wf-user-viewer").AssertForbidden()
	if !e.waiting(item.ID) {
		t.Fatal("a role without update must not resume the run")
	}
	post("wf-user-editor").AssertFound()
	run.Advance().AssertCompleted()
}

func TestResumeActionCannotBeABulkOrHeaderAction(t *testing.T) {
	for name, res := range map[string]*asaka.Resource{
		"BulkActions":   {Slug: "wf-bulk", BulkActions: []asaka.Action{wfApproveAction()}},
		"HeaderActions": {Slug: "wf-header", HeaderActions: []asaka.Action{wfApproveAction()}},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, res.Slug) || !strings.Contains(msg, `"approve"`) || !strings.Contains(msg, name) {
					t.Fatalf("panic = %q, want it to name the resource, the action and %s", msg, name)
				}
			}()
			asaka.New("X", "/x").Register(res)
			t.Fatal("Register should have panicked")
		})
	}
}

func TestResumeActionWritesTheActivityLog(t *testing.T) {
	e := wfSetup(t)
	item := e.seed(t, "logged")
	workflowtest.Start(e.client, testApproval{ItemID: item.ID})

	e.press("1", item.ID).AssertFound()

	rows := e.activity(t)
	if len(rows) != 1 || rows[0].Action != "action:approve" || rows[0].Record == nil || *rows[0].Record != item.ID {
		t.Fatalf("activity = %+v", rows)
	}
}

func TestResumeActionIsHiddenOnATrashedRecord(t *testing.T) {
	e := wfSetup(t)
	item := e.seed(t, "trashed")
	workflowtest.Start(e.client, testApproval{ItemID: item.ID}).AssertWaitingFor(wfDecision(item.ID))
	if _, err := db.Table("wf_items").WhereEq("id", item.ID).Update(e.ctx, db.Values{"deleted_at": time.Now()}); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	for _, path := range []string{fmt.Sprintf("/admin/wf-items/%d/edit", item.ID), fmt.Sprintf("/admin/wf-items/%d", item.ID)} {
		e.page("1").Get(path).AssertOK().AssertProp("record_meta.actions.approve.visible", false)
	}
}

func TestResumeActionIsRefusedWhenVisibleSaysNo(t *testing.T) {
	e := wfSetup(t, func(p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug: "wf-hidden", Model: asaka.Model[WfItem](), SkipTenant: true,
			Columns: []asaka.Column{asaka.TextColumn("title", "Title")},
			Fields:  []asaka.Field{asaka.TextInput("title", "Title")},
			RowActions: []asaka.Action{wfApproveAction().WithVisible(func(rec map[string]any) bool {
				return fmt.Sprint(rec["title"]) != "hidden"
			})},
		})
	})
	item := e.seed(t, "hidden")
	workflowtest.Start(e.client, testApproval{ItemID: item.ID})
	e.http("1").PostJSON("/admin/wf-hidden/actions/approve", map[string]any{"ids": []int64{item.ID}}).AssertForbidden()
	if !e.waiting(item.ID) {
		t.Fatal("the run must still be waiting")
	}
}

// Authorize is a field of every Action, so every action must obey it.
func TestAuthorizeAppliesToEveryKindOfAction(t *testing.T) {
	var ran [][]int64
	allowed := func(_ *web.Request, rec map[string]any) bool {
		return rec != nil && fmt.Sprint(rec["title"]) != "refused"
	}
	run := func(_ context.Context, ids []int64) (string, error) {
		ran = append(ran, ids)
		return "ran", nil
	}
	e := wfSetup(t, func(p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug: "wf-plain", Model: asaka.Model[WfItem](), SkipTenant: true,
			Columns:       []asaka.Column{asaka.TextColumn("title", "Title")},
			Fields:        []asaka.Field{asaka.TextInput("title", "Title")},
			RowActions:    []asaka.Action{asaka.NewAction("row", "Row").WithRun(run).WithAuthorize(allowed)},
			BulkActions:   []asaka.Action{asaka.NewAction("bulk", "Bulk").WithRun(run).WithAuthorize(allowed)},
			HeaderActions: []asaka.Action{asaka.NewAction("head", "Head").WithRun(run).WithAuthorize(allowed)},
		})
	})
	ok, refused := e.seed(t, "fine"), e.seed(t, "refused")
	post := func(name string, ids ...int64) *webtest.Response {
		return e.http("1").PostJSON("/admin/wf-plain/actions/"+name, map[string]any{"ids": ids})
	}

	post("row", ok.ID).AssertFound()
	// A refused record is a result now (the run does nothing), not a 403.
	post("row", refused.ID).AssertFound()
	post("bulk", ok.ID, refused.ID).AssertFound()
	post("head").AssertForbidden() // Authorize(r, nil) is false
	if len(ran) != 1 || len(ran[0]) != 1 || ran[0][0] != ok.ID {
		t.Fatalf("Run was called with %v, want only the allowed row action", ran)
	}
	post("bulk", ok.ID).AssertFound()

	e.page("1").Get("/admin/wf-plain").AssertOK().
		AssertProp(fmt.Sprintf("record_meta.%d.actions.row.visible", ok.ID), true).
		AssertProp(fmt.Sprintf("record_meta.%d.actions.row.visible", refused.ID), false)
	e.page("1").Get(fmt.Sprintf("/admin/wf-plain/%d/edit", refused.ID)).AssertOK().
		AssertProp("record_meta.actions.row.visible", false)
}

func TestPackageRefusesAResumeActionThatIsNotARowAction(t *testing.T) {
	p := asaka.New("Bad", "/bad").WithoutAuth()
	// Appended directly, as a hand-built panel could: Register never saw it.
	p.Resources = append(p.Resources, &asaka.Resource{Slug: "wf-bulk", BulkActions: []asaka.Action{wfApproveAction()}})
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), `resource "wf-bulk"`) || !strings.Contains(err.Error(), "BulkActions") {
		t.Fatalf("New returned %v, want an error that names the resource and BulkActions", err)
	}
}

func TestResumeActionDisabledLeavesWorkflowWaiting(t *testing.T) {
	e := wfSetup(t, func(p *asaka.Panel) {
		p.Resources[0].RowActions[0] = p.Resources[0].RowActions[0].WithDisabled(func(map[string]any) bool { return true })
	})
	item := e.seed(t, "disabled")
	workflowtest.Start(e.client, testApproval{ItemID: item.ID})
	e.http("1").PostJSON("/admin/wf-items/actions/approve", map[string]any{"ids": []int64{item.ID}}).AssertForbidden()
	if !e.waiting(item.ID) {
		t.Fatal("disabled action resumed the workflow")
	}
}

func TestResumeActionTakesTheIDAsText(t *testing.T) {
	e := wfSetup(t)
	item := e.seed(t, "approve me")
	run := workflowtest.Start(e.client, testApproval{ItemID: item.ID}).AssertWaitingFor(wfDecision(item.ID))

	e.http("1").PostJSON("/admin/wf-items/actions/approve", map[string]any{"ids": []string{fmt.Sprint(item.ID)}}).AssertFound()

	run.Advance().AssertCompleted().AssertStepRan("mark approved")
}

package asaka_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/feature"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/log"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
	"go.laravel.com/workflow"
)

// spWaiter waits for a decision that nobody gives.
type spWaiter struct {
	Name string `json:"name"`
}

func (w spWaiter) Handle(run *workflow.Run) error {
	_, err := run.WaitFor(workflow.Token[string]("sp." + w.Name))
	return err
}

// spFlaky fails for good while spFlakyFails is set, and completes once it is clear.
type spFlaky struct {
	Name string `json:"name"`
}

var spFlakyFails atomic.Bool

func (f spFlaky) Handle(run *workflow.Run) error {
	return run.Do("charge", func(context.Context) error {
		if spFlakyFails.Load() {
			return workflow.Fatal(errors.New("the bank is closed"))
		}
		return nil
	})
}

// spQuick completes at once.
type spQuick struct {
	Name string `json:"name"`
}

func (spQuick) Handle(*workflow.Run) error { return nil }

// spBoomJob fails for good (a job is attempted once by default) while spBoomFails is set.
type spBoomJob struct {
	Note string `json:"note"`
	Body string `json:"body"` // data that the error message does not repeat
}

var spBoomFails atomic.Bool

func (j spBoomJob) Handle(context.Context) error {
	if spBoomFails.Load() {
		return errors.New("boom: " + j.Note)
	}
	return nil
}

type spUser struct{ ID int64 }

func (u spUser) FeatureScope() string { return feature.KeyOf("SpUser", u.ID) }

// spProxy is the application's feature store and the one that SystemPages
// reads, so a test can look at what a request stored. spSetup gives it a new
// memory store.
type spProxy struct{ feature.Store }

var spFeatures = &spProxy{}

var (
	spBeta  = feature.Define("sp-beta", func(context.Context, feature.Global) (bool, error) { return false, nil })
	spColor = feature.Define("sp-color", func(context.Context, feature.Global) (string, error) { return "", nil })
	spOwn   = feature.Define("sp-own", func(context.Context, spUser) (bool, error) { return false, nil })
)

// spAll turns every screen on and lets every ability through.
func spAll() asaka.SystemPages {
	return asaka.SystemPages{
		Workflows: true, FailedJobs: true, Features: true,
		Authorize:    func(*web.Request, string) bool { return true },
		FeatureStore: spFeatures,
	}
}

type spEnv struct {
	client *laraveltest.Client
	ctx    context.Context
	driver string
}

// spSetup serves a panel (guarded by the X-User header, tenant by the X-Tenant
// header) on an application with workflows, a failed job and two features.
func spSetup(t *testing.T, mutate func(p *asaka.Panel), opts ...laraveltest.Option) *spEnv {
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
	drop := []string{
		`DROP TABLE IF EXISTS activity_logs`, `DROP TABLE IF EXISTS jobs`, `DROP TABLE IF EXISTS failed_jobs`,
		`DROP TABLE IF EXISTS job_batches`, `DROP TABLE IF EXISTS job_batch_jobs`, `DROP TABLE IF EXISTS features`,
		`DROP TABLE IF EXISTS asaka_user_roles`, `DROP TABLE IF EXISTS asaka_roles`,
	}
	for _, s := range append(drop, fmt.Sprintf(`CREATE TABLE activity_logs (id %s, resource_slug VARCHAR(190) NOT NULL, record_id BIGINT NULL, action VARCHAR(190) NOT NULL, summary TEXT NOT NULL, changes TEXT NULL, created_at %s NULL)`, idCol, ts)) {
		if _, err := conn.ExecContext(sctx, s); err != nil {
			t.Fatalf("schema %q: %v", s, err)
		}
	}
	t.Cleanup(func() {
		for _, s := range drop {
			_, _ = conn.ExecContext(sctx, s)
		}
	})

	spFeatures.Store = feature.NewMemoryStore()
	p := asaka.New("System Admin", "/admin").WithDialect(dialect)
	p.Guard = func(r *web.Request) *web.Response {
		if r.Header.Get("X-User") == "" {
			return web.Redirect("/login")
		}
		return nil
	}
	p.EnableActivityLog = true
	if mutate != nil {
		mutate(p)
	}

	all := append([]laraveltest.Option{laraveltest.Env(map[string]string{
		"DATABASE_URL":     dsn,
		"APP_KEY":          "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		"WORKFLOW_STORE":   "memory",
		"QUEUE_CONNECTION": "sync",
		"FEATURE_STORE":    "sp",
	})}, opts...)
	client := laraveltest.New(t, laravel.Options{
		Drivers:   pkDrivers,
		Workflows: []any{spWaiter{}, spFlaky{}, spQuick{}},
		Jobs:      []any{spBoomJob{}},
		Features:  []feature.Definition{spBeta, spColor, spOwn},
		Register: func(app *laravel.Registrar) error {
			app.FeatureStore("sp", spFeatures)
			return nil
		},
		Routes: laravel.Routes{Web: func(route *routing.Router, _ *config.Config) { p.Mount(route) }},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}, all...)
	if err := queue.CreateTables(client.Context()); err != nil {
		t.Fatalf("queue tables: %v", err)
	}
	return &spEnv{client: client, ctx: client.Context(), driver: driver}
}

func (e *spEnv) http(tenant string) *webtest.Client {
	c := e.client.Client.WithoutRedirects().WithHeader("X-User", "7")
	if tenant != "" {
		c = c.WithHeader("X-Tenant", tenant)
	}
	return c
}

func (e *spEnv) page(tenant string) *webtest.Client {
	return e.http(tenant).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

// start runs a workflow with the tenant label and returns its id.
func (e *spEnv) start(t *testing.T, tenant string, w any) workflow.RunID {
	t.Helper()
	start := workflow.Attribute("tenant", tenant)
	id, err := start.Start(e.ctx, w)
	if err != nil {
		t.Fatalf("start %T: %v", w, err)
	}
	return id
}

func (e *spEnv) run(t *testing.T, id workflow.RunID) workflow.RunInfo {
	t.Helper()
	info, found, err := workflow.Find(e.ctx, id)
	if err != nil || !found {
		t.Fatalf("find run %s: found=%v err=%v", id, found, err)
	}
	return info
}

func (e *spEnv) rows(t *testing.T, res *webtest.Response) []map[string]any {
	t.Helper()
	return res.AssertOK().AssertInertia("Admin/SystemPage").Prop[[]map[string]any]("system.rows")
}

func rowIDs(rows []map[string]any) []string {
	var ids []string
	for _, r := range rows {
		ids = append(ids, fmt.Sprint(r["id"]))
	}
	return ids
}

// failJob dispatches spBoomJob on the database queue and runs the worker, so
// the job fails for good and lands in failed_jobs. The sync connection does not
// record failures (only the worker does), so these tests use the database queue.
func (e *spEnv) failJob(t *testing.T, note string) queue.FailedJob {
	t.Helper()
	spBoomFails.Store(true)
	t.Cleanup(func() { spBoomFails.Store(false) })
	// The job carries a logged value and a hidden one, as a request's would.
	ctx := log.WithHidden(log.With(e.ctx, "tenant", "acme"), "secret", "s3cret-hidden")
	if _, err := queue.Dispatch(ctx, spBoomJob{Note: note, Body: "data-marker-" + strings.Repeat("y", 5000)}); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	e.client.Command("queue:work --stop-when-empty").AssertSuccessful()
	failed, err := queue.From(e.ctx).Failed().All(e.ctx)
	if err != nil || len(failed) == 0 {
		t.Fatalf("failed jobs = %d, err = %v", len(failed), err)
	}
	return failed[0]
}

func (e *spEnv) activity(t *testing.T) []string {
	t.Helper()
	rows, err := db.From(e.ctx).QueryContext(e.ctx, `SELECT action FROM activity_logs WHERE resource_slug = 'system' ORDER BY id`)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func spWith(s asaka.SystemPages) func(p *asaka.Panel) {
	return func(p *asaka.Panel) { p.WithSystemPages(s) }
}

// 1
func TestSystemPagesAreNotMountedUnlessAdded(t *testing.T) {
	e := spSetup(t, nil)
	for _, path := range []string{"/admin/system/workflows", "/admin/system/jobs", "/admin/system/features"} {
		e.http("").Get(path).AssertNotFound()
	}

	// A screen that is left out has no route either.
	only := spAll()
	only.FailedJobs, only.Features = false, false
	e = spSetup(t, spWith(only))
	e.page("").Get("/admin/system/workflows").AssertOK()
	e.http("").Get("/admin/system/jobs").AssertNotFound()
	e.http("").Get("/admin/system/features").AssertNotFound()
}

// 2
func TestSystemPagesWithoutAuthorizeStopTheApplication(t *testing.T) {
	bad := func() *asaka.Panel {
		return asaka.New("Bad", "/bad").WithoutAuth().WithSystemPages(asaka.SystemPages{Workflows: true})
	}
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(bad())}})
	if err == nil || !strings.Contains(err.Error(), "Authorize") {
		t.Fatalf("package returned %v, want an error that names Authorize", err)
	}

	var msg any
	func() {
		defer func() { msg = recover() }()
		bad().Mount(routing.New())
	}()
	if s, _ := msg.(string); !strings.Contains(s, "Authorize") {
		t.Fatalf("Mount panic = %v, want one that names Authorize", msg)
	}
}

// 3
func TestSystemWorkflowsListCancelAndRetry(t *testing.T) {
	e := spSetup(t, spWith(spAll()))
	spFlakyFails.Store(true)
	t.Cleanup(func() { spFlakyFails.Store(false) })
	waiting := e.start(t, "1", spWaiter{Name: "a"})
	time.Sleep(3 * time.Millisecond) // run ids are UUIDv7: runs of the same millisecond have no order
	failed := e.start(t, "1", spFlaky{Name: "b"})
	time.Sleep(3 * time.Millisecond)
	done := e.start(t, "1", spQuick{Name: "c"})
	if e.run(t, waiting).Status != workflow.Waiting || e.run(t, failed).Status != workflow.Failed || e.run(t, done).Status != workflow.Completed {
		t.Fatalf("setup: statuses %s %s %s", e.run(t, waiting).Status, e.run(t, failed).Status, e.run(t, done).Status)
	}

	// Newest first, and the status filter narrows it.
	ids := rowIDs(e.rows(t, e.page("").Get("/admin/system/workflows")))
	if want := []string{string(done), string(failed), string(waiting)}; strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("rows = %v, want %v", ids, want)
	}
	ids = rowIDs(e.rows(t, e.page("").Get("/admin/system/workflows?status=failed")))
	if len(ids) != 1 || ids[0] != string(failed) {
		t.Fatalf("failed filter = %v", ids)
	}
	e.page("").Get("/admin/system/workflows/"+string(failed)).AssertOK().
		AssertInertia("Admin/SystemPage").AssertProp("system.kind", "detail")
	e.http("").Get("/admin/system/workflows/not-a-run").AssertNotFound()

	// Cancel: the waiting run ends as cancelled; a finished run cannot be cancelled.
	e.http("").PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertOK()
	if got := e.run(t, waiting).Status; got != workflow.Cancelled {
		t.Fatalf("cancelled run status = %s", got)
	}
	e.http("").PostJSON("/admin/system/workflows/"+string(done)+"/cancel", nil).AssertUnprocessable()
	e.http("").PostJSON("/admin/system/workflows/"+string(failed)+"/cancel", nil).AssertUnprocessable()

	// Retry: only a failed run, and it continues from the step that failed.
	e.http("").PostJSON("/admin/system/workflows/"+string(done)+"/retry", nil).AssertUnprocessable()
	spFlakyFails.Store(false)
	e.http("").PostJSON("/admin/system/workflows/"+string(failed)+"/retry", nil).AssertOK()
	if got := e.run(t, failed).Status; got != workflow.Completed {
		t.Fatalf("retried run status = %s, want completed", got)
	}
	e.http("").PostJSON("/admin/system/workflows/"+"018f0000-0000-7000-8000-000000000000"+"/cancel", nil).AssertNotFound()
}

// 4
func TestSystemFailedJobsListRetryAndForget(t *testing.T) {
	e := spSetup(t, spWith(spAll()), laraveltest.Queue("database"))
	job := e.failJob(t, strings.Repeat("x", 300))

	rows := e.rows(t, e.page("").Get("/admin/system/jobs"))
	if len(rows) != 1 || rows[0]["id"] != string(job.ID) {
		t.Fatalf("rows = %v, want the failed job %s", rows, job.ID)
	}
	cells := rows[0]["cells"].(map[string]any)
	if job.Name() == "" || cells["job"] != job.Name() {
		t.Fatalf("job cell = %v, want the job name %q", cells["job"], job.Name())
	}
	if cells["queue"] != "default" || cells["connection"] != "database" {
		t.Fatalf("cells = %v", cells)
	}
	if got := fmt.Sprint(cells["error"]); !strings.HasPrefix(got, "boom: x") || len(got) >= 300 {
		t.Fatalf("error cell is not truncated: %d bytes", len(got))
	}
	if _, has := cells["payload"]; has {
		t.Fatal("the list must not carry the payload")
	}

	detail := e.page("").Get("/admin/system/jobs/" + string(job.ID)).AssertOK().AssertInertia("Admin/SystemPage")
	if payload := fmt.Sprint(detail.Prop[[]map[string]any]("system.blocks")); !strings.Contains(payload, "boom") && !strings.Contains(payload, "note") {
		t.Fatalf("detail blocks = %s", payload)
	}
	e.http("").Get("/admin/system/jobs/nope").AssertNotFound()

	// Forget removes it; retry puts it back on the queue and removes it from the table.
	e.http("").PostJSON("/admin/system/jobs/"+string(job.ID)+"/forget", nil).AssertOK()
	if left, _ := queue.From(e.ctx).Failed().All(e.ctx); len(left) != 0 {
		t.Fatalf("failed jobs after forget = %d", len(left))
	}
	e.http("").PostJSON("/admin/system/jobs/"+string(job.ID)+"/forget", nil).AssertNotFound()

	job = e.failJob(t, "again")
	spBoomFails.Store(false)
	e.http("").PostJSON("/admin/system/jobs/"+string(job.ID)+"/retry", nil).AssertOK()
	if left, _ := queue.From(e.ctx).Failed().All(e.ctx); len(left) != 0 {
		t.Fatalf("failed jobs after retry = %d", len(left))
	}
	e.client.AssertDatabaseCount("jobs", 1)
	e.http("").PostJSON("/admin/system/jobs/"+string(job.ID)+"/retry", nil).AssertNotFound()
}

// The detail of a failed job never shows what the dispatching context carried
// (log values and hidden values), and shows the job's own data only to a user
// who may see payloads.
func TestSystemFailedJobDetailShowsDataOnlyWithThePayloadAbility(t *testing.T) {
	cfg := spAll()
	cfg.Authorize = func(r *web.Request, ability string) bool {
		return ability != "system.jobs.payload" || r.Header.Get("X-Payload") != ""
	}
	e := spSetup(t, spWith(cfg), laraveltest.Queue("database"))
	job := e.failJob(t, "short")
	path := "/admin/system/jobs/" + string(job.ID)

	if !strings.Contains(string(job.Payload), "hidden_context") || !strings.Contains(string(job.Payload), "s3cret-hidden") {
		t.Fatalf("setup: the stored payload carries no hidden context: %s", job.Payload)
	}

	without := e.page("").Get(path).AssertOK()
	for _, b := range without.Prop[[]map[string]any]("system.blocks") {
		if b["label"] == "Payload" {
			t.Fatalf("a user without system.jobs.payload sees the payload: %v", b)
		}
	}
	for _, leak := range []string{"s3cret-hidden", "hidden_context", "data-marker"} {
		if strings.Contains(without.Body, leak) {
			t.Fatalf("the detail without the ability leaks %q", leak)
		}
	}

	with := e.page("").WithHeader("X-Payload", "1").Get(path).AssertOK()
	var payload string
	for _, b := range with.Prop[[]map[string]any]("system.blocks") {
		if b["label"] == "Payload" {
			payload = fmt.Sprint(b["value"])
		}
	}
	if !strings.Contains(payload, "data-marker") {
		t.Fatalf("the payload block lacks the job's data: %q", payload)
	}
	if len(payload) > 2048+len("…") {
		t.Fatalf("the payload block is %d bytes, want at most 2 KB", len(payload))
	}
	for _, leak := range []string{"s3cret-hidden", "hidden_context", "context", "acme"} {
		if strings.Contains(with.Body, leak) {
			t.Fatalf("the detail with the ability leaks %q", leak)
		}
	}
}

// 5
func TestSystemFeaturesToggleGlobalAndListScoped(t *testing.T) {
	e := spSetup(t, spWith(spAll()))

	// Opening the screen decides nothing and stores nothing.
	rows := e.rows(t, e.page("").Get("/admin/system/features"))
	if stored, err := spFeatures.Get(e.ctx, []string{"sp-beta", "sp-color", "sp-own"}, []string{feature.Global{}.FeatureScope()}); err != nil || len(stored) != 0 {
		t.Fatalf("opening the features screen stored %v (err %v)", stored, err)
	}
	byName := map[string]map[string]any{}
	for _, r := range rows {
		byName[fmt.Sprint(r["id"])] = r
	}
	if byName["sp-beta"] == nil || byName["sp-own"] == nil || byName["sp-color"] == nil {
		t.Fatalf("rows = %v, want all three features", rowIDs(rows))
	}
	if got := byName["sp-beta"]["cells"].(map[string]any)["value"]; got != "Not decided" {
		t.Fatalf("an undecided feature shows %v", got)
	}
	actionNames := func(row map[string]any) string {
		var names []string
		for _, a := range row["actions"].([]any) {
			names = append(names, fmt.Sprint(a.(map[string]any)["name"]))
		}
		return strings.Join(names, ",")
	}
	if got := actionNames(byName["sp-own"]); got != "" {
		t.Fatalf("a scoped feature must have no action: %v", got)
	}
	if got := actionNames(byName["sp-beta"]); got != "turn-on,turn-off" {
		t.Fatalf("an undecided bool feature has actions %q", got)
	}
	if got := actionNames(byName["sp-color"]); got != "set" {
		t.Fatalf("a non-bool feature has actions %q, want only set", got)
	}

	active := func() bool {
		on, err := feature.Active(e.client.Context(), spBeta)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	if active() {
		t.Fatal("sp-beta starts active")
	}
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-beta", "value": true}).AssertOK()
	if !active() {
		t.Fatal("sp-beta is not active after the switch on")
	}
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-beta", "value": false}).AssertOK()
	if active() {
		t.Fatal("sp-beta is still active after the switch off")
	}
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-beta", "value": true}).AssertOK()
	rows = e.rows(t, e.page("").Get("/admin/system/features"))
	for _, r := range rows {
		if r["id"] == "sp-beta" {
			if got := r["cells"].(map[string]any)["value"]; got != "on" {
				t.Fatalf("sp-beta shows %v after the switch on", got)
			}
			if got := actionNames(r); got != "turn-off" {
				t.Fatalf("an active bool feature has actions %q", got)
			}
		}
	}
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-color", "value": "blue"}).AssertOK()
	for _, r := range e.rows(t, e.page("").Get("/admin/system/features")) {
		if r["id"] == "sp-color" {
			if got := r["cells"].(map[string]any)["value"]; got != `"blue"` {
				t.Fatalf("sp-color shows %v", got)
			}
			if got := actionNames(r); got != "set" {
				t.Fatalf("a non-bool feature has actions %q, want only set", got)
			}
		}
	}

	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-own", "value": true}).AssertUnprocessable()
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-beta", "value": "maybe"}).AssertUnprocessable()
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "nope", "value": true}).AssertNotFound()
}

// 6
func TestSystemAuthorizeThatAllowsOnlyViewServesListsAndRefusesActions(t *testing.T) {
	var asked []string
	viewOnly := spAll()
	viewOnly.Authorize = func(_ *web.Request, ability string) bool {
		asked = append(asked, ability)
		return strings.HasSuffix(ability, ".view")
	}
	e := spSetup(t, spWith(viewOnly), laraveltest.Queue("database"))
	spFlakyFails.Store(true)
	t.Cleanup(func() { spFlakyFails.Store(false) })
	waiting := e.start(t, "1", spWaiter{Name: "a"})
	failed := e.start(t, "1", spFlaky{Name: "b"})
	job := string(e.failJob(t, "x").ID)

	e.page("").Get("/admin/system/workflows").AssertOK()
	e.page("").Get("/admin/system/jobs").AssertOK()
	e.page("").Get("/admin/system/features").AssertOK()
	e.page("").Get("/admin/system/workflows/" + string(waiting)).AssertOK()

	// The list carries no button that the user may not press.
	for _, r := range e.rows(t, e.page("").Get("/admin/system/workflows")) {
		if acts, _ := r["actions"].([]any); len(acts) != 0 {
			t.Fatalf("view-only user sees actions: %v", acts)
		}
	}

	// No page carries a button that the user may not press.
	noActions := func(res *webtest.Response, what string) {
		t.Helper()
		page := res.AssertOK().AssertInertia("Admin/SystemPage")
		if acts := page.Prop[[]map[string]any]("system.actions"); len(acts) != 0 {
			t.Fatalf("%s: actions = %v", what, acts)
		}
		for _, r := range page.Prop[[]map[string]any]("system.rows") {
			if acts, _ := r["actions"].([]any); len(acts) != 0 {
				t.Fatalf("%s: row actions = %v", what, acts)
			}
		}
	}
	noActions(e.page("").Get("/admin/system/workflows/"+string(failed)), "workflow detail")
	noActions(e.page("").Get("/admin/system/jobs"), "jobs list")
	noActions(e.page("").Get("/admin/system/jobs/"+job), "job detail")
	noActions(e.page("").Get("/admin/system/features"), "features list")

	e.http("").PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertForbidden()
	e.http("").PostJSON("/admin/system/workflows/"+string(failed)+"/retry", nil).AssertForbidden()
	e.http("").PostJSON("/admin/system/jobs/"+job+"/retry", nil).AssertForbidden()
	e.http("").PostJSON("/admin/system/jobs/"+job+"/forget", nil).AssertForbidden()
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-beta", "value": true}).AssertForbidden()
	if got := e.run(t, waiting).Status; got != workflow.Waiting {
		t.Fatalf("a refused cancel changed the run: %s", got)
	}
	if len(e.activity(t)) != 0 {
		t.Fatalf("a refused action was logged: %v", e.activity(t))
	}

	// Signed out: the panel guard comes first.
	e.client.Client.WithoutRedirects().Get("/admin/system/workflows").AssertFound()
	e.client.Client.WithoutRedirects().PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertFound()
	if got := e.run(t, waiting).Status; got != workflow.Waiting {
		t.Fatalf("a signed-out cancel changed the run: %s", got)
	}
}

// 7
func TestSystemPagesInATenantPanel(t *testing.T) {
	tenantPanel := func(s asaka.SystemPages) *asaka.Panel {
		p := asaka.New("Tenants", "/admin").WithoutAuth().WithSystemPages(s)
		p.TenantColumn = "tenant_id"
		p.TenantResolver = func(context.Context) (any, bool) { return int64(1), true }
		return p
	}
	build := func(s asaka.SystemPages) error {
		_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(tenantPanel(s))}})
		return err
	}
	mountPanics := func(s asaka.SystemPages) bool {
		panicked := false
		func() {
			defer func() { panicked = recover() != nil }()
			tenantPanel(s).Mount(routing.New())
		}()
		return panicked
	}

	for name, s := range map[string]asaka.SystemPages{
		"every screen":                     spAll(),
		"workflows without a tenant label": {Workflows: true, Authorize: spAll().Authorize},
		"failed jobs with a label":         {FailedJobs: true, TenantAttribute: "tenant", Authorize: spAll().Authorize},
		"features with a label":            {Features: true, TenantAttribute: "tenant", Authorize: spAll().Authorize},
		"workflows and jobs with a label":  {Workflows: true, FailedJobs: true, TenantAttribute: "tenant", Authorize: spAll().Authorize},
	} {
		if err := build(s); err == nil || !strings.Contains(err.Error(), "AcrossTenants") {
			t.Errorf("%s: package returned %v, want an error that names AcrossTenants", name, err)
		}
		if !mountPanics(s) {
			t.Errorf("%s: Mount did not panic", name)
		}
	}
	for name, s := range map[string]asaka.SystemPages{
		"workflows with a tenant label": {Workflows: true, TenantAttribute: "tenant", Authorize: spAll().Authorize},
		"every screen across tenants":   {Workflows: true, FailedJobs: true, Features: true, AcrossTenants: true, Authorize: spAll().Authorize},
	} {
		if err := build(s); err != nil {
			t.Errorf("%s: package returned %v", name, err)
		}
		if mountPanics(s) {
			t.Errorf("%s: Mount panicked", name)
		}
	}

	// With the label, a tenant sees only its own runs.
	e := spSetup(t, func(p *asaka.Panel) {
		p.TenantColumn = "tenant_id"
		p.TenantResolver = func(ctx context.Context) (any, bool) {
			if req, ok := ctx.(*web.Request); ok && req.Header.Get("X-Tenant") != "" {
				return req.Header.Get("X-Tenant"), true
			}
			return nil, false
		}
		p.WithSystemPages(asaka.SystemPages{Workflows: true, TenantAttribute: "tenant", Authorize: spAll().Authorize})
	})
	mine := e.start(t, "1", spWaiter{Name: "mine"})
	theirs := e.start(t, "2", spWaiter{Name: "theirs"})

	if ids := rowIDs(e.rows(t, e.page("1").Get("/admin/system/workflows"))); len(ids) != 1 || ids[0] != string(mine) {
		t.Fatalf("tenant 1 sees %v, want only %s", ids, mine)
	}
	if ids := rowIDs(e.rows(t, e.page("2").Get("/admin/system/workflows"))); len(ids) != 1 || ids[0] != string(theirs) {
		t.Fatalf("tenant 2 sees %v, want only %s", ids, theirs)
	}
	e.http("1").Get("/admin/system/workflows/" + string(theirs)).AssertNotFound()
	e.http("1").PostJSON("/admin/system/workflows/"+string(theirs)+"/cancel", nil).AssertNotFound()
	e.http("1").PostJSON("/admin/system/workflows/"+string(theirs)+"/retry", nil).AssertNotFound()
	if got := e.run(t, theirs).Status; got != workflow.Waiting {
		t.Fatalf("another tenant's run was changed: %s", got)
	}
	e.http("1").PostJSON("/admin/system/workflows/"+string(mine)+"/cancel", nil).AssertOK()
	if got := e.run(t, mine).Status; got != workflow.Cancelled {
		t.Fatalf("own run status = %s", got)
	}
	// No tenant at all: nothing is shown.
	e.http("").Get("/admin/system/workflows").AssertForbidden()

	// AcrossTenants shows every run, and the TenantAttribute is not applied.
	all := spSetup(t, func(p *asaka.Panel) {
		p.TenantColumn = "tenant_id"
		p.TenantResolver = func(context.Context) (any, bool) { return "1", true }
		p.WithSystemPages(asaka.SystemPages{Workflows: true, AcrossTenants: true, TenantAttribute: "tenant", Authorize: spAll().Authorize})
	})
	all.start(t, "1", spWaiter{Name: "mine"})
	all.start(t, "2", spWaiter{Name: "theirs"})
	if ids := rowIDs(all.rows(t, all.page("1").Get("/admin/system/workflows"))); len(ids) != 2 {
		t.Fatalf("AcrossTenants shows %v, want both runs", ids)
	}
}

// 8
func TestSystemPagesNeedTheRBACPermissionToo(t *testing.T) {
	e := spSetup(t, func(p *asaka.Panel) {
		p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
		p.WithSystemPages(spAll())
	})
	waiting := e.start(t, "1", spWaiter{Name: "a"})

	// Authorize says yes, but the user has no role.
	e.http("").Get("/admin/system/workflows").AssertForbidden()
	e.http("").Get("/admin/system/jobs").AssertForbidden()
	e.http("").Get("/admin/system/features").AssertForbidden()
	e.http("").PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertForbidden()
	if got := e.run(t, waiting).Status; got != workflow.Waiting {
		t.Fatalf("run status = %s", got)
	}

	// The roles tables are PostgreSQL-only (jsonb), so on SQLite and MySQL this
	// test stops at the refusal above; the grants below run only on PostgreSQL.
	if e.driver != "postgres" {
		return
	}
	grant := func(user, role string, perms asaka.RolePermissions) {
		t.Helper()
		id, err := asaka.EnsureRole(e.ctx, role, role, perms)
		if err != nil {
			t.Fatalf("role %s: %v", role, err)
		}
		if err := asaka.AssignRole(e.ctx, user, id); err != nil {
			t.Fatalf("assign %s: %v", role, err)
		}
	}
	as := func(user string) *webtest.Client { return e.http("").WithHeader("X-User", user) }

	// Exactly system.workflows: view.
	grant("7", "viewer", asaka.RolePermissions{"system.workflows": {"view": true}})
	e.page("").Get("/admin/system/workflows").AssertOK()
	e.http("").PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertForbidden()
	e.http("").Get("/admin/system/jobs").AssertForbidden()

	// view + cancel.
	grant("8", "canceller", asaka.RolePermissions{"system.workflows": {"view": true, "cancel": true}})
	as("8").PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertOK()
	if got := e.run(t, waiting).Status; got != workflow.Cancelled {
		t.Fatalf("run status = %s after a permitted cancel", got)
	}

	// A role that grants "*" for the resources of the panel grants nothing here.
	grant("9", "everything-else", asaka.RolePermissions{"*": {"view": true, "update": true, "*": true}})
	as("9").Get("/admin/system/workflows").AssertForbidden()
	as("9").Get("/admin/system/features").AssertForbidden()

	// super_admin is the role that is meant to be allowed everything, so it passes.
	grant("10", "super_admin", asaka.RolePermissions{})
	as("10").WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/system/workflows").AssertOK()
}

// 9
func TestSystemActionsAreWrittenToTheActivityLog(t *testing.T) {
	e := spSetup(t, spWith(spAll()), laraveltest.Queue("database"))
	spFlakyFails.Store(true)
	t.Cleanup(func() { spFlakyFails.Store(false) })
	waiting := e.start(t, "1", spWaiter{Name: "a"})
	failed := e.start(t, "1", spFlaky{Name: "b"})
	job := e.failJob(t, "x")

	e.http("").PostJSON("/admin/system/workflows/"+string(waiting)+"/cancel", nil).AssertOK()
	spFlakyFails.Store(false)
	e.http("").PostJSON("/admin/system/workflows/"+string(failed)+"/retry", nil).AssertOK()
	spBoomFails.Store(false)
	e.http("").PostJSON("/admin/system/jobs/"+string(job.ID)+"/retry", nil).AssertOK()
	job = e.failJob(t, "second")
	e.http("").PostJSON("/admin/system/jobs/"+string(job.ID)+"/forget", nil).AssertOK()
	e.http("").PostJSON("/admin/system/features", map[string]any{"name": "sp-beta", "value": true}).AssertOK()

	want := []string{
		"system:system.workflows.cancel", "system:system.workflows.retry",
		"system:system.jobs.retry", "system:system.jobs.forget", "system:system.features.update",
	}
	if got := e.activity(t); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("activity = %v, want %v", got, want)
	}
}

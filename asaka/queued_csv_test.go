package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

// qcPanel serves PkItem scoped by tenant. Users are told apart by the X-User
// header and tenants by the X-Tenant header, and it runs its CSV jobs on the queue.
func qcPanel(dialect asaka.Dialect, queued bool) *asaka.Panel {
	p := asaka.New("Queued", "/admin").WithDialect(dialect)
	if queued {
		p.WithQueuedCSV()
	} else {
		// No goroutine may start in a test of the older path.
		p.AsyncRunner = func(context.Context, func(context.Context)) {}
	}
	p.Guard = func(r *web.Request) *web.Response {
		if r.Header.Get("X-User") == "" {
			return web.Abort(401)
		}
		return nil
	}
	p.NotificationRecipient = func(r *web.Request) string { return r.Header.Get("X-User") }
	// The tenant id is an int64, which the queue gives back as a float64.
	p.WithTenantScope("tenant_id", func(ctx context.Context) (any, bool) {
		if r, ok := ctx.(*web.Request); ok {
			if n, err := strconv.ParseInt(r.Header.Get("X-Tenant"), 10, 64); err == nil {
				return n, true
			}
		}
		return nil, false
	})
	p.Register(&asaka.Resource{
		Slug:          "pk-items",
		Model:         asaka.Model[PkItem](),
		Label:         "Items",
		SingularLabel: "Item",
		Columns:       []asaka.Column{asaka.TextColumn("name", "Name")},
		Fields:        []asaka.Field{asaka.TextInput("name", "Name").MakeRequired().MakeUnique()},
	})
	// A Resource with no Model: its import runs raw SQL.
	p.Register(&asaka.Resource{
		Slug:       "plain",
		Label:      "Plain",
		Table:      "qc_plain",
		SkipTenant: true,
		Columns:    []asaka.Column{asaka.TextColumn("name", "Name")},
		Fields:     []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
	})
	return p
}

type qcEnv struct {
	client *laraveltest.Client
	ctx    context.Context
}

func qcSetup(t *testing.T, queued bool, opts ...laraveltest.Option) *qcEnv {
	t.Helper()
	_, _, dialect := mbDriver(t)
	return qcSetupPanel(t, qcPanel(dialect, queued), opts...)
}

// qcCleanLocalExports removes, when the test ends, the files that the test made
// in the local export folder of the older path, and the folders left empty.
func qcCleanLocalExports(t *testing.T) {
	t.Helper()
	dir := filepath.Join("storage", "app", "private", "asaka-exports")
	had := map[string]bool{}
	entries, _ := os.ReadDir(dir)
	for _, f := range entries {
		had[f.Name()] = true
	}
	t.Cleanup(func() {
		entries, _ := os.ReadDir(dir)
		for _, f := range entries {
			if !had[f.Name()] {
				_ = os.Remove(filepath.Join(dir, f.Name()))
			}
		}
		for d := dir; d != "."; d = filepath.Dir(d) {
			_ = os.Remove(d) // only while empty
		}
	})
}

func qcSetupPanel(t *testing.T, p *asaka.Panel, opts ...laraveltest.Option) *qcEnv {
	t.Helper()
	qcCleanLocalExports(t)
	_, dsn, _ := mbDriver(t)
	all := append([]laraveltest.Option{laraveltest.RefreshDatabase, laraveltest.Env(pkEnv(dsn)), laraveltest.FakeDisk()}, opts...)
	c := laraveltest.New(t, pkOptions(p), all...)
	return &qcEnv{client: c, ctx: c.Context()}
}

// qcSetupWorker serves the panel on the database queue. The tables are made by
// hand and dropped at the end, not rolled back: DDL commits on MySQL, which
// would end the transaction of RefreshDatabase in the middle of the test.
func qcSetupWorker(t *testing.T) *qcEnv {
	t.Helper()
	_, _, dialect := mbDriver(t)
	return qcSetupManual(t, qcPanel(dialect, true), true)
}

func qcSetupManual(t *testing.T, p *asaka.Panel, database bool) *qcEnv {
	t.Helper()
	qcCleanLocalExports(t)
	_, dsn, _ := mbDriver(t)
	opts := []laraveltest.Option{laraveltest.Env(pkEnv(dsn)), laraveltest.FakeDisk()}
	if database {
		opts = append(opts, laraveltest.Queue("database"))
	}
	c := laraveltest.New(t, pkOptions(p), opts...)
	e := &qcEnv{client: c, ctx: c.Context()}
	drop := func() {
		for _, tbl := range []string{"pk_items", "qc_plain", "asaka_notifications", "jobs", "failed_jobs", "job_batches", "job_batch_jobs"} {
			_, _ = db.From(e.ctx).ExecContext(e.ctx, `DROP TABLE IF EXISTS `+tbl)
		}
	}
	drop()
	t.Cleanup(drop)
	if err := pkMigrations()[0].Run(e.ctx); err != nil {
		t.Fatalf("pk_items: %v", err)
	}
	conn := db.From(e.ctx)
	if _, err := conn.ExecContext(e.ctx, fmt.Sprintf(`CREATE TABLE qc_plain (id %s, name VARCHAR(190) NOT NULL, created_at TIMESTAMP NULL, updated_at TIMESTAMP NULL)`, pkIDColumn(conn))); err != nil {
		t.Fatalf("qc_plain: %v", err)
	}
	if database {
		if err := queue.CreateTables(e.ctx); err != nil {
			t.Fatalf("queue tables: %v", err)
		}
	}
	return e
}

func (e *qcEnv) as(user, tenant string) *webtest.Client {
	c := e.client.Client.WithoutRedirects().WithHeader("X-User", user)
	if tenant != "" {
		c = c.WithHeader("X-Tenant", tenant)
	}
	return c
}

func (e *qcEnv) importCSV(user, tenant, csv string) *webtest.Response {
	return e.as(user, tenant).PostJSON("/admin/pk-items/import-async", map[string]any{"csv": csv})
}

func (e *qcEnv) names(t *testing.T, tenant int64) []string {
	t.Helper()
	rows, err := db.From(e.ctx).QueryContext(e.ctx, fmt.Sprintf(`SELECT name FROM pk_items WHERE tenant_id = %d ORDER BY name`, tenant))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func (e *qcEnv) files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for f, err := range storage.Files(e.ctx, dir) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

func (e *qcEnv) notifications(t *testing.T, title string) int {
	t.Helper()
	var n int
	// The title is a constant of the tests: no placeholder, which differs by database.
	if err := db.From(e.ctx).QueryRowContext(e.ctx, fmt.Sprintf(`SELECT COUNT(*) FROM asaka_notifications WHERE recipient_id = '7' AND title = '%s'`, title)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 1
func TestQueuedCSVImportQueuesAJobThatCarriesThePathNotTheText(t *testing.T) {
	e := qcSetup(t, true)
	queued := queuetest.New(e.client)
	csv := "Name\nAlice-secret-body\nBob\n"

	e.importCSV("7", "1", csv).AssertAccepted()

	queued.AssertPushedTimes[asaka.ImportCSV](1)
	job := queued.Pushed[asaka.ImportCSV]()[0].Job
	payload, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "Alice") {
		t.Fatalf("the payload carries the CSV text: %s", payload)
	}
	if !strings.HasPrefix(job.Path, "asaka/imports/") || !strings.HasSuffix(job.Path, ".csv") {
		t.Fatalf("path = %q, want asaka/imports/<id>.csv", job.Path)
	}
	if job.Panel != "/admin" || job.Resource != "pk-items" || job.Recipient != "7" || job.Owner != "7" || job.TenantColumn != "tenant_id" {
		t.Fatalf("job = %+v", job)
	}
	e.client.Disk("local").AssertContents(job.Path, csv)
	if got := e.names(t, 1); len(got) != 0 {
		t.Fatalf("the request imported %v itself", got)
	}
}

// 2
func TestQueuedCSVImportJobImportsNotifiesAndDeletesTheFile(t *testing.T) {
	e := qcSetup(t, true)
	queued := queuetest.New(e.client)
	e.importCSV("7", "1", "Name\nAlice\nBob\n").AssertAccepted()
	job := queued.Pushed[asaka.ImportCSV]()[0].Job

	e.client.Attempt(job).AssertSucceeded()

	if got := strings.Join(e.names(t, 1), ","); got != "Alice,Bob" {
		t.Fatalf("tenant 1 has %q, want Alice,Bob", got)
	}
	if got := e.names(t, 2); len(got) != 0 {
		t.Fatalf("tenant 2 has %v: the job wrote outside its tenant", got)
	}
	if n := e.notifications(t, "Items Import Complete"); n != 1 {
		t.Fatalf("%d completion notifications, want 1", n)
	}
	e.client.Disk("local").AssertMissing(job.Path)
}

func TestQueuedCSVImportJobOnlyWritesItsOwnTenant(t *testing.T) {
	e := qcSetup(t, true)
	queued := queuetest.New(e.client)
	e.importCSV("7", "1", "Name\nOne\n").AssertAccepted()
	e.importCSV("8", "2", "Name\nTwo\n").AssertAccepted()
	jobs := queued.Pushed[asaka.ImportCSV]()
	if len(jobs) != 2 {
		t.Fatalf("%d jobs queued, want 2", len(jobs))
	}

	e.client.Attempt(jobs[0].Job).AssertSucceeded()

	if got := strings.Join(e.names(t, 1), ","); got != "One" {
		t.Fatalf("tenant 1 has %q", got)
	}
	if got := e.names(t, 2); len(got) != 0 {
		t.Fatalf("tenant 2 has %v before its own job ran", got)
	}
	e.client.Attempt(jobs[1].Job).AssertSucceeded()
	if got := strings.Join(e.names(t, 2), ","); got != "Two" {
		t.Fatalf("tenant 2 has %q", got)
	}
}

// 3
func TestQueuedCSVExportJobWritesToStorageAndTheRouteServesIt(t *testing.T) {
	e := qcSetup(t, true)
	pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
	pkSeed(t, e.client, PkItem{Name: "Theirs", TenantID: 2})
	queued := queuetest.New(e.client)

	res := e.as("7", "1").PostJSON("/admin/pk-items/export-async", nil).AssertAccepted()
	name := res.JSON[map[string]any]()["filename"].(string)
	queued.AssertPushedTimes[asaka.ExportCSV](1)
	job := queued.Pushed[asaka.ExportCSV]()[0].Job
	if job.Filename != name || job.TenantColumn != "tenant_id" {
		t.Fatalf("job = %+v, want file %s", job, name)
	}

	// Not ready yet: the sidecar is there, the file is not.
	e.as("7", "1").Get("/admin/exports/" + name).AssertNotFound()

	e.client.Attempt(job).AssertSucceeded()

	e.client.Disk("local").AssertExists("asaka/exports/" + name)
	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK()
	if !strings.Contains(got.Body, "Mine") || strings.Contains(got.Body, "Theirs") {
		t.Fatalf("download = %q, want only tenant 1's row", got.Body)
	}
	if ct := got.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if n := e.notifications(t, "Items Export Ready"); n != 1 {
		t.Fatalf("%d ready notifications, want 1", n)
	}

	e.as("8", "1").Get("/admin/exports/" + name).AssertNotFound() // another user
	e.as("7", "2").Get("/admin/exports/" + name).AssertNotFound() // another tenant
	e.as("7", "").Get("/admin/exports/" + name).AssertNotFound()  // no tenant
	e.as("7", "1").Get("/admin/exports/..%2Fsecret.csv").AssertNotFound()
}

// 4
func TestQueuedCSVImportWithRejectedRowsStillMakesTheErrorRowsCSV(t *testing.T) {
	e := qcSetup(t, true)
	queued := queuetest.New(e.client)
	e.importCSV("7", "1", "Name,Note\nAlice,ok\n,missing name\n").AssertAccepted()

	e.client.Attempt(queued.Pushed[asaka.ImportCSV]()[0].Job).AssertSucceeded()

	if got := strings.Join(e.names(t, 1), ","); got != "Alice" {
		t.Fatalf("tenant 1 has %q, want Alice", got)
	}
	var errName string
	for _, f := range e.files(t, "asaka/exports") {
		if strings.Contains(f, "-import-errors-") && strings.HasSuffix(f, ".csv") {
			errName = strings.TrimPrefix(f, "asaka/exports/")
		}
	}
	if errName == "" {
		t.Fatalf("no error-rows CSV in %v", e.files(t, "asaka/exports"))
	}
	got := e.as("7", "1").Get("/admin/exports/" + errName).AssertOK()
	if !strings.Contains(got.Body, "Line,Error,Name,Note") || !strings.Contains(got.Body, "missing name") {
		t.Fatalf("error CSV = %q", got.Body)
	}
	e.as("8", "1").Get("/admin/exports/" + errName).AssertNotFound()
	e.as("7", "2").Get("/admin/exports/" + errName).AssertNotFound()
	if n := e.notifications(t, "Items Import Complete"); n != 1 {
		t.Fatalf("%d notifications, want 1", n)
	}
}

// 5
func TestQueuedCSVFailedImportLandsInFailedJobsAndRunsOnce(t *testing.T) {
	e := qcSetupWorker(t)
	work := func() { e.client.Command("queue:work --stop-when-empty").AssertSuccessful() }

	// No header matches a field: the import stops, the user is told, the job fails.
	e.importCSV("7", "1", "Nope\nx\n").AssertAccepted()
	work()
	failed, err := queue.From(e.ctx).Failed().All(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || !strings.Contains(failed[0].Error, "could not parse CSV") || failed[0].Name() != "asaka.import_csv" {
		t.Fatalf("failed jobs = %+v, want 1 that names the parse error", failed)
	}
	if n := e.notifications(t, "Items Import Failed"); n != 1 {
		t.Fatalf("%d failure notifications, want 1", n)
	}
	// The CSV of a failed import is kept, so that a retry has a file to read.
	if files := e.files(t, "asaka/imports"); len(files) != 1 {
		t.Fatalf("the CSV of a failed import is %v, want it kept", files)
	}
	work()
	if failed, _ = queue.From(e.ctx).Failed().All(e.ctx); len(failed) != 1 {
		t.Fatalf("a second worker run made %d failed jobs, want 1", len(failed))
	}

	// A good file imports once, however often the worker runs.
	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()
	work()
	work()
	if got := strings.Join(e.names(t, 1), ","); got != "Alice" {
		t.Fatalf("tenant 1 has %q, want Alice once", got)
	}
	if n := e.notifications(t, "Items Import Complete"); n != 1 {
		t.Fatalf("%d completion notifications, want 1", n)
	}
}

// 6
func TestQueuedCSVNeedsThePackage(t *testing.T) {
	_, _, dialect := mbDriver(t)
	var msg any
	func() {
		defer func() { msg = recover() }()
		qcPanel(dialect, true).Mount(routing.New())
	}()
	if s, _ := msg.(string); !strings.Contains(s, "WithQueuedCSV needs asaka.Package") {
		t.Fatalf("Mount panicked with %v, want the WithQueuedCSV message", msg)
	}

	// The package starts, as often as it is asked to register.
	panel := qcPanel(dialect, true)
	for range 2 {
		app, err := pkBuild(pkOptions(panel))
		if err != nil {
			t.Fatalf("package with WithQueuedCSV: %v", err)
		}
		_ = app.Close()
	}
}

// 7
func TestPanelWithoutQueuedCSVKeepsTheGoroutinePath(t *testing.T) {
	e := qcSetup(t, false)
	queued := queuetest.New(e.client)

	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()

	queued.AssertNothingPushed()
	if files := e.files(t, "asaka"); len(files) != 0 {
		t.Fatalf("the older path used storage: %v", files)
	}
}

// The goroutine path wrote its notification and its export with SQL for
// PostgreSQL only, so on MySQL the user never heard back and the file was never made.
func TestGoroutinePathNotifiesAndExportsOnEveryDriver(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, false)
	p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }
	e := qcSetupPanel(t, p)
	pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
	pkSeed(t, e.client, PkItem{Name: "Theirs", TenantID: 2})

	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()
	if got := strings.Join(e.names(t, 1), ","); got != "Alice,Mine" {
		t.Fatalf("tenant 1 has %q, want Alice,Mine", got)
	}
	if n := e.notifications(t, "Items Import Complete"); n != 1 {
		t.Fatalf("%d import notifications, want 1", n)
	}

	name := e.as("7", "1").PostJSON("/admin/pk-items/export-async", nil).AssertAccepted().JSON[map[string]any]()["filename"].(string)
	// The older path writes under the working directory; clean up what the test made.
	dir := filepath.Join("storage", "app", "private", "asaka-exports")
	t.Cleanup(func() {
		_ = os.Remove(filepath.Join(dir, name))
		_ = os.Remove(filepath.Join(dir, name+".owner.json"))
		for d := dir; d != "."; d = filepath.Dir(d) {
			_ = os.Remove(d) // only while empty
		}
	})
	if n := e.notifications(t, "Items Export Ready"); n != 1 {
		t.Fatalf("%d export notifications, want 1", n)
	}
	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK()
	if !strings.Contains(got.Body, "Mine") || !strings.Contains(got.Body, "Alice") || strings.Contains(got.Body, "Theirs") {
		t.Fatalf("download = %q, want tenant 1's rows only", got.Body)
	}
}

func TestQueuedCSVJobsKeepTheTimeoutOfTheGoroutinePath(t *testing.T) {
	for name, got := range map[string]queue.Options{
		"import": asaka.ImportCSV{}.JobOptions(),
		"export": asaka.ExportCSV{}.JobOptions(),
	} {
		if got.Timeout != 2*time.Minute || got.Tries != 1 {
			t.Fatalf("%s options = %+v, want a 2 minute timeout and one try", name, got)
		}
	}
}

// A notification that cannot be stored after the commit is logged, and is not
// an error of the job: a person who retried it from failed_jobs would import
// the rows a second time.
func TestQueuedCSVNotificationFailureAfterCommitIsNotAJobError(t *testing.T) {
	e := qcSetupWorker(t)
	conn := db.From(e.ctx)
	// A table of the name, without the columns that the insert writes.
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS asaka_notifications`,
		fmt.Sprintf(`CREATE TABLE asaka_notifications (id %s, recipient_id VARCHAR(191) NOT NULL DEFAULT '')`, pkIDColumn(conn)),
	} {
		if _, err := conn.ExecContext(e.ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()
	e.client.Command("queue:work --stop-when-empty").AssertSuccessful()
	e.client.Command("queue:work --stop-when-empty").AssertSuccessful()

	if failed, err := queue.From(e.ctx).Failed().All(e.ctx); err != nil || len(failed) != 0 {
		t.Fatalf("failed jobs = %+v, err = %v, want none", failed, err)
	}
	if got := strings.Join(e.names(t, 1), ","); got != "Alice" {
		t.Fatalf("tenant 1 has %q, want Alice once", got)
	}
	if files := e.files(t, "asaka/imports"); len(files) != 0 {
		t.Fatalf("the CSV stays in storage: %v", files)
	}
}

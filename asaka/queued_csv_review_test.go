package asaka_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/storage"
)

func (e *qcEnv) work() { e.client.Command("queue:work --stop-when-empty").AssertSuccessful() }

func (e *qcEnv) failedJobs(t *testing.T) int {
	t.Helper()
	failed, err := queue.From(e.ctx).Failed().All(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	return len(failed)
}

func (e *qcEnv) notificationsOf(t *testing.T, user, title string) int {
	t.Helper()
	var n int
	q := `SELECT COUNT(*) FROM asaka_notifications WHERE recipient_id = '` + user + `' AND title = '` + title + `'`
	if err := db.From(e.ctx).QueryRowContext(e.ctx, q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 1: a tenant id above 2^53 is exact on the queue.
func TestQueuedCSVCarriesALargeTenantIdExactly(t *testing.T) {
	e := qcSetupWorker(t)
	big := int64(1<<53 + 1)
	near := big - 1 // the float64 of big
	pkSeed(t, e.client, PkItem{Name: "Big", TenantID: big})
	pkSeed(t, e.client, PkItem{Name: "Near", TenantID: near})
	tenant := strconv.FormatInt(big, 10)

	name := e.as("7", tenant).PostJSON("/admin/pk-items/export-async", nil).AssertAccepted().JSON[map[string]any]()["filename"].(string)
	e.importCSV("7", tenant, "Name\nNew\n").AssertAccepted()
	e.work()

	got := e.as("7", tenant).Get("/admin/exports/" + name).AssertOK()
	if !strings.Contains(got.Body, "Big") || strings.Contains(got.Body, "Near") {
		t.Fatalf("export = %q, want only the rows of tenant %d", got.Body, big)
	}
	if got := strings.Join(e.names(t, big), ","); got != "Big,New" {
		t.Fatalf("tenant %d has %q, want Big,New", big, got)
	}
	if got := strings.Join(e.names(t, near), ","); got != "Near" {
		t.Fatalf("tenant %d has %q, want Near", near, got)
	}
}

func TestQueuedCSVRefusesATenantValueItCannotCarry(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	p.WithTenantScope("tenant_id", func(context.Context) (any, bool) { return 1.5, true })
	e := qcSetupPanel(t, p)
	queued := queuetest.New(e.client)

	e.importCSV("7", "1", "Name\nAlice\n").AssertStatus(500)
	e.as("7", "1").PostJSON("/admin/pk-items/export-async", nil).AssertStatus(500)

	queued.AssertNothingPushed()
	if files := e.files(t, "asaka"); len(files) != 0 {
		t.Fatalf("a refused request left %v in storage", files)
	}
}

// 2: the unique check of a queued import is scoped to the tenant of the job.
func TestQueuedCSVUniqueCheckUsesTheTenantOfTheJob(t *testing.T) {
	e := qcSetup(t, true)
	pkSeed(t, e.client, PkItem{Name: "Dup", TenantID: 2})
	queued := queuetest.New(e.client)

	e.importCSV("7", "1", "Name\nDup\n").AssertAccepted()
	e.client.Attempt(queued.Pushed[asaka.ImportCSV]()[0].Job).AssertSucceeded()
	if got := strings.Join(e.names(t, 1), ","); got != "Dup" {
		t.Fatalf("tenant 1 has %q: its import was refused for a name of tenant 2", got)
	}

	e.importCSV("7", "1", "Name\nDup\n").AssertAccepted()
	e.client.Attempt(queued.Pushed[asaka.ImportCSV]()[1].Job).AssertSucceeded()
	if got := strings.Join(e.names(t, 1), ","); got != "Dup" {
		t.Fatalf("tenant 1 has %q, want the name once", got)
	}
	found := false
	for _, f := range e.files(t, "asaka/exports") {
		found = found || strings.Contains(f, "-import-errors-")
	}
	if !found {
		t.Fatal("the second Dup of tenant 1 was not reported in an error-rows CSV")
	}
}

// 3: on the sync connection the job runs inside the request.
func TestQueuedCSVOnTheSyncConnectionAnswers202WhenTheJobFails(t *testing.T) {
	e := qcSetup(t, true)

	e.importCSV("7", "1", "Nope\nx\n").AssertAccepted()
	if n := e.notifications(t, "Items Import Failed"); n != 1 {
		t.Fatalf("%d failure notifications, want 1", n)
	}

	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()
	if got := strings.Join(e.names(t, 1), ","); got != "Alice" {
		t.Fatalf("tenant 1 has %q, want Alice", got)
	}
}

// 4: a failed import keeps its CSV, so a retry can work; old files are cleaned.
func TestQueuedCSVRetryAfterAFailureImports(t *testing.T) {
	e := qcSetupWorker(t)

	e.importCSV("7", "1", "Nope\nx\n").AssertAccepted()
	e.work()
	if n := e.failedJobs(t); n != 1 {
		t.Fatalf("%d failed jobs, want 1", n)
	}
	files := e.files(t, "asaka/imports")
	if len(files) != 1 {
		t.Fatalf("the CSV of the failed import is gone: %v", files)
	}

	// The cause is fixed (here: the file is), and a person retries the job.
	if err := storage.Put(e.ctx, files[0], []byte("Name\nAlice\n")); err != nil {
		t.Fatal(err)
	}
	e.client.Command("queue:retry all").AssertSuccessful()
	e.work()

	if got := strings.Join(e.names(t, 1), ","); got != "Alice" {
		t.Fatalf("tenant 1 has %q, want Alice after the retry", got)
	}
	if files := e.files(t, "asaka/imports"); len(files) != 0 {
		t.Fatalf("the CSV stays after the import worked: %v", files)
	}
}

func TestQueuedCSVCleanupDeletesOldFilesOnly(t *testing.T) {
	e := qcSetup(t, true)
	old := []string{"asaka/imports/" + strings.Repeat("a", 32) + ".csv", "asaka/exports/old.csv", "asaka/exports/old.csv.owner.json"}
	fresh := []string{"asaka/imports/" + strings.Repeat("b", 32) + ".csv", "asaka/exports/new.csv", "asaka/exports/new.csv.owner.json"}
	for _, f := range old {
		if err := storage.Put(e.ctx, f, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	cutoff := time.Now()
	time.Sleep(50 * time.Millisecond)
	for _, f := range fresh {
		if err := storage.Put(e.ctx, f, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}

	if err := asaka.CleanupQueuedCSV(e.ctx, cutoff); err != nil {
		t.Fatal(err)
	}
	for _, f := range old {
		e.client.Disk("local").AssertMissing(f)
	}
	for _, f := range fresh {
		e.client.Disk("local").AssertExists(f)
	}

	out := e.client.Command("schedule:list").AssertSuccessful()
	if !strings.Contains(out.Stdout+out.Stderr, "asaka-csv-cleanup") {
		t.Fatalf("schedule:list lacks the cleanup:\n%s%s", out.Stdout, out.Stderr)
	}
}

func TestPanelWithoutQueuedCSVSchedulesNoCleanup(t *testing.T) {
	e := qcSetup(t, false)
	out := e.client.Command("schedule:list")
	if strings.Contains(out.Stdout+out.Stderr, "asaka-csv-cleanup") {
		t.Fatal("a panel without WithQueuedCSV scheduled the cleanup")
	}
}

// 5: a queued panel still serves an export that an older version wrote locally.
func TestQueuedCSVPanelServesAnOlderLocalExport(t *testing.T) {
	e := qcSetup(t, true)
	dir := filepath.Join("storage", "app", "private", "asaka-exports")
	name := "pk-items-20261101-000000-" + strings.Repeat("c", 32) + ".csv"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Remove(filepath.Join(dir, name))
		_ = os.Remove(filepath.Join(dir, name+".owner.json"))
		for d := dir; d != "."; d = filepath.Dir(d) {
			_ = os.Remove(d)
		}
	})
	if err := os.WriteFile(filepath.Join(dir, name), []byte("ID,Name\n1,Local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".owner.json"), []byte(`{"owner":"7","tenant":"1","has_tenant":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK()
	if !strings.Contains(got.Body, "Local") {
		t.Fatalf("download = %q", got.Body)
	}
	e.as("8", "1").Get("/admin/exports/" + name).AssertNotFound()
	e.as("7", "2").Get("/admin/exports/" + name).AssertNotFound()
}

// 6: a job whose payload was changed does not touch storage or the tenant.
func TestQueuedCSVJobRefusesAForgedPayload(t *testing.T) {
	e := qcSetup(t, true)
	queued := queuetest.New(e.client)
	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()
	good := queued.Pushed[asaka.ImportCSV]()[0].Job
	if err := storage.Put(e.ctx, "asaka/secret.txt", []byte("secret")); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"asaka/secret.txt", "asaka/imports/../secret.txt", "asaka/imports/short.csv", "../x.csv"} {
		bad := good
		bad.Path = path
		e.client.Attempt(bad).AssertFailed()
	}
	e.client.Disk("local").AssertExists("asaka/secret.txt")
	e.client.Disk("local").AssertExists(good.Path)

	other := good
	other.TenantColumn = "name"
	e.client.Attempt(other).AssertFailed()
	e.client.Disk("local").AssertExists(good.Path)
	if got := e.names(t, 1); len(got) != 0 {
		t.Fatalf("a refused job wrote %v", got)
	}

	e.as("7", "1").PostJSON("/admin/pk-items/export-async", nil).AssertAccepted()
	exp := queued.Pushed[asaka.ExportCSV]()[0].Job
	exp.TenantColumn = "name"
	e.client.Attempt(exp).AssertFailed()

	e.client.Attempt(good).AssertSucceeded()
}

// 7: a job that cannot find its panel still tells the user.
func TestQueuedCSVJobWithoutItsPanelNotifiesTheUser(t *testing.T) {
	e := qcSetup(t, true)
	queued := queuetest.New(e.client)
	e.importCSV("7", "1", "Name\nAlice\n").AssertAccepted()
	e.as("7", "1").PostJSON("/admin/pk-items/export-async", nil).AssertAccepted()
	imp := queued.Pushed[asaka.ImportCSV]()[0].Job
	exp := queued.Pushed[asaka.ExportCSV]()[0].Job
	imp.Panel, exp.Panel = "/gone", "/gone"

	e.client.Attempt(imp).AssertFailed()
	e.client.Attempt(exp).AssertFailed()

	if n := e.notificationsOf(t, "7", "CSV Import Failed"); n != 1 {
		t.Fatalf("%d import failure notifications, want 1", n)
	}
	if n := e.notificationsOf(t, "7", "CSV Export Failed"); n != 1 {
		t.Fatalf("%d export failure notifications, want 1", n)
	}
	e.client.Disk("local").AssertExists(imp.Path) // kept, so a retry can work
	e.client.Disk("local").AssertMissing("asaka/exports/" + exp.Filename + ".owner.json")
}

// 9: the import of a Resource with no Model wrote with SQL for PostgreSQL only.
func TestAsyncImportWithoutAModelWorksOnEveryDriver(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, false)
	p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }
	e := qcSetupManual(t, p, false)

	e.as("7", "1").PostJSON("/admin/plain/import-async", map[string]any{"csv": "Name\nAlice\nBob\n"}).AssertAccepted()

	var n int
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT COUNT(*) FROM qc_plain`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("qc_plain has %d rows (err %v), want 2", n, err)
	}
	if got := e.notificationsOf(t, "7", "Plain Import Complete"); got != 1 {
		t.Fatalf("%d notifications, want 1", got)
	}
}

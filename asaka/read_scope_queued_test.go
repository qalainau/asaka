package asaka_test

import (
	"context"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"
)

// QcUser is the user of the Scope of the queued export tests: Hide is a name
// that it may not read.
type QcUser struct {
	ID   int64
	Hide string
}

// qcBadArg is a type that a queue payload cannot carry as a Scope argument.
type qcBadArg string

func qcScopedPanel(dialect asaka.Dialect, queued bool, scope func(context.Context, *QcUser, *model.Builder[PkItem]) *model.Builder[PkItem]) *asaka.Panel {
	p := qcPanel(dialect, queued)
	p.Resources[0].Policy = asaka.ModelPolicy(asaka.Abilities[PkItem, QcUser]{Scope: scope})
	return p
}

func qcScopeByName(_ context.Context, u *QcUser, q *model.Builder[PkItem]) *model.Builder[PkItem] {
	return q.WhereRaw("name <> ? AND id > ?", u.Hide, int64(0))
}

func (e *qcEnv) asScoped(user *QcUser, tenant string) *laraveltest.Client {
	return e.client.ActingAs(user).WithoutRedirects().WithHeader("X-User", "7").WithHeader("X-Tenant", tenant)
}

func qcPost(c *laraveltest.Client, path string) *webtest.Response { return c.PostJSON(path, nil) }

// The job of a queued export carries the Scope that the user had when asking, as SQL and typed arguments.
func TestReadScopeTravelsWithAQueuedExport(t *testing.T) {
	_, _, dialect := mbDriver(t)
	e := qcSetupPanel(t, qcScopedPanel(dialect, true, qcScopeByName))
	pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
	pkSeed(t, e.client, PkItem{Name: "Theirs", TenantID: 1})
	pkSeed(t, e.client, PkItem{Name: "Other tenant", TenantID: 2})
	queued := queuetest.New(e.client)

	res := qcPost(e.asScoped(&QcUser{ID: 1, Hide: "Theirs"}, "1"), "/admin/pk-items/export-async").AssertAccepted()
	name := res.JSON[map[string]any]()["filename"].(string)
	queued.AssertPushedTimes[asaka.ExportCSV](1)
	job := queued.Pushed[asaka.ExportCSV]()[0].Job
	if !job.HasScope || job.ScopeSQL == "" || len(job.ScopeArgs) != 2 || job.ScopeArgs[0].Type != "string" || job.ScopeArgs[1].Type != "int" {
		t.Fatalf("the job carries %+v, want the SQL of the Scope and a string and an int argument", job)
	}
	e.client.Attempt(job).AssertSucceeded()

	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK()
	if !strings.Contains(got.Body, "Mine") || strings.Contains(got.Body, "Theirs") || strings.Contains(got.Body, "Other tenant") {
		t.Fatalf("download = %q, want only Mine", got.Body)
	}
}

// A Scope with an argument that a queue cannot carry is refused with an error on screen and the type in the log, not run without its Scope.
func TestReadScopeWithAnArgumentAQueueCannotCarryIsRefused(t *testing.T) {
	_, _, dialect := mbDriver(t)
	bad := func(_ context.Context, u *QcUser, q *model.Builder[PkItem]) *model.Builder[PkItem] {
		return q.WhereRaw("name <> ?", qcBadArg(u.Hide))
	}
	e := qcSetupPanel(t, qcScopedPanel(dialect, true, bad))
	pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
	queued := queuetest.New(e.client)
	buf := capturedLog(t)

	res := qcPost(e.asScoped(&QcUser{ID: 1, Hide: "Theirs"}, "1"), "/admin/pk-items/export-async")
	if res.Status != 422 || !strings.Contains(res.Body, "Scope") {
		t.Fatalf("status %d, body %s, want a 422 that names the Scope", res.Status, res.Body)
	}
	queued.AssertNothingPushed()
	if !strings.Contains(buf.String(), "qcBadArg") {
		t.Fatalf("the log lacks the type of the argument: %s", buf)
	}
	if files := e.files(t, "asaka/exports"); len(files) != 0 {
		t.Fatalf("a refused export left %v", files)
	}
}

// The older path (a goroutine) narrows its export by the same Scope.
func TestReadScopeNarrowsTheGoroutineExport(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcScopedPanel(dialect, false, qcScopeByName)
	p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }
	e := qcSetupPanel(t, p)
	pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
	pkSeed(t, e.client, PkItem{Name: "Theirs", TenantID: 1})

	name := qcPost(e.asScoped(&QcUser{ID: 1, Hide: "Theirs"}, "1"), "/admin/pk-items/export-async").AssertAccepted().JSON[map[string]any]()["filename"].(string)
	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK()
	if !strings.Contains(got.Body, "Mine") || strings.Contains(got.Body, "Theirs") {
		t.Fatalf("download = %q, want only Mine", got.Body)
	}
}

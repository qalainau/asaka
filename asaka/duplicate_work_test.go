package asaka_test

import (
	"context"
	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/queuetest"
	"sync"
	"testing"
)

func TestDuplicateQueuedAction(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue()
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	apiSeed(t, c, 2, "Beta")
	jobs := queuetest.New(c)
	request := func(ids []int, note string) map[string]any {
		return map[string]any{"ids": ids, "data": map[string]any{"note": note}}
	}
	first := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", request([]int{1}, "a")).AssertStatus(202).JSON[map[string]any]()["run"].(map[string]any)
	second := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", request([]int{1}, "different form")).AssertStatus(409).JSON[map[string]any]()["run"].(map[string]any)
	if first["id"] != second["id"] {
		t.Fatal(first, second)
	}
	c.AssertDatabaseCount("asaka_action_runs", 1)
	c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", request([]int{2}, "a")).AssertStatus(202)
	c.WithToken("other").PostJSON("/api/admin/docs/actions/touch", request([]int{1}, "a")).AssertStatus(202)
	c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertSucceeded()
	c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", request([]int{1}, "a")).AssertStatus(202)
}

func TestDuplicateBackgroundExport(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, queued := range []bool{false, true} {
		t.Run(map[bool]string{false: "goroutine", true: "queue"}[queued], func(t *testing.T) {
			var run func(context.Context)
			c := mcpClient(t, func(p *asaka.Panel) {
				p.Resources[0].Policy = asaka.Policy{}
				if queued {
					p.WithQueuedCSV()
				} else {
					p.AsyncRunner = func(_ context.Context, fn func(context.Context)) { run = fn }
				}
			})
			c.Command("migrate").AssertSuccessful()
			jobs := queuetest.New(c)
			c.PostJSON("/admin/docs/export-async?search=Alpha", map[string]any{}).AssertStatus(202)
			c.PostJSON("/admin/docs/export-async?search=Alpha", map[string]any{}).AssertStatus(409)
			c.PostJSON("/admin/docs/export-async?search=Beta", map[string]any{}).AssertStatus(202)
			if queued {
				pushed := jobs.Pushed[asaka.ExportCSV]()
				if len(pushed) != 2 {
					t.Fatal(pushed)
				}
				c.Attempt(pushed[0].Job).AssertSucceeded()
				bad := pushed[1].Job
				bad.Resource = "missing"
				c.Attempt(bad).AssertFailed()
				c.PostJSON("/admin/docs/export-async?search=Beta", map[string]any{}).AssertStatus(202)
				c.PostJSON("/admin/docs/export-async?search=Alpha", map[string]any{}).AssertStatus(202)
			} else {
				// Cancellation fails the held export and must still release its lock.
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				run(ctx)
				c.PostJSON("/admin/docs/export-async?search=Beta", map[string]any{}).AssertStatus(202)
			}
		})
	}
}

func TestDuplicateQueuedActionConcurrent(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue()
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	jobs := queuetest.New(c)
	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make(chan int, 2)
	for range 2 {
		wg.Go(func() {
			<-start
			codes <- c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}, "data": map[string]any{"note": "a"}}).Status
		})
	}
	close(start)
	wg.Wait()
	close(codes)
	accepted, refused := 0, 0
	for code := range codes {
		if code == 202 {
			accepted++
		}
		if code == 409 {
			refused++
		}
	}
	if accepted != 1 || refused != 1 {
		t.Fatalf("accepted=%d refused=%d", accepted, refused)
	}
	c.AssertDatabaseCount("asaka_action_runs", 1)
	if len(jobs.Pushed[asaka.RunAction]()) != 1 {
		t.Fatal("duplicate dispatch")
	}
}

func TestDuplicateQueuedActionWeb(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue()
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	jobs := queuetest.New(c)
	payload := map[string]any{"ids": []int{1}, "data": map[string]any{"note": "ok"}}
	c.WithoutRedirects().PostJSON("/admin/docs/actions/touch", payload).AssertStatus(302)
	c.WithoutRedirects().PostJSON("/admin/docs/actions/touch", payload).AssertStatus(302).AssertSessionHas("flash", "This action is already running for these records.")
	c.AssertDatabaseCount("asaka_action_runs", 1)
	if len(jobs.Pushed[asaka.RunAction]()) != 1 {
		t.Fatal("duplicate dispatch")
	}
}

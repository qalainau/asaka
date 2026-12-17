package asaka_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go.laravel.com/auth"
	"go.laravel.com/queuetest"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

func TestQueuedActionSyncAcceptance(t *testing.T) {
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(ctx context.Context, row map[string]any, data map[string]any) error {
			calls++
			_, err := db.From(ctx).ExecContext(ctx, `UPDATE rs_docs SET title = 'Touched' WHERE id = ?`, row["id"])
			return err
		}).WithQueue().WithAuthorize(func(_ *web.Request, rec map[string]any) bool { return rec["title"] != "Refuse" })}
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	apiSeed(t, c, 2, "Refuse")
	out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1, 2, 99}}).AssertStatus(202).JSON[map[string]any]()
	run := out["run"].(map[string]any)
	if run["status"] != "queued" || run["total"] != float64(3) {
		t.Fatalf("run=%v calls=%d", run, calls)
	}
	status := c.WithToken("test").Get(run["status_url"].(string)).AssertOK().JSON[map[string]any]()["run"].(map[string]any)
	if calls != 1 || status["status"] != "done" || status["done"] != float64(1) || status["rejected"] != float64(1) || status["skipped"] != float64(1) {
		t.Fatal(status)
	}
	c.WithToken("other").Get(run["status_url"].(string)).AssertStatus(404)
	c.WithToken("test").WithHeader("X-Asaka-Tenant", "2").Get(run["status_url"].(string)).AssertStatus(404)
}

func TestAssistantPageWithoutModel(t *testing.T) {
	model := &scriptedAssistant{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.WithAssistant(asaka.AssistantConfig{Model: model})
	})
	apiSeed(t, c, 1, "Alpha")
	apiSeed(t, c, 2, "Beta")
	out := c.PostJSON("/admin/assistant/page", map[string]any{"tool": "docs_list", "input": json.RawMessage(`{"page":2,"per_page":1,"sort":"id","dir":"asc"}`)}).AssertOK().JSON[map[string]any]()
	display := out["display"].(map[string]any)
	if display["page"] != float64(2) || display["per_page"] != float64(1) || display["last_page"] != float64(2) || len(model.requests) != 0 {
		t.Fatal(display, model.requests)
	}
	if display["rows"].([]any)[0].(map[string]any)["title"] != "Beta" {
		t.Fatal(display)
	}
	for _, tool := range []string{"private_list", "docs_touch", "docs_get"} {
		c.PostJSON("/admin/assistant/page", map[string]any{"tool": tool, "input": map[string]any{}}).AssertStatus(404)
	}
	c.PostJSON("/admin/assistant/page", map[string]any{"tool": "docs_list", "input": map[string]any{"page": 0}}).AssertStatus(422)
}

func TestQueuedActionWorkerRechecksAndRollsBack(t *testing.T) {
	for _, mode := range []string{"deleted", "trashed", "disabled", "tenant", "cancel", "stop", "reject", "panic"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				res := p.Resources[0]
				res.Policy = asaka.Policy{}
				res.SoftDeletes = true
				a := asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(ctx context.Context, rec, data map[string]any) error {
					calls++
					if _, err := db.From(ctx).ExecContext(ctx, `UPDATE rs_docs SET title = 'Changed' WHERE id = ?`, rec["id"]); err != nil {
						return err
					}
					if mode == "stop" {
						return errors.New("failure")
					}
					if mode == "reject" {
						return asaka.Reject("Refused by callback")
					}
					if mode == "panic" {
						panic("callback panic")
					}
					return nil
				}).WithQueue()
				a.Disabled = func(row map[string]any) bool { return row["title"] == "Disabled" }
				if mode == "stop" {
					a = a.StopOnFailure()
				}
				res.BulkActions = []asaka.Action{a}
			})
			c.Command("migrate").AssertSuccessful()
			jobs := queuetest.New(c)
			apiSeed(t, c, 1, "One")
			apiSeed(t, c, 2, "Two")
			out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1, 2}}).AssertStatus(202).JSON[map[string]any]()
			run := out["run"].(map[string]any)
			if calls != 0 {
				t.Fatal("ran before job")
			}
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := db.From(c.Context()).ExecContext(c.Context(), q, args...); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "deleted":
				exec(`DELETE FROM rs_docs WHERE id = 1`)
			case "trashed":
				exec(`UPDATE rs_docs SET deleted_at = CURRENT_TIMESTAMP WHERE id = 1`)
			case "disabled":
				exec(`UPDATE rs_docs SET title = 'Disabled' WHERE id = 1`)
			case "tenant":
				exec(`UPDATE rs_docs SET tenant_id = 2 WHERE id = 1`)
			case "cancel":
				c.WithToken("other").PostJSON(run["status_url"].(string)+"/cancel", map[string]any{}).AssertStatus(404)
				c.WithToken("test").PostJSON(run["status_url"].(string)+"/cancel", map[string]any{}).AssertOK()
			}
			pushed := jobs.Pushed[asaka.RunAction]()
			if len(pushed) != 1 {
				t.Fatal(pushed)
			}
			c.Attempt(pushed[0].Job).AssertSucceeded()
			status := c.WithToken("test").Get(run["status_url"].(string)).AssertOK().JSON[map[string]any]()["run"].(map[string]any)
			switch mode {
			case "cancel":
				if status["status"] != "cancelled" || status["skipped"] != float64(2) || calls != 0 {
					t.Fatal(status, calls)
				}
			case "disabled":
				if status["rejected"] != float64(1) || status["done"] != float64(1) {
					t.Fatal(status)
				}
			case "stop":
				if status["failed"] != float64(1) || status["skipped"] != float64(1) || calls != 1 {
					t.Fatal(status, calls)
				}
			case "reject":
				if status["rejected"] != float64(2) {
					t.Fatal(status)
				}
			case "panic":
				if status["failed"] != float64(2) {
					t.Fatal(status)
				}
			default:
				if status["skipped"] != float64(1) || status["done"] != float64(1) {
					t.Fatal(status)
				}
			}
			if mode == "stop" || mode == "reject" || mode == "panic" {
				c.AssertDatabaseHas("rs_docs", db.Values{"id": 1, "title": "One"})
			}
			// A duplicate delivery must not execute the callback a second time.
			before := calls
			c.Attempt(pushed[0].Job).AssertSucceeded()
			if calls != before {
				t.Fatal("duplicate execution")
			}
		})
	}
}

func TestQueuedActionMCPAndAssistant(t *testing.T) {
	model := &scriptedAssistant{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue()
		p.WithAssistant(asaka.AssistantConfig{Model: model})
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	result := mcpCall(t, c.WithToken("test"), "docs_touch", map[string]any{"ids": []int{1}, "versions": map[string]string{"1": mcpGetVersion(t, c.WithToken("test"), 1)}, "data": map[string]any{"note": "ok"}})
	if result["isError"] == true {
		t.Fatal(result)
	}
	queued := result["structuredContent"].(map[string]any)
	if queued["status"] != "queued" || queued["run_id"] == nil {
		t.Fatal(queued)
	}
	result = mcpCall(t, c.WithToken("test"), "action_runs_get", map[string]any{"id": queued["run_id"]})
	if result["isError"] == true || result["structuredContent"].(map[string]any)["run"].(map[string]any)["done"] != float64(1) {
		t.Fatal(result)
	}
	if mcpCall(t, c.WithToken("other"), "action_runs_get", map[string]any{"id": queued["run_id"]})["isError"] != true {
		t.Fatal("other owner read run")
	}
	// Session assistant resolves the same resource without API credentials.
	model.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "q", Name: "docs_touch", Input: json.RawMessage(fmt.Sprintf(`{"ids":[1],"versions":{"1":%q},"data":{"note":"ok"}}`, mcpGetVersion(t, c.WithToken("test"), 1)))}}}}
	out := c.PostJSON("/admin/assistant", map[string]any{"message": "Touch it"}).AssertOK().JSON[map[string]any]()
	display := out["items"].([]any)[2].(map[string]any)["results"].([]any)[0].(map[string]any)["display"].(map[string]any)
	if display["kind"] != "run" || display["status_url"] != "/admin/action-runs/"+display["run_id"].(string) {
		t.Fatal(display)
	}
}

func TestQueuedActionNothingPending(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue().WithAuthorize(func(*web.Request, map[string]any) bool { return false })
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	jobs := queuetest.New(c)
	c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}, "data": map[string]any{"note": "ok"}}).AssertOK().AssertSee(`"rejected":1`)
	jobs.AssertNothingPushed()
	c.AssertDatabaseCount("asaka_action_runs", 0)
}

func TestQueuedActionSessionAndConfirm(t *testing.T) {
	model := &scriptedAssistant{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.NotificationRecipient = func(r *web.Request) string { return r.Header.Get("X-User") }
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue().WithConfirm("Review?")
		p.WithAssistant(asaka.AssistantConfig{Model: model})
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "Alpha")
	jobs := queuetest.New(c)
	c.WithHeader("X-User", "one").WithoutRedirects().PostJSON("/admin/docs/actions/touch", map[string]any{"ids": []int{1}, "data": map[string]any{"note": "ok"}}).AssertStatus(302)
	pushed := jobs.Pushed[asaka.RunAction]()
	if len(pushed) != 1 {
		t.Fatal(pushed)
	}
	url := "/admin/action-runs/" + pushed[0].Job.Run
	c.WithHeader("X-User", "one").Get(url).AssertOK()
	c.WithHeader("X-User", "two").Get(url).AssertStatus(404)
	c.WithHeader("X-User", "two").PostJSON(url+"/cancel", map[string]any{}).AssertStatus(404)
	c.PostJSON("/admin/tenant/switch", map[string]any{"tenant_id": "2"})
	c.WithHeader("X-User", "one").Get(url).AssertStatus(404)
	c.WithHeader("X-User", "one").PostJSON(url+"/cancel", map[string]any{}).AssertStatus(404)
	c.PostJSON("/admin/tenant/switch", map[string]any{"tenant_id": "1"})
	c.WithHeader("X-User", "one").PostJSON(url+"/cancel", map[string]any{}).AssertOK()
	c.Attempt(pushed[0].Job).AssertSucceeded() // Cancellation becomes final when the worker observes it.
	version := mcpGetVersion(t, c.WithToken("test"), 1)
	input := json.RawMessage(fmt.Sprintf(`{"ids":[1],"versions":{"1":%q},"data":{"note":"ok"}}`, version))
	model.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "q", Name: "docs_touch", Input: input}}}}
	out := c.WithHeader("X-User", "one").PostJSON("/admin/assistant", map[string]any{"message": "Touch"}).AssertOK().JSON[map[string]any]()
	card := out["items"].([]any)[2].(map[string]any)["results"].([]any)[0].(map[string]any)["display"].(map[string]any)
	if card["kind"] != "confirm" {
		t.Fatal(card)
	}
	event := c.WithHeader("X-User", "one").PostJSON("/admin/assistant/confirm", map[string]any{"tool": "docs_touch", "input": input, "confirmation": card["confirmation"]}).AssertOK().JSON[map[string]any]()["item"].(map[string]any)
	if event["status"] != "queued" || event["display"].(map[string]any)["kind"] != "run" {
		t.Fatal(event)
	}
}

func TestQueuedActionJobValidationAndProgress(t *testing.T) {
	for _, mode := range []string{"removed", "bad_id", "progress", "cancel_running"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			var panel *asaka.Panel
			c := mcpClient(t, func(p *asaka.Panel) {
				panel = p
				p.Resources[0].Policy = asaka.Policy{}
				p.Resources[0].BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(ctx context.Context, rec, data map[string]any) error {
					calls++
					var done int
					if calls == 51 {
						if err := db.From(ctx).QueryRowContext(ctx, `SELECT done FROM asaka_action_runs LIMIT 1`).Scan(&done); err != nil {
							return err
						}
						if done != 50 {
							return fmt.Errorf("counts not saved: %d", done)
						}
					}
					if mode == "cancel_running" {
						_, err := db.From(ctx).ExecContext(ctx, `UPDATE asaka_action_runs SET cancel_requested = TRUE`)
						return err
					}
					return nil
				}).WithQueue()}
			})
			c.Command("migrate").AssertSuccessful()
			jobs := queuetest.New(c)
			ids := []int{}
			n := 1
			if mode == "progress" {
				n = 105
			}
			if mode == "cancel_running" {
				n = 3
			}
			for i := 1; i <= n; i++ {
				apiSeed(t, c, i, fmt.Sprint(i))
				ids = append(ids, i)
			}
			out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": ids}).AssertStatus(202).JSON[map[string]any]()
			run := out["run"].(map[string]any)
			job := jobs.Pushed[asaka.RunAction]()[0].Job
			switch mode {
			case "removed":
				panel.Resources[0].BulkActions[0] = asaka.NewAction("touch", "Touch")
				c.Attempt(job).AssertFailed()
			case "bad_id":
				c.Attempt(asaka.RunAction{Run: "../../bad"}).AssertFailed()
			default:
				c.Attempt(job).AssertSucceeded()
			}
			result := c.WithToken("test").Get(run["status_url"].(string))

			status := result.AssertOK().JSON[map[string]any]()["run"].(map[string]any)
			if mode == "removed" && (status["status"] != "failed" || calls != 0) {
				t.Fatal(status, calls)
			}
			if mode == "progress" && (status["done"] != float64(105) || len(status["entries"].([]any)) != 100) {
				t.Fatal(status)
			}
			if mode == "cancel_running" && (calls != 1 || status["skipped"] != float64(2) || status["status"] != "cancelled") {
				t.Fatal(status, calls)
			}
		})
	}
}

func TestAssistantPageOfferedToolsAndLimits(t *testing.T) {
	for _, mode := range []string{"other_user", "limits"} {
		t.Run(mode, func(t *testing.T) {
			model := &scriptedAssistant{}
			c := mcpClient(t, func(p *asaka.Panel) {
				p.WithAssistant(asaka.AssistantConfig{Model: model, PerMinute: 1})
				if mode == "limits" {
					p.Resources[0].Policy = asaka.Policy{}
				} else {
					p.Resources[0].Policy = asaka.Policy{CanView: func(r *web.Request) bool { return auth.ID(r) == "1" }}
				}
			})
			// Only user 1 is offered this resource.
			body := map[string]any{"tool": "docs_list", "input": map[string]any{}}
			if mode == "other_user" {
				c.ActingAs(&RsUser{ID: 2}).PostJSON("/admin/assistant/page", body).AssertStatus(404)
				return
			}
			c.PostJSON("/admin/assistant/page", body).AssertOK()
			c.PostJSON("/admin/assistant/page", body).AssertStatus(429)
			// Page calls spend neither the turn nor the confirm allowance.
			c.PostJSON("/admin/assistant/confirm", map[string]any{}).AssertOK()
			c.PostJSON("/admin/assistant", map[string]any{"message": "Hello"}).AssertOK()
			if len(model.requests) != 1 {
				t.Fatal(len(model.requests))
			}
		})
	}
}

func TestQueuedActionKeepsLargeKeys(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithQueue()
	})
	c.Command("migrate").AssertSuccessful()
	const id = 9007199254740993
	apiSeed(t, c, id, "Large")
	out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int64{id}, "data": map[string]any{"note": "ok"}}).AssertStatus(202).JSON[map[string]any]()
	c.WithToken("test").Get(out["run"].(map[string]any)["status_url"].(string)).AssertOK().AssertSee(`"id":9007199254740993`).AssertSee(`"done":1`)
	c.GetJSON("/admin/notifications").AssertOK().AssertSee("Touch")
}

// A worker may restart after the last queued action was removed from config.
func TestQueuedActionSurvivesRemovalAtStartup(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) { p.Resources[0].Policy = asaka.Policy{} })
	c.Command("migrate").AssertSuccessful()
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO asaka_action_runs (id,panel,resource,action,owner,recipient,tenant,tenant_kind,locale,status,total,entries,form_data,created_at) VALUES (?, '/admin','docs','touch','1','1','1','string','en','queued',1,?, '{}',CURRENT_TIMESTAMP)`, id, `{"tenant_column":"tenant_id","skip_tenant":false,"action_label":"Touch","pending":[{"key":"1"}],"results":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	c.Attempt(asaka.RunAction{Run: id}).AssertFailed()
	c.AssertDatabaseHas("asaka_action_runs", db.Values{"id": id, "status": "failed"})
	c.WithToken("test").Get("/api/admin/action-runs/" + id).AssertStatus(404)
	result := mcpRPC(t, c.WithToken("test"), "tools/call", map[string]any{"name": "action_runs_get", "arguments": map[string]any{"id": id}})
	if result["error"] == nil {
		t.Fatal("removed queued action still exposes run tools", result)
	}
}

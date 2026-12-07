package asaka_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/web"
)

func reviewQueued(p *asaka.Panel) {
	p.Resources[0].Policy = asaka.Policy{}
	p.Resources[0].BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(context.Context, map[string]any, map[string]any) error { return nil }).WithQueue()}
}

func TestQueuedReviewFinishedBell(t *testing.T) {
	for _, mode := range []string{"app_guard", "anonymous", "rbac"} {
		t.Run(mode, func(t *testing.T) {
			c := mcpClient(t, reviewQueued, func(p *asaka.Panel) {
				if mode == "rbac" {
					p.RBAC = &asaka.RBACConfig{ResolveUserID: func(*web.Request) string { return "rbac-owner" }}
				}
			})
			c.Command("migrate").AssertSuccessful()
			apiSeed(t, c, 1, "One")
			if mode == "anonymous" {
				c.WithoutRedirects().PostJSON("/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(302)
			} else {
				c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(202)
			}
			c.GetJSON("/admin/notifications").AssertOK().AssertSee("Touch").AssertSee(`"tone":"success"`)
			c.AssertDatabaseHas("asaka_notifications", db.Values{"recipient_id": ""})
		})
	}
}

func TestQueuedReviewCancelAndLateCancel(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprint(late), func(t *testing.T) {
			c := mcpClient(t, reviewQueued, func(p *asaka.Panel) {
				if late {
					p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithEach(func(ctx context.Context, _, _ map[string]any) error {
						_, err := db.From(ctx).ExecContext(ctx, `UPDATE asaka_action_runs SET cancel_requested=TRUE`)
						return err
					})
				}
			})
			c.Command("migrate").AssertSuccessful()
			apiSeed(t, c, 1, "One")
			jobs := queuetest.New(c)
			out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(202).JSON[map[string]any]()
			url := out["run"].(map[string]any)["status_url"].(string)
			if !late {
				c.WithToken("test").PostJSON(url+"/cancel", nil).AssertOK().AssertSee(`"cancel_requested":true`)
			}
			c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertSucceeded()
			want := "cancelled"
			if late {
				want = "done"
			}
			c.WithToken("test").Get(url).AssertOK().AssertJSONPath("run.status", want)
		})
	}
}

func TestQueuedReviewUnreadableAndStuck(t *testing.T) {
	for _, mode := range []string{"entries", "form_data", "running", "queued", "fresh"} {
		t.Run(mode, func(t *testing.T) {
			c := mcpClient(t, reviewQueued)
			c.Command("migrate").AssertSuccessful()
			apiSeed(t, c, 1, "One")
			jobs := queuetest.New(c)
			out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(202).JSON[map[string]any]()
			url := out["run"].(map[string]any)["status_url"].(string)
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := db.From(c.Context()).ExecContext(c.Context(), q, args...); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "entries", "form_data":
				exec(`UPDATE asaka_action_runs SET ` + mode + `='broken'`)
				c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertFailed()
				c.AssertDatabaseHas("asaka_action_runs", db.Values{mode: "broken", "status": "failed"})
			case "running":
				exec(`UPDATE asaka_action_runs SET status='running',started_at=?`, time.Now().Add(-36*time.Minute))
			case "queued":
				exec(`UPDATE asaka_action_runs SET created_at=?`, time.Now().Add(-25*time.Hour))
			case "fresh":
				exec(`UPDATE asaka_action_runs SET status='running',started_at=?`, time.Now())
			}
			if mode == "running" || mode == "queued" || mode == "fresh" {
				list := c.Command("schedule:list").AssertSuccessful()
				if !strings.Contains(list.Stdout, "asaka-action-runs-cleanup") {
					t.Fatal(list.Stdout)
				}
				c.TravelTo(time.Now().Truncate(5 * time.Minute)).Command("schedule:run").AssertSuccessful()
				c.TravelBack()
			}
			want := "failed"
			if mode == "fresh" {
				want = "running"
			}
			c.WithToken("test").PostJSON(url+"/cancel", nil).AssertOK().AssertJSONPath("run.status", want)
			if mode != "fresh" {
				c.GetJSON("/admin/notifications").AssertOK().AssertSee(`"tone":"danger"`)
			}
		})
	}
}

func TestQueuedReviewTools(t *testing.T) {
	for _, mode := range []string{"none", "private_action", "private_resource", "exposed"} {
		t.Run(mode, func(t *testing.T) {
			model := &scriptedAssistant{}
			c := mcpClient(t, reviewQueued, func(p *asaka.Panel) {
				switch mode {
				case "none":
					p.Resources[0].BulkActions = nil
				case "private_action":
					p.Resources[0].BulkActions[0].API = false
				case "private_resource":
					p.Resources[0].API = false
					p.Resources[1].API = true
				}
				p.WithAssistant(asaka.AssistantConfig{Model: model})
			})
			if mode != "exposed" {
				c.WithToken("test").Get("/api/admin/action-runs/" + strings.Repeat("a", 32)).AssertStatus(404)
				c.WithToken("test").PostJSON("/api/admin/action-runs/"+strings.Repeat("a", 32)+"/cancel", nil).AssertStatus(404)
			}
			tools := mcpRPC(t, c.WithToken("test"), "tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
			found := 0
			for _, tool := range tools {
				if strings.HasPrefix(tool.(map[string]any)["name"].(string), "action_runs_") {
					found++
				}
			}
			want := 0
			if mode == "exposed" {
				want = 2
			}
			if found != want {
				t.Fatalf("tools=%v", tools)
			}
			c.PostJSON("/admin/assistant", map[string]any{"message": "Hi"}).AssertOK()
			found = 0
			for _, tool := range model.requests[0].Tools {
				if strings.HasPrefix(tool.Name, "action_runs_") {
					found++
				}
			}
			if found != want {
				t.Fatalf("assistant run tools=%d want=%d", found, want)
			}
		})
	}
}

type reviewFailQueue struct{ queue.Driver }

func (reviewFailQueue) Push(context.Context, string, []byte, time.Duration) error {
	return errors.New("dispatch unavailable")
}

func TestQueuedReviewDispatchFailure(t *testing.T) {
	for _, versioned := range []bool{false, true} {
		t.Run(fmt.Sprint(versioned), func(t *testing.T) {
			c := mcpClientOptions(t, func(o *laravel.Options) {
				o.QueueConnections = map[string]queue.Connection{"sync": {Driver: reviewFailQueue{}}}
			}, reviewQueued)
			c.Command("migrate").AssertSuccessful()
			apiSeed(t, c, 1, "One")
			body := map[string]any{"ids": []int{1}}
			if versioned {
				body["versions"] = map[string]string{"1": mcpGetVersion(t, c.WithToken("test"), 1)}
			}
			c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", body).AssertStatus(500)
			c.AssertDatabaseHas("asaka_action_runs", db.Values{"status": "failed"})
			c.GetJSON("/admin/notifications").AssertOK().AssertSee(`"tone":"danger"`)
		})
	}
}

func TestQueuedReviewChecksInsideTransaction(t *testing.T) {
	checks := 0
	worker := false
	lockedRead := false
	c := mcpClientOptions(t, func(o *laravel.Options) {
		o.QueryListener = func(ctx context.Context, q db.ExecutedQuery) {
			if worker && strings.HasPrefix(q.SQL, `SELECT base.* FROM "rs_docs"`) && db.InTransaction(ctx) {
				lockedRead = true
			}
		}
	}, reviewQueued, func(p *asaka.Panel) {
		a := &p.Resources[0].BulkActions[0]
		a.Visible = func(map[string]any) bool {
			checks++
			if worker && !lockedRead {
				t.Error("Visible before locked reread")
			}
			return true
		}
		*a = a.WithEach(func(ctx context.Context, _, _ map[string]any) error {
			if !db.InTransaction(ctx) {
				return errors.New("Each outside transaction")
			}
			return nil
		})
	})
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "One")
	jobs := queuetest.New(c)
	c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(202)
	worker = true
	c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertSucceeded()
	if !lockedRead {
		t.Error("no locked reread inside worker transaction")
	}
	if checks < 2 {
		t.Fatalf("Visible checks=%d", checks)
	}
}

func TestQueuedReviewAccountRecipient(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, func(p *asaka.Panel) {
				p.Prefix = "/admin"
				p.RBAC = &asaka.RBACConfig{ResolveUserID: func(*web.Request) string { return "rbac-owner" }}
				p.Register(&asaka.Resource{Slug: "items", Table: "notice_items", Label: "Items", Columns: []asaka.Column{asaka.TextColumn("name", "Name")}, BulkActions: []asaka.Action{asaka.NewAction("touch", "Touch").WithEach(func(context.Context, map[string]any, map[string]any) error { return nil }).WithQueue()}})
			})
			c.Command("migrate").AssertSuccessful()
			if _, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE notice_items(id INTEGER PRIMARY KEY,name TEXT); INSERT INTO notice_items VALUES(1,'One')`); err != nil {
				t.Fatal(err)
			}
			jobs := queuetest.New(c)
			c.PostJSON("/admin/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
			c.PostJSON("/admin/items/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(302)
			c.AssertDatabaseHas("asaka_action_runs", db.Values{"owner": "rbac-owner", "recipient": fmt.Sprint(u.ID)})
			c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertSucceeded()
			c.GetJSON("/admin/notifications").AssertOK().AssertSee("Touch").AssertSee(`"tone":"success"`)
		})
	}
}

func TestQueuedSecondReviewSweptDuringEach(t *testing.T) {
	calls := 0
	c := mcpClient(t, reviewQueued, func(p *asaka.Panel) {
		p.EnableActivityLog = true
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithEach(func(ctx context.Context, _, _ map[string]any) error {
			calls++
			_, err := db.From(ctx).ExecContext(ctx, `UPDATE asaka_action_runs SET status='failed', entries='{"failure_reason":"swept"}'`)
			if err != nil {
				return err
			}
			_, err = db.From(ctx).ExecContext(ctx, `INSERT INTO asaka_notifications (recipient_id,title,body,tone,icon,actions_json,created_at) VALUES ('','Swept','','danger','','[]',CURRENT_TIMESTAMP)`)
			return err
		})
	})
	c.Command("migrate").AssertSuccessful()
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE activity_logs (id INTEGER PRIMARY KEY,resource_slug TEXT,record_id BIGINT,action TEXT,summary TEXT,created_at DATETIME)`); err != nil {
		t.Fatal(err)
	}

	apiSeed(t, c, 1, "One")
	apiSeed(t, c, 2, "Two")
	jobs := queuetest.New(c)
	out := c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1, 2}}).AssertStatus(202).JSON[map[string]any]()
	c.Attempt(jobs.Pushed[asaka.RunAction]()[0].Job).AssertSucceeded()
	c.WithToken("test").Get(out["run"].(map[string]any)["status_url"].(string)).AssertOK().AssertJSONPath("run.status", "failed").AssertJSONPath("run.reason", "swept")
	if calls != 1 {
		t.Errorf("calls=%d want=1", calls)
	}
	c.AssertDatabaseCount("asaka_notifications", 1)
	c.AssertDatabaseCount("activity_logs", 0)
}

func TestQueuedSecondReviewUIDispatchFailure(t *testing.T) {
	c := mcpClientOptions(t, func(o *laravel.Options) {
		o.QueueConnections = map[string]queue.Connection{"sync": {Driver: reviewFailQueue{}}}
	}, reviewQueued)
	c.Command("migrate").AssertSuccessful()
	apiSeed(t, c, 1, "One")
	c.WithoutRedirects().PostJSON("/admin/docs/actions/touch", map[string]any{"ids": []int{1}}).AssertStatus(302).AssertSessionHas("flash", "The action failed for this row.")
	c.AssertDatabaseHas("asaka_action_runs", db.Values{"status": "failed"})
}

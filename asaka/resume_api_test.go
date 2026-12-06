package asaka_test

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
	"go.laravel.com/workflow"
	"go.laravel.com/workflowtest"
)

func resumeAPIClient(t *testing.T, mutate ...func(*asaka.Panel)) *laraveltest.Client {
	t.Helper()
	res := wfResource()
	res.API = true
	res.SkipTenant = true
	res.SoftDeletes = false
	res.RowActions[0] = res.RowActions[0].WithAPI()
	p := asaka.New("Workflow", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })}).WithMCP(asaka.MCPConfig{}).Register(res)
	for _, f := range mutate {
		f(p)
	}
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Workflows: []any{testApproval{}}, Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
	}}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:", "WORKFLOW_STORE": "memory", "QUEUE_CONNECTION": "sync", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	_, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE wf_items(id INTEGER PRIMARY KEY,title TEXT,status TEXT,tenant_id BIGINT,deleted_at DATETIME)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO wf_items(id,title,status,tenant_id)VALUES(1,'First','',1)`)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func TestResumeAPIStates(t *testing.T) {
	for _, kind := range []string{"done", "not_waiting", "already_decided", "stale", "forbidden", "missing"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := resumeAPIClient(t, func(p *asaka.Panel) {
				if kind == "forbidden" {
					p.Resources[0].Policy.CanUpdateRecord = func(*web.Request, map[string]any) bool { return false }
				}
				if kind == "already_decided" {
					p.Resources[0].RowActions[0] = asaka.ResumeAction("approve", "Approve", func(map[string]any) workflow.Token[string] {
						calls++
						if calls > 1 {
							return "missing"
						}
						return wfDecision(1)
					}, "approved").WithAPI()
				}
			})
			if kind != "not_waiting" {
				workflowtest.Start(c, testApproval{ItemID: 1}).AssertWaitingFor(wfDecision(1))
			}
			body := map[string]any{"ids": []int{1}}
			status := 200
			switch kind {
			case "stale":
				body["versions"] = map[string]string{"1": "wrong"}
				status = 409
			case "not_waiting", "already_decided":
				status = 409
			case "forbidden":
				status = 403
			case "missing":
				body["ids"] = []int{999}
				status = 404
			}
			r := c.WithToken("test").PostJSON("/api/admin/wf-items/actions/approve", body).AssertStatus(status)
			if kind != "forbidden" && kind != "missing" {
				out := r.JSON[map[string]any]()
				if out["status"] != kind {
					t.Fatalf("%s: %v", kind, out)
				}
			}
		})
	}
}
func TestResumeMCPConfirmationAndActions(t *testing.T) {
	c := resumeAPIClient(t)
	workflowtest.Start(c, testApproval{ItemID: 1}).AssertWaitingFor(wfDecision(1))
	c = c.WithToken("test")
	get := func() map[string]any {
		return mcpCall(t, c, "wf-items_get", map[string]any{"id": 1})["structuredContent"].(map[string]any)["data"].(map[string]any)
	}
	first := get()
	if fmt.Sprint(first["_actions"]) != "[approve]" {
		t.Fatal(first)
	}
	args := map[string]any{"ids": []int{1}, "versions": map[string]any{"1": first["_version"]}}
	issued := mcpCall(t, c, "wf-items_approve", args)
	if issued["isError"] == true {
		t.Fatal(issued)
	}
	args["confirmation"] = issued["structuredContent"].(map[string]any)["confirmation"]
	if r := mcpCall(t, c, "wf-items_approve", args); r["isError"] == true {
		t.Fatal(r)
	}
	if r := mcpCall(t, c, "wf-items_approve", args); r["isError"] != true {
		t.Fatal("reused confirmation", r)
	}
	// The workflow changed status too; restore that field to isolate _actions.
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE wf_items SET status='' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	after := get()
	if fmt.Sprint(after["_actions"]) != "[]" || after["_version"] != first["_version"] {
		t.Fatal(first, after)
	}
	discovery := mcpRPC(t, c, "tools/list", map[string]any{})
	b := fmt.Sprint(discovery)
	if !strings.Contains(b, "maxItems:1") {
		t.Fatal(b)
	}
}

func TestResumeAPIDescribeAndStringID(t *testing.T) {
	c := resumeAPIClient(t).WithToken("test")
	c.Get("/api/admin/").AssertOK().AssertSee(`"resume":true`)
	workflowtest.Start(c, testApproval{ItemID: 1}).AssertWaitingFor(wfDecision(1))
	c.PostJSON("/api/admin/wf-items/actions/approve", map[string]any{"ids": []string{"1"}}).AssertOK().AssertSee(`"status":"done"`)
}

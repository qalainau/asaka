package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"go.laravel.com/workflow"
)

func TestReview032DisabledResume(t *testing.T) {
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].RowActions = []asaka.Action{asaka.ResumeAction("approve", "Approve", func(map[string]any) workflow.Token[string] { calls++; return "disabled" }, "yes").WithAPI().WithDisabled(func(map[string]any) bool { return true })}
	}).WithToken("test")
	apiSeed(t, c, 1, "First")
	record := c.Get("/api/admin/docs/1").AssertOK().JSON[map[string]any]()["data"].(map[string]any)
	for _, name := range record["_actions"].([]any) {
		if name == "approve" {
			t.Fatal(record)
		}
	}
	c.PostJSON("/api/admin/docs/actions/approve", map[string]any{"ids": []int{1}}).AssertForbidden()
	result := mcpCall(t, c, "docs_approve", map[string]any{"ids": []int{1}, "versions": map[string]any{"1": record["_version"]}})
	if result["isError"] != true || calls != 0 {
		t.Fatalf("result=%v resume token calls=%d", result, calls)
	}
}

func TestReview032APIActions(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Policy = asaka.Policy{}
		r.SoftDeletes = true
		base := asaka.NewAction("run", "Run").WithAPI().WithRun(func(context.Context, []int64) (string, error) { return "", nil })
		r.RowActions = []asaka.Action{base}
		run := func(context.Context, []int64) (string, error) { return "", nil }
		r.BulkActions = []asaka.Action{
			asaka.NewAction("bulk", "Bulk").WithAPI().WithRun(run),
			asaka.NewAction("hidden", "Hidden").WithAPI().WithRun(run).WithVisible(func(map[string]any) bool { return false }),
			asaka.NewAction("denied", "Denied").WithAPI().WithRun(run).WithAuthorize(func(*web.Request, map[string]any) bool { return false }),
			asaka.NewAction("disabled", "Disabled").WithAPI().WithRun(run).WithDisabled(func(map[string]any) bool { return true }),
		}
	}).WithToken("test")
	apiSeed(t, c, 1, "First")
	record := c.Get("/api/admin/docs/1").AssertOK().JSON[map[string]any]()["data"].(map[string]any)
	if fmt.Sprint(record["_actions"]) != "[run bulk]" {
		t.Errorf("actions=%v", record["_actions"])
	}
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET deleted_at=CURRENT_TIMESTAMP WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	record = c.Get("/api/admin/docs/1").AssertOK().JSON[map[string]any]()["data"].(map[string]any)
	if len(record["_actions"].([]any)) != 0 {
		t.Fatal(record["_actions"])
	}
}

func TestReview032NilToolInput(t *testing.T) {
	for _, input := range []json.RawMessage{nil, json.RawMessage{}} {
		t.Run(fmt.Sprint(input), func(t *testing.T) {
			m := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "l", Name: "docs_list", Input: input}}}}}
			c := mcpClient(t, func(p *asaka.Panel) {
				p.WithAssistant(asaka.AssistantConfig{Model: m})
				p.Resources[0].Policy = asaka.Policy{}
			})
			items := c.PostJSON("/admin/assistant", map[string]any{"message": "List"}).AssertOK().JSON[map[string]any]()["items"]
			c.PostJSON("/admin/assistant", map[string]any{"message": "Again", "transcript": items}).AssertOK()
		})
	}
}

func TestReview032ConfirmSeparateLimit(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: &scriptedAssistant{}, PerMinute: 1})
	})
	c.PostJSON("/admin/assistant", map[string]any{"message": "Hello"}).AssertOK()
	c.PostJSON("/admin/assistant", map[string]any{"message": "Hello"}).AssertStatus(429)
	c.PostJSON("/admin/assistant/confirm", map[string]any{}).AssertOK()
	c.PostJSON("/admin/assistant/confirm", map[string]any{}).AssertStatus(429)
}

type reviewDeadlineModel struct{ t *testing.T }

func (m reviewDeadlineModel) Respond(ctx context.Context, _ asaka.AssistantRequest) (asaka.AssistantReply, error) {
	deadline, ok := ctx.Deadline()
	remaining := time.Until(deadline)
	if !ok || remaining > 60*time.Second || remaining < 55*time.Second {
		m.t.Errorf("model deadline: %v %v", ok, remaining)
	}
	return asaka.AssistantReply{Text: "Done"}, nil
}
func TestReview032ModelDeadline(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) { p.WithAssistant(asaka.AssistantConfig{Model: reviewDeadlineModel{t}}) })
	c.PostJSON("/admin/assistant", map[string]any{"message": "Hello"}).AssertOK()
}
func TestReview032MCPVersion(t *testing.T) {
	c := mcpClient(t).WithToken("test")
	result := mcpRPC(t, c, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	if got := result["result"].(map[string]any)["serverInfo"].(map[string]any)["version"]; got != "0.36.0" {
		t.Fatal(got)
	}
}

func TestReview032ConfirmLargeID(t *testing.T) {
	const id = 9007199254740993
	ran := false
	m := &scriptedAssistant{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?").WithEach(func(_ context.Context, rec map[string]any, _ map[string]any) error {
			if asaka.RecordInt(rec, "id") != id {
				t.Errorf("wrong id: %v", rec["id"])
			}
			ran = true
			return nil
		})
		p.WithAssistant(asaka.AssistantConfig{Model: m})
	}).WithToken("test")
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs(id,title,owner_id,tenant_id)VALUES(9007199254740993,'Large',1,1)`); err != nil {
		t.Fatal(err)
	}
	input := fmt.Sprintf(`{"ids":[9007199254740993],"versions":{"9007199254740993":%q},"data":{"note":"OK"}}`, mcpGetVersion(t, c, id))
	m.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "a", Name: "docs_touch", Input: json.RawMessage(input)}}}}
	out := c.PostJSON("/admin/assistant", map[string]any{"message": "Touch"}).AssertOK().JSON[map[string]any]()
	display := out["items"].([]any)[2].(map[string]any)["results"].([]any)[0].(map[string]any)["display"].(map[string]any)
	// The browser must send the exact JSON displayed, without passing IDs through JS numbers.
	raw, ok := display["input_json"].(string)
	if !ok {
		t.Fatal("confirmation needs lossless input JSON", display)
	}
	var body struct {
		Input map[string]json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal([]byte(`{"input":`+raw+`}`), &body); err != nil {
		t.Fatal(err)
	}
	if string(body.Input["ids"]) != "[9007199254740993]" {
		t.Fatal(string(body.Input["ids"]))
	}
	event := c.PostJSON("/admin/assistant/confirm", map[string]any{"tool": "docs_touch", "input": json.RawMessage(raw), "confirmation": display["confirmation"]}).AssertOK().JSON[map[string]any]()["item"].(map[string]any)
	if event["ok"] != true || !ran {
		t.Fatal(event)
	}
}

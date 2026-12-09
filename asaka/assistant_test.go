package asaka_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"log/slog"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/web"
)

type scriptedAssistant struct {
	replies         []asaka.AssistantReply
	requests        []asaka.AssistantRequest
	err             error
	errAfterReplies bool
}

func (m *scriptedAssistant) Respond(_ context.Context, r asaka.AssistantRequest) (asaka.AssistantReply, error) {
	b, _ := json.Marshal(r)
	var copy asaka.AssistantRequest
	_ = json.Unmarshal(b, &copy)
	m.requests = append(m.requests, copy)
	if m.err != nil && (!m.errAfterReplies || len(m.replies) == 0) {
		return asaka.AssistantReply{}, m.err
	}
	if len(m.replies) == 0 {
		return asaka.AssistantReply{Text: "Finished"}, nil
	}
	a := m.replies[0]
	m.replies = m.replies[1:]
	return a, nil
}
func TestAssistantTurnAndTranscript(t *testing.T) {
	m := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "l", Name: "docs_list", Input: json.RawMessage(`{}`)}}, Raw: json.RawMessage(`[{"type":"thinking","thinking":"opaque"}]`)}, {ToolCalls: []asaka.AssistantToolCall{{ID: "g", Name: "docs_get", Input: json.RawMessage(`{"id":1}`)}}}, {Text: "Done"}}}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: m})
		p.Resources[0].Policy = asaka.Policy{}
	})
	apiSeed(t, c, 1, "Alpha")
	out := c.PostJSON("/admin/assistant", map[string]any{"message": "Show records"}).AssertOK().JSON[map[string]any]()
	items := out["items"].([]any)
	if len(items) != 6 {
		t.Fatalf("items: %+v", items)
	}
	for i, kind := range map[int]string{2: "table", 4: "read"} {
		display := items[i].(map[string]any)["results"].([]any)[0].(map[string]any)["display"].(map[string]any)
		if display["kind"] != kind {
			t.Fatal(display)
		}
		if kind == "table" {
			if display["total"] != float64(1) {
				t.Fatal(display)
			}
			rows := display["rows"].([]any)
			if rows[0].(map[string]any)["_version"] != nil {
				t.Fatal("unadvertised column in display", rows)
			}
		}
	}
	c.PostJSON("/admin/assistant", map[string]any{"message": "Again", "transcript": items}).AssertOK()
	b, _ := json.Marshal(m.requests[len(m.requests)-1])
	if strings.Contains(string(b), `"display"`) || !strings.Contains(string(b), "opaque") || !strings.Contains(string(b), "Alpha") {
		t.Fatalf("messages: %s", b)
	}
}
func TestAssistantValidationAndLimits(t *testing.T) {
	for _, kind := range []string{"minute", "day", "steps", "error", "transcript", "large"} {
		t.Run(kind, func(t *testing.T) {
			m := &scriptedAssistant{}
			cfg := asaka.AssistantConfig{Model: m}
			if kind == "minute" {
				cfg.PerMinute = 1
			}
			if kind == "day" {
				cfg.PerDay = 1
			}
			if kind == "error" {
				m.err = errors.New("SECRET provider error")
			}
			if kind == "steps" {
				cfg.MaxSteps = 1
				m.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "l", Name: "docs_list", Input: json.RawMessage(`{}`)}}}}
			}
			c := mcpClient(t, func(p *asaka.Panel) { p.WithAssistant(cfg); p.Resources[0].Policy = asaka.Policy{} })
			body := map[string]any{"message": "Hello"}
			want := 200
			switch kind {
			case "minute", "day":
				c.PostJSON("/admin/assistant", body).AssertOK()
				want = 429
			case "error":
				want = 502
			case "transcript":
				body["transcript"] = []any{map[string]any{"role": "bad"}}
				want = 422
			case "large":
				body["message"] = strings.Repeat("x", 513<<10)
				want = 413
			}
			r := c.PostJSON("/admin/assistant", body).AssertStatus(want)
			if strings.Contains(r.Body, "SECRET") {
				t.Fatal("leaked provider error")
			}
			if kind == "large" {
				r.AssertSee(`"error":"too_large"`).AssertSee("This conversation is too long. Start a new chat.")
			}
			if kind == "steps" && !strings.Contains(r.Body, "too many steps") {
				t.Fatal(r.Body)
			}
		})
	}
}
func TestAssistantWithoutAPIOrMCP(t *testing.T) {
	m := &scriptedAssistant{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: m})
		p.Resources[0].Policy = asaka.Policy{}
		p.Guard = func(r *web.Request) *web.Response { return nil }
	})
	c.PostJSON("/admin/assistant", map[string]any{"message": "Hi"}).AssertOK()
}

func TestAssistantConfirmationAndPermissions(t *testing.T) {
	for _, mode := range []string{"confirm", "forbidden", "context"} {
		t.Run(mode, func(t *testing.T) {
			m := &scriptedAssistant{}
			c := mcpClient(t, func(p *asaka.Panel) {
				p.WithAssistant(asaka.AssistantConfig{Model: m, PerDay: 1})
				p.Resources[0].Policy = asaka.Policy{}
				p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?")
				if mode == "forbidden" {
					p.Resources[0].Policy.CanUpdate = func(*web.Request) bool { return false }
				}
				if mode == "context" {
					p.Resources[0].Policy.CanViewRecord = func(*web.Request, map[string]any) bool { return false }
				}
			})
			apiSeed(t, c, 1, "Alpha")
			if mode == "context" {
				c.PostJSON("/admin/assistant", map[string]any{"message": "Hi", "context": map[string]any{"resource": "docs", "id": 1}}).AssertOK()
				if strings.Contains(m.requests[0].System, "looking at") {
					t.Fatal(m.requests[0].System)
				}
				for _, tool := range m.requests[0].Tools {
					if strings.HasPrefix(tool.Name, "private_") {
						t.Fatal(tool)
					}
				}
				return
			}
			version := mcpGetVersion(t, c.WithToken("test"), 1)
			input := json.RawMessage(`{"ids":[1],"versions":{"1":"` + version + `"},"data":{"note":"ok"}}`)
			m.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "a", Name: "docs_touch", Input: input}}}}
			out := c.PostJSON("/admin/assistant", map[string]any{"message": "Touch"}).AssertOK().JSON[map[string]any]()
			items := out["items"].([]any)
			result := items[2].(map[string]any)["results"].([]any)[0].(map[string]any)
			d := result["display"].(map[string]any)
			if mode == "forbidden" {
				if d["ok"] != false {
					t.Fatal(d)
				}
				return
			}
			if d["kind"] != "confirm" {
				t.Fatal(d)
			}
			token := d["confirmation"].(string)
			b, _ := json.Marshal(m.requests)
			if strings.Contains(string(b), token) {
				t.Fatal("token leaked")
			}
			args := map[string]any{}
			_ = json.Unmarshal(input, &args)
			body := map[string]any{"tool": "docs_touch", "input": args, "confirmation": token}
			// An altered payload cannot spend the original token.
			c.PostJSON("/admin/assistant/confirm", map[string]any{"tool": "docs_touch", "input": map[string]any{"ids": []int{2}, "versions": map[string]string{"2": version}}, "confirmation": token}).AssertOK().AssertSee("false")
			c.PostJSON("/admin/assistant/confirm", body).AssertOK().AssertSee(`"ok":true`)
			c.PostJSON("/admin/assistant/confirm", body).AssertOK().AssertSee(`"status":"already_used"`).AssertSee("This was already run or the confirmation was used. Check the record.")
		})
	}
}

func TestAssistantSessionTenancy(t *testing.T) {
	m := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "l", Name: "docs_list", Input: json.RawMessage(`{}`)}}}}}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: m})
		p.Resources[0].Policy = asaka.Policy{}
	})
	apiSeed(t, c, 1, "TenantOne")
	c.PostJSON("/admin/tenant/switch", map[string]any{"tenant_id": "2"})
	c.PostJSON("/admin/assistant", map[string]any{"message": "List"}).AssertOK()
	b, _ := json.Marshal(m.requests)
	if strings.Contains(string(b), "TenantOne") {
		t.Fatal(string(b))
	}
}

// This panel deliberately enables neither the HTTP API nor MCP transport.
func assistantOnlyClient(t *testing.T, m *scriptedAssistant) *laraveltest.Client {
	res := rsDocResource("docs", asaka.Abilities[RsDoc, RsUser]{}, &rsRun{})
	res.API = true
	res.Policy = asaka.Policy{}
	p := asaka.New("Assistant", "/admin").WithDialect(asaka.DialectSQLite).WithAuth(asaka.AuthConfig{Enabled: true, LoadUser: func(_ context.Context, id int64) (*asaka.AuthUser, error) {
		return &asaka.AuthUser{ID: id, Name: "Tester"}, nil
	}}).
		WithTenancy("tenant_id", asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
			return []asaka.TenantOption{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}}, nil
		}}).
		WithAssistant(asaka.AssistantConfig{Model: m, PerMinute: 20}).Register(res)
	res.BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithConfirm("Review?").WithEach(func(ctx context.Context, rec map[string]any, _ map[string]any) error {
		if p.CurrentUser(ctx.(*web.Request)).ID != 1 {
			return errors.New("wrong user")
		}
		return nil
	})}
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
	}}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:", "SESSION_DRIVER": "memory", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	_, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE rs_docs (id INTEGER PRIMARY KEY,title TEXT,owner_id BIGINT,group_id BIGINT,amount BIGINT,sort_order BIGINT,tenant_id BIGINT,deleted_at DATETIME,created_at DATETIME,updated_at DATETIME)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE rs_groups(id INTEGER PRIMARY KEY,name TEXT,owner_id BIGINT)`)
	if err != nil {
		t.Fatal(err)
	}
	return c.WithSession(map[string]any{"asaka_auth_uid_admin": int64(1), "asaka_tenant_id_admin": "2"})
}

func TestAssistantWithoutTransportsAndSessionUser(t *testing.T) {
	m := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "l", Name: "docs_list", Input: json.RawMessage(`{}`)}}}}}
	c := assistantOnlyClient(t, m)
	apiSeed(t, c, 1, "TenantOne")
	_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs(id,title,tenant_id,owner_id)VALUES(2,'TenantTwo',2,1)`)
	if err != nil {
		t.Fatal(err)
	}
	c.PostJSON("/admin/assistant", map[string]any{"message": "List", "context": map[string]any{"resource": "docs", "id": 2}}).AssertOK()
	b, _ := json.Marshal(m.requests)
	if strings.Contains(string(b), "TenantOne") || !strings.Contains(string(b), "TenantTwo") || !strings.Contains(m.requests[0].System, "looking at") {
		t.Fatal(string(b))
	}
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs").AssertOK().AssertSee(`"assistant"`).AssertSee(`"confirm_endpoint":"/admin/assistant/confirm"`)
}

func TestAssistantSessionConfirmationStaleAndUserBinding(t *testing.T) {
	for _, mode := range []string{"run", "stale", "other-user"} {
		t.Run(mode, func(t *testing.T) {
			m := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "g", Name: "docs_get", Input: json.RawMessage(`{"id":2}`)}}}}}
			c := assistantOnlyClient(t, m)
			_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs(id,title,tenant_id,owner_id)VALUES(2,'Second',2,1)`)
			if err != nil {
				t.Fatal(err)
			}
			c.PostJSON("/admin/assistant", map[string]any{"message": "Read"}).AssertOK()
			var record struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal([]byte(m.requests[1].Messages[2].ToolResults[0].Content), &record); err != nil {
				t.Fatal(err)
			}
			input := map[string]any{"ids": []int{2}, "versions": map[string]any{"2": record.Data["_version"]}}
			raw, _ := json.Marshal(input)
			m.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "a", Name: "docs_touch", Input: raw}}}}
			out := c.PostJSON("/admin/assistant", map[string]any{"message": "Touch"}).AssertOK().JSON[map[string]any]()
			items := out["items"].([]any)
			result := items[2].(map[string]any)["results"].([]any)[0].(map[string]any)
			display := result["display"].(map[string]any)
			token, ok := display["confirmation"].(string)
			if !ok {
				t.Fatal(display)
			}
			c.PostJSON("/admin/assistant", map[string]any{"message": "Wait", "transcript": items}).AssertOK()
			requests, _ := json.Marshal(m.requests)
			if strings.Contains(string(requests), token) {
				t.Fatal("confirmation leaked to model")
			}
			before := len(m.requests)
			if mode == "stale" {
				_, err = db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET title='Changed' WHERE id=2`)
				if err != nil {
					t.Fatal(err)
				}
			}
			if mode == "other-user" {
				c = c.WithSession(map[string]any{"asaka_auth_uid_admin": int64(2), "asaka_tenant_id_admin": "2"})
			}
			body := map[string]any{"tool": "docs_touch", "input": input, "confirmation": token}
			event := c.PostJSON("/admin/assistant/confirm", body).AssertOK().JSON[map[string]any]()["item"].(map[string]any)
			if event["ok"] != (mode == "run") {
				t.Fatal(event)
			}
			if mode == "stale" && event["status"] != "stale" {
				t.Fatal(event)
			}
			if len(m.requests) != before {
				t.Fatal("confirmation called model")
			}
			if mode == "run" {
				c.PostJSON("/admin/assistant/confirm", body).AssertOK().AssertSee(`"status":"already_used"`).AssertSee("This was already run or the confirmation was used. Check the record.")
			}
		})
	}
}

func TestAssistantMultipleToolsInCallOrder(t *testing.T) {
	m := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "a", Name: "docs_list", Input: json.RawMessage(`{}`)}, {ID: "b", Name: "docs_get", Input: json.RawMessage(`{"id":1}`)}}}}}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: m})
		p.Resources[0].Policy = asaka.Policy{}
	})
	apiSeed(t, c, 1, "First")
	out := c.PostJSON("/admin/assistant", map[string]any{"message": "Read"}).AssertOK().JSON[map[string]any]()
	items := out["items"].([]any)
	results := items[2].(map[string]any)["results"].([]any)
	if len(items) != 4 || len(results) != 2 || results[0].(map[string]any)["id"] != "a" || results[1].(map[string]any)["id"] != "b" {
		t.Fatal(items)
	}
	got := m.requests[1].Messages[2].ToolResults
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatal(got)
	}
}

func TestAssistantCannotSpendModelSuppliedConfirmation(t *testing.T) {
	m := &scriptedAssistant{}
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: m})
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?").WithEach(func(context.Context, map[string]any, map[string]any) error { calls++; return nil })
	})
	apiSeed(t, c, 1, "Alpha")
	c = c.WithToken("test").ActingAs(&RsUser{ID: 1})
	version := mcpGetVersion(t, c, 1)
	args := map[string]any{"ids": []int{1}, "versions": map[string]string{"1": version}, "data": map[string]any{"note": "OK"}}
	first := mcpCall(t, c, "docs_touch", args)
	token := first["structuredContent"].(map[string]any)["confirmation"].(string)
	args["confirmation"] = token
	input, _ := json.Marshal(args)
	m.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "a", Name: "docs_touch", Input: input}}}}
	items := c.PostJSON("/admin/assistant", map[string]any{"message": "Touch"}).AssertOK().JSON[map[string]any]()["items"].([]any)
	display := items[2].(map[string]any)["results"].([]any)[0].(map[string]any)["display"].(map[string]any)
	if calls != 0 || display["kind"] != "confirm" {
		t.Fatalf("calls=%d display=%v", calls, display)
	}
	// The original MCP token was valid and has not been consumed by the model.
	if result := mcpCall(t, c, "docs_touch", args); result["isError"] == true || calls != 1 {
		t.Fatalf("calls=%d result=%v", calls, result)
	}
}

func TestAssistantModelFailurePreservesAction(t *testing.T) {
	for _, modelErr := range []error{errors.New("SECRET provider"), context.DeadlineExceeded} {
		t.Run(modelErr.Error(), func(t *testing.T) {
			m := &scriptedAssistant{err: modelErr, errAfterReplies: true}
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				p.WithAssistant(asaka.AssistantConfig{Model: m})
				p.Resources[0].Policy = asaka.Policy{}
				p.Resources[0].HeaderActions = []asaka.Action{asaka.NewAction("mark", "Mark").WithAPI().WithRun(func(context.Context, []int64) (string, error) { calls++; return "Marked", nil })}
			})
			m.replies = []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "a", Name: "docs_mark", Input: json.RawMessage(`{}`)}}}}
			out := c.PostJSON("/admin/assistant", map[string]any{"message": "Mark"}).AssertOK().JSON[map[string]any]()
			items := out["items"].([]any)
			if calls != 1 || len(items) != 4 {
				t.Fatalf("calls=%d items=%v", calls, items)
			}
			event := items[3].(map[string]any)
			if event["role"] != "event" || event["ok"] != false || event["status"] != "model_error" || event["text"] != "The assistant could not respond. Please try again." {
				t.Fatalf("event=%v", event)
			}
			if items[2].(map[string]any)["results"].([]any)[0].(map[string]any)["is_error"] != false {
				t.Fatal(items)
			}
			m.err = nil
			c.PostJSON("/admin/assistant", map[string]any{"message": "Again", "transcript": items}).AssertOK()
		})
	}
}

func TestAssistantRejectsDiscardCacheOverride(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	m := &scriptedAssistant{}
	p := asaka.New("Test", "/admin").WithoutAuth().WithAssistant(asaka.AssistantConfig{Model: m}).Register(&asaka.Resource{Slug: "items", Table: "items", API: true})
	c := laraveltest.New(t, laravel.Options{Cache: cache.DiscardStore{}, Packages: []laravel.Package{asaka.Package(p)}}, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))
	for range 2 {
		c.PostJSON("/admin/assistant", map[string]any{"message": "Hi"}).AssertStatus(500).AssertSee(`"error":"limit_store"`)
		c.PostJSON("/admin/assistant/confirm", map[string]any{}).AssertStatus(500).AssertSee(`"error":"limit_store"`)
	}
	if len(m.requests) != 0 {
		t.Fatal("model ran with broken limits")
	}
	if got := strings.Count(logs.String(), "assistant limits require a counting cache store"); got != 1 {
		t.Fatalf("logged %d times: %s", got, logs.String())
	}
}

// The "forbidden" case above only shows that a hidden record stays out of the
// prompt; this one shows that a visible record's context reaches it.
func TestAssistantReadsTheRecordContext(t *testing.T) {
	m := &scriptedAssistant{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: m})
		p.Resources[0].Policy = asaka.Policy{}
	})
	apiSeed(t, c, 1, "Alpha")
	c.PostJSON("/admin/assistant", map[string]any{"message": "Hi", "context": map[string]any{"resource": "docs", "id": 1}}).AssertOK()
	if !strings.Contains(m.requests[0].System, "looking at") {
		t.Fatal(m.requests[0].System)
	}
}

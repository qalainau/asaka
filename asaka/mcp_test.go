package asaka_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

func mcpClient(t *testing.T, mutate ...func(*asaka.Panel)) *laraveltest.Client {
	t.Helper()
	return mcpClientOptions(t, nil, mutate...)
}

func mcpClientOptions(t *testing.T, options func(*laravel.Options), mutate ...func(*asaka.Panel)) *laraveltest.Client {
	t.Helper()
	res := rsDocResource("docs", asaka.Abilities[RsDoc, RsUser]{Scope: rsOwned}, &rsRun{})
	res.API = true
	res.BulkActions = []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithForm(asaka.TextInput("note", "Note").MakeRequired().Node()).WithEach(func(context.Context, map[string]any, map[string]any) error { return nil })}
	p := asaka.New("MCP", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).
		WithAPI(asaka.APIConfig{Guard: auth.Via(func(r *web.Request) (*RsUser, error) {
			if r.BearerToken() == "test" {
				return &RsUser{ID: 1}, nil
			}
			if r.BearerToken() == "other" {
				return &RsUser{ID: 2}, nil
			}
			return nil, nil
		}), PerMinute: 1000}).
		WithMCP(asaka.MCPConfig{Name: "Test MCP", Instructions: "Read before changing records."}).
		WithTenancy("tenant_id", asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
			return []asaka.TenantOption{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}}, nil
		}}).
		Register(res, &asaka.Resource{Slug: "private", Table: "rs_docs"})
	for _, f := range mutate {
		f(p)
	}
	opts := laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)}, Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
	}}
	if options != nil {
		options(&opts)
	}
	c := laraveltest.New(t, opts, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))}))
	_, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE rs_docs (id INTEGER PRIMARY KEY, title TEXT, owner_id BIGINT, group_id BIGINT, amount BIGINT, sort_order BIGINT, tenant_id BIGINT, deleted_at DATETIME, created_at DATETIME, updated_at DATETIME)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE rs_groups (id INTEGER PRIMARY KEY,name TEXT,owner_id BIGINT,created_at DATETIME,updated_at DATETIME)`)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func mcpHTTP(c *laraveltest.Client) *laraveltest.Client {
	return c.WithHeader("Accept", "application/json, text/event-stream").WithHeader("MCP-Protocol-Version", "2025-06-18")
}
func mcpPost(c *laraveltest.Client, body any) *webtest.Response {
	b, _ := json.Marshal(body)
	request, _ := http.NewRequest("POST", "/api/admin/mcp", bytes.NewReader(b))
	request.Header.Set("Content-Type", "application/json")
	return mcpHTTP(c).Do(request)
}
func mcpRPC(t *testing.T, c *laraveltest.Client, method string, params any) map[string]any {
	t.Helper()
	return mcpPost(c, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}).AssertStatus(200).JSON[map[string]any]()
}
func mcpCall(t *testing.T, c *laraveltest.Client, name string, args any) map[string]any {
	t.Helper()
	response := mcpRPC(t, c, "tools/call", map[string]any{"name": name, "arguments": args})
	if response["error"] != nil {
		t.Fatalf("protocol error: %+v", response)
	}
	return response["result"].(map[string]any)
}
func mcpGetVersion(t *testing.T, c *laraveltest.Client, id int) string {
	t.Helper()
	r := mcpCall(t, c, "docs_get", map[string]any{"id": id})
	if r["isError"] == true {
		t.Fatalf("get: %+v", r)
	}
	return r["structuredContent"].(map[string]any)["data"].(map[string]any)["_version"].(string)
}
func TestMCPDiscoveryAndProtocol(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?")
		p.Resources[0].BulkActions = append(p.Resources[0].BulkActions, asaka.NewAction("private", "Private").WithRun(func(context.Context, []int64) (string, error) { return "", nil }))
	}).WithToken("test")
	for _, tc := range []struct {
		method string
		params any
		want   string
	}{
		{"initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}}, "Test MCP"},
		{"ping", map[string]any{}, "result"},
		{"tools/list", map[string]any{}, "docs_touch"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			r := mcpRPC(t, c, tc.method, tc.params)
			b, _ := json.Marshal(r)
			if !strings.Contains(string(b), tc.want) {
				t.Fatalf("%s", b)
			}
		})
	}
	mcpPost(c, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}).AssertStatus(202)
	r := mcpRPC(t, c, "tools/list", map[string]any{})
	tools := r["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 3 {
		t.Fatalf("tools: %+v", tools)
	}
	for _, v := range tools {
		tool := v.(map[string]any)
		name := tool["name"].(string)
		annotations := tool["annotations"].(map[string]any)
		schema := tool["inputSchema"].(map[string]any)
		if schema["type"] != "object" {
			t.Fatalf("schema: %+v", schema)
		}
		if name == "docs_touch" {
			if annotations["destructiveHint"] != true {
				t.Fatal(annotations)
			}
			props := schema["properties"].(map[string]any)
			if props["versions"] == nil || props["data"].(map[string]any)["properties"].(map[string]any)["note"] == nil {
				t.Fatal(props)
			}
		} else if name == "action_runs_cancel" {
			if annotations["readOnlyHint"] == true {
				t.Fatal(annotations)
			}
		} else if annotations["readOnlyHint"] != true {
			t.Fatal(annotations)
		}
	}
	for _, name := range []string{"private_list", "docs_private", "unknown"} {
		r = mcpRPC(t, c, "tools/call", map[string]any{"name": name, "arguments": map[string]any{}})
		if r["error"] == nil {
			t.Fatalf("unknown tool: %+v", r)
		}
	}
}
func TestMCPGuardGateTenantAndLimit(t *testing.T) {
	for _, kind := range []string{"unauthenticated", "panel", "tenant", "limit", "session"} {
		t.Run(kind, func(t *testing.T) {
			c := mcpClient(t, func(p *asaka.Panel) {
				if kind == "panel" {
					p.WithAuthGuard(func(*web.Request) *web.Response { return web.Abort(403) })
				}
				if kind == "limit" {
					p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil }), PerMinute: 1})
				}
			})
			want := 403
			if kind != "unauthenticated" {
				c = c.WithToken("test")
			} else {
				want = 401
			}
			if kind == "tenant" {
				c = c.WithHeader("X-Asaka-Tenant", "99")
			}
			if kind == "limit" {
				mcpRPC(t, c, "ping", map[string]any{})
				want = 429
			}
			if kind == "session" { // Browser cookies never authenticate the MCP endpoint.
				c = mcpClient(t).WithHeader("Cookie", "laravel_session=web-only")
				want = 401
			}
			mcpPost(c, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}).AssertStatus(want)
		})
	}
	c := mcpClient(t)
	apiSeed(t, c, 1, "Alpha")
	_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id,title,owner_id,amount,tenant_id,updated_at) VALUES (2,'Tenant two',1,20,2,CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant string
		id     int
		title  string
	}{{"1", 1, "Alpha"}, {"2", 2, "Tenant two"}} {
		t.Run(tc.tenant, func(t *testing.T) {
			client := c.WithToken("test").WithHeader("X-Asaka-Tenant", tc.tenant)
			for _, tool := range []string{"docs_list", "docs_get"} {
				args := map[string]any{}
				if tool == "docs_get" {
					args["id"] = tc.id
				}
				r := mcpCall(t, client, tool, args)
				b, _ := json.Marshal(r)
				if r["isError"] == true || !strings.Contains(string(b), tc.title) || !strings.Contains(string(b), "_version") {
					t.Fatalf("%s", b)
				}
			}
		})
	}
}
func TestMCPActionVersionsAndRequestContext(t *testing.T) {
	for _, kind := range []string{"fresh", "stale", "missing", "policy", "view", "authorize"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				a := &p.Resources[0].BulkActions[0]
				a.Each = func(ctx context.Context, _ map[string]any, data map[string]any) error {
					calls++
					r, ok := ctx.(*web.Request)
					if !ok {
						t.Fatal("tool lost framework request")
					}
					if u := auth.User[RsUser](r); u == nil || u.ID != 1 {
						t.Fatalf("user: %+v", u)
					}
					if r.HasSession() {
						t.Fatal("tool has session")
					}
					if tenant, ok := p.SelectedTenantID(r); !ok || tenant != "2" {
						t.Fatalf("tenant: %s %v", tenant, ok)
					}
					var title string
					if err := db.From(r).QueryRowContext(r, `SELECT title FROM rs_docs WHERE id=1`).Scan(&title); err != nil || title != "Alpha" {
						t.Fatalf("DB: %s %v", title, err)
					}
					if data["note"] != "OK" {
						t.Fatal(data)
					}
					return nil
				}
				if kind == "policy" {
					p.Resources[0].Policy.CanUpdateRecord = func(*web.Request, map[string]any) bool { return false }
				}
				if kind == "authorize" {
					a.Authorize = func(*web.Request, map[string]any) bool { return false }
				}
			})
			apiSeed(t, c, 1, "Alpha")
			_, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET tenant_id=2 WHERE id=1`)
			if err != nil {
				t.Fatal(err)
			}
			c = c.WithToken("test").WithHeader("X-Asaka-Tenant", "2")
			version := mcpGetVersion(t, c, 1)
			args := map[string]any{"ids": []int{1}, "versions": map[string]string{"1": version}, "data": map[string]any{"note": "OK"}}
			if kind == "stale" {
				_, err = db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET updated_at='2030-01-01' WHERE id=1`)
				if err != nil {
					t.Fatal(err)
				}
			}
			if kind == "missing" {
				delete(args, "versions")
			}
			if kind == "view" { // Scope makes another owner's row invisible.
				_, err = db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET owner_id=2 WHERE id=1`)
				if err != nil {
					t.Fatal(err)
				}
			}
			result := mcpCall(t, c, "docs_touch", args)
			if kind == "fresh" {
				if calls != 1 || result["isError"] == true {
					t.Fatalf("calls %d result %+v", calls, result)
				}
			} else {
				if calls != 0 || result["isError"] != true {
					t.Fatalf("calls %d result %+v", calls, result)
				}
			}
			b, _ := json.Marshal(result)
			if kind == "stale" && !strings.Contains(string(b), `"code":"stale"`) {
				t.Fatalf("%s", b)
			}
		})
	}
}
func TestMCPConfirmation(t *testing.T) {
	for _, kind := range []string{"valid", "tampered", "expired", "data", "ids", "versions", "user", "tenant", "stale"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?").WithEach(func(context.Context, map[string]any, map[string]any) error { calls++; return nil })
			})
			apiSeed(t, c, 1, "Alpha")
			apiSeed(t, c, 2, "Beta")
			c = c.WithToken("test").FreezeSecond()
			args := map[string]any{"ids": []int{1}, "versions": map[string]string{"1": mcpGetVersion(t, c, 1)}, "data": map[string]any{"note": "OK"}}
			first := mcpCall(t, c, "docs_touch", args)
			if calls != 0 || first["isError"] == true {
				t.Fatalf("first: %+v calls %d", first, calls)
			}
			preview := first["structuredContent"].(map[string]any)
			rows := preview["rows"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["label"] != "Alpha" || rows[0].(map[string]any)["version"] == "" || preview["data"].(map[string]any)["note"] != "OK" {
				t.Fatal(preview)
			}
			token := preview["confirmation"].(string)
			args["confirmation"] = token
			switch kind {
			case "tampered":
				args["confirmation"] = token + "x"
			case "expired":
				c = c.Travel(11 * time.Minute)
			case "data":
				args["data"] = map[string]any{"note": "changed"}
			case "ids":
				args["ids"] = []int{2}
				args["versions"] = map[string]string{"2": mcpGetVersion(t, c, 2)}
			case "versions":
				args["versions"] = map[string]string{"1": "changed"}
			case "user":
				c = c.WithToken("other")
			case "tenant":
				c = c.WithHeader("X-Asaka-Tenant", "2")
			case "stale":
				_, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET updated_at='2031-01-01' WHERE id=1`)
				if err != nil {
					t.Fatal(err)
				}
			}
			second := mcpCall(t, c, "docs_touch", args)
			if kind == "valid" {
				if calls != 1 || second["isError"] == true {
					t.Fatalf("second: %+v calls %d", second, calls)
				}
				if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET title='Changed after execution' WHERE id=1`); err != nil {
					t.Fatal(err)
				}
				replay := mcpCall(t, c, "docs_touch", args)
				if replay["isError"] != true || replay["structuredContent"].(map[string]any)["status"] != "already_used" || calls != 1 {
					t.Fatalf("replay: %v calls=%d", replay, calls)
				}
			} else if calls != 0 || second["isError"] != true {
				t.Fatalf("second: %+v calls %d", second, calls)
			}
		})
	}
}
func TestAPIVersionsOptionalAndStale(t *testing.T) {
	for _, kind := range []string{"optional", "fresh", "stale"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				p.Resources[0].BulkActions[0].Each = func(context.Context, map[string]any, map[string]any) error { calls++; return nil }
			})
			apiSeed(t, c, 1, "Alpha")
			c = c.WithToken("test")
			row := c.Get("/api/admin/docs/1").AssertStatus(200).JSON[map[string]any]()["data"].(map[string]any)
			args := map[string]any{"ids": []int{1}, "data": map[string]any{"note": "OK"}}
			if kind != "optional" {
				v := row["_version"].(string)
				if kind == "stale" {
					v = "old"
				}
				args["versions"] = map[string]string{"1": v}
			}
			result := c.PostJSON("/api/admin/docs/actions/touch", args).AssertStatus(200).JSON[map[string]any]()
			if kind == "stale" {
				if calls != 0 || result["rejected"] != float64(1) {
					t.Fatalf("calls %d %+v", calls, result)
				}
			} else if calls != 1 {
				t.Fatalf("calls %d %+v", calls, result)
			}
		})
	}
}
func TestMCPHeaderAndTypedSchema(t *testing.T) {
	type input struct {
		Count int `json:"count"`
	}
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].HeaderActions = []asaka.Action{asaka.ActionInput(asaka.NewAction("header", "Header").WithAPI().WithConfirm("Review?").WithForm(asaka.NumberInput("count", "Count").MakeRequired().Node()), func(ctx context.Context, ids []int64, in input) (string, error) {
			calls++
			if len(ids) != 0 || in.Count != 3 {
				t.Fatalf("%v %+v", ids, in)
			}
			return "Header done", nil
		})}
	}).WithToken("test")
	tools := mcpRPC(t, c, "tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	for _, v := range tools {
		tool := v.(map[string]any)
		if tool["name"] == "docs_header" {
			props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
			if props["versions"] != nil || props["data"].(map[string]any)["properties"].(map[string]any)["count"].(map[string]any)["type"] != "integer" {
				t.Fatal(props)
			}
		}
	}
	args := map[string]any{"data": map[string]any{"count": 3}}
	first := mcpCall(t, c, "docs_header", args)
	if calls != 0 || first["isError"] == true {
		t.Fatal(first)
	}
	args["confirmation"] = first["structuredContent"].(map[string]any)["confirmation"]
	second := mcpCall(t, c, "docs_header", args)
	if calls != 1 || second["isError"] == true {
		t.Fatal(second)
	}
}
func TestMCPStartupValidation(t *testing.T) {
	for _, kind := range []string{"api", "invalid", "long", "collision"} {
		t.Run(kind, func(t *testing.T) {
			p := asaka.New("Bad", "/admin").WithoutAuth().WithMCP(asaka.MCPConfig{})
			if kind != "api" {
				p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })})
				slug := "docs"
				if kind == "invalid" {
					slug = "bad.name"
				}
				if kind == "long" {
					slug = strings.Repeat("a", 65)
				}
				r := &asaka.Resource{Slug: slug, Table: "rs_docs", API: true}
				if kind == "collision" {
					r.BulkActions = []asaka.Action{asaka.NewAction("list", "List").WithAPI().WithRun(func(context.Context, []int64) (string, error) { return "", nil })}
				}
				p.Register(r)
			}
			_, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(p)}})
			if err == nil {
				t.Fatal("expected startup error")
			}
			if kind == "api" && !strings.Contains(fmt.Sprint(err), "WithAPI") {
				t.Fatal(err)
			}
		})
	}
}

func TestMCPHashVersionsWithoutTimestamp(t *testing.T) {
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug: "plain", Table: "plain", API: true, Columns: []asaka.Column{asaka.TextColumn("title", "Title")},
			BulkActions: []asaka.Action{asaka.NewAction("touch", "Touch").WithAPI().WithEach(func(context.Context, map[string]any, map[string]any) error { calls++; return nil })},
		})
	})
	for _, q := range []string{`CREATE TABLE plain (id INTEGER PRIMARY KEY,title TEXT,tenant_id BIGINT)`, `INSERT INTO plain VALUES (1,'Alpha',1)`} {
		if _, err := db.From(c.Context()).ExecContext(c.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	c = c.WithToken("test")
	get := func() string {
		r := mcpCall(t, c, "plain_get", map[string]any{"id": 1})
		return r["structuredContent"].(map[string]any)["data"].(map[string]any)["_version"].(string)
	}
	v := get()
	if len(v) != 64 || get() != v {
		t.Fatalf("unstable hash: %s", v)
	}
	list := mcpCall(t, c, "plain_list", map[string]any{})["structuredContent"].(map[string]any)["data"].([]any)
	if list[0].(map[string]any)["_version"] != v {
		t.Fatal(list)
	}
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE plain SET title='Beta' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if get() == v {
		t.Fatal("hash did not change")
	}
	result := mcpCall(t, c, "plain_touch", map[string]any{"ids": []int{1}, "versions": map[string]string{"1": v}})
	if calls != 0 || result["isError"] != true {
		t.Fatalf("calls %d %+v", calls, result)
	}
}

func TestMCPLargeRecordIDs(t *testing.T) {
	const id int64 = 9007199254740993
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].BulkActions[0].Each = func(_ context.Context, rec map[string]any, _ map[string]any) error {
			calls++
			if rec["id"] != id {
				t.Fatalf("changed record id: %+v", rec)
			}
			return nil
		}
	})
	_, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id,title,owner_id,amount,tenant_id,updated_at) VALUES (?,'Large ID',1,10,1,CURRENT_TIMESTAMP)`, id)
	if err != nil {
		t.Fatal(err)
	}
	c = c.WithToken("test")
	r := mcpPost(c, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "docs_get", "arguments": map[string]any{"id": id}}}).AssertStatus(200).AssertSee(`"id":9007199254740993`).JSON[map[string]any]()
	result := r["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatal(result)
	}
	version := result["structuredContent"].(map[string]any)["data"].(map[string]any)["_version"].(string)
	result = mcpCall(t, c, "docs_touch", map[string]any{"ids": []int64{id}, "versions": map[string]string{fmt.Sprint(id): version}, "data": map[string]any{"note": "OK"}})
	if calls != 1 || result["isError"] == true {
		t.Fatalf("calls %d: %+v", calls, result)
	}
}

func TestMCPConfirmationWithoutTenancy(t *testing.T) {
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.TenantColumn = ""
		p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?").WithEach(func(context.Context, map[string]any, map[string]any) error { calls++; return nil })
	})
	apiSeed(t, c, 1, "Alpha")
	c = c.WithToken("test")
	args := map[string]any{"ids": []int{1}, "versions": map[string]string{"1": mcpGetVersion(t, c, 1)}, "data": map[string]any{"note": "OK"}}
	first := mcpCall(t, c, "docs_touch", args)
	if first["isError"] == true || calls != 0 {
		t.Fatalf("first: %+v calls %d", first, calls)
	}
	args["confirmation"] = first["structuredContent"].(map[string]any)["confirmation"]
	if second := mcpCall(t, c, "docs_touch", args); second["isError"] == true || calls != 1 {
		t.Fatalf("second: %+v calls %d", second, calls)
	}
}

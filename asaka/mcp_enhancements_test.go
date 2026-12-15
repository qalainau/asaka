package asaka_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

func TestMCPOutputSchemaAndAnnotations(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].BulkActions = append(p.Resources[0].BulkActions,
			asaka.NewAction("sync_flag", "Sync Flag").WithAPI().WithIdempotent().WithEach(func(context.Context, map[string]any, map[string]any) error { return nil }),
		)
	}).WithToken("test")

	r := mcpRPC(t, c, "tools/list", map[string]any{})
	tools := r["result"].(map[string]any)["tools"].([]any)
	foundSync := false
	for _, raw := range tools {
		tool := raw.(map[string]any)
		name := tool["name"].(string)
		if tool["outputSchema"] == nil {
			t.Fatalf("tool %s missing outputSchema", name)
		}
		if title, _ := tool["title"].(string); title == "" {
			t.Fatalf("tool %s missing title", name)
		}
		ann := tool["annotations"].(map[string]any)
		if ann["openWorldHint"] != false {
			t.Fatalf("tool %s expected openWorldHint=false, got %+v", name, ann)
		}
		if name == "docs_sync_flag" {
			foundSync = true
			if ann["idempotentHint"] != true {
				t.Fatalf("docs_sync_flag expected idempotentHint=true, got %+v", ann)
			}
		}
	}
	if !foundSync {
		t.Fatal("docs_sync_flag not found in tools/list")
	}
}

func TestMCPRegisterMCPComposition(t *testing.T) {
	p := asaka.New("Composed", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).
		WithAPI(asaka.APIConfig{Guard: auth.Via(func(r *web.Request) (*RsUser, error) {
			return &RsUser{ID: 1}, nil
		})}).
		WithMCP(asaka.MCPConfig{
			Name: "Composed MCP",
			Prompts: []asaka.MCPPrompt{{
				Name:    "ops_guide",
				Content: "Always verify before updating.",
			}},
		}).
		Register(&asaka.Resource{
			Slug:          "orders",
			Table:         "orders",
			Label:         "Orders",
			SingularLabel: "Order",
			API:           true,
			Columns:       []asaka.Column{asaka.TextColumn("title", "Title")},
		})

	req := &web.Request{Request: httptest.NewRequest(http.MethodPost, "/mcp", nil)}
	server := mcp.NewServer(&mcp.Implementation{Name: "custom-app", Version: "1.0.0"}, nil)
	server.AddTool(&mcp.Tool{
		Name:        "custom_ping",
		Description: "Custom application tool.",
		InputSchema: map[string]any{"type": "object"},
	}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "pong"}},
		}, nil
	})
	p.RegisterMCP(req, server)

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	toolsRes, err := cs.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range toolsRes.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"custom_ping", "orders_list", "orders_get"} {
		if !names[want] {
			t.Fatalf("missing tool %q in composed server: %+v", want, names)
		}
	}

	callRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "custom_ping", Arguments: map[string]any{}})
	if err != nil || callRes.IsError {
		t.Fatalf("custom_ping failed: res=%+v err=%v", callRes, err)
	}
	if callRes.Content[0].(*mcp.TextContent).Text != "pong" {
		t.Fatalf("unexpected custom_ping response: %+v", callRes.Content)
	}

	promptsRes, err := cs.ListPrompts(ctx, &mcp.ListPromptsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(promptsRes.Prompts) != 1 || promptsRes.Prompts[0].Name != "ops_guide" {
		t.Fatalf("unexpected prompts: %+v", promptsRes.Prompts)
	}
}

func TestMCPCatalogModeSearchAndExecute(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithMCP(asaka.MCPConfig{
			Name:            "Catalog MCP",
			CatalogMode:     true,
			MaxCatalogCalls: 5,
		})
	}).WithToken("test")

	if _, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id, title, owner_id, amount, tenant_id) VALUES (1, 'Alpha', 1, 100, 1), (2, 'Beta', 2, 200, 1)`); err != nil {
		t.Fatal(err)
	}

	// Only search_tools and execute_tools should be advertised directly.
	listResp := mcpRPC(t, c, "tools/list", map[string]any{})
	tools := listResp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("expected 2 catalog tools, got %d: %+v", len(tools), tools)
	}

	// Search by keyword.
	search := mcpCall(t, c, "search_tools", map[string]any{"query": "touch", "resource": "docs"})
	if search["isError"] == true {
		t.Fatalf("search_tools failed: %+v", search)
	}
	sc := search["structuredContent"].(map[string]any)
	found := sc["tools"].([]any)
	if len(found) != 1 || found[0].(map[string]any)["name"] != "docs_touch" {
		t.Fatalf("expected docs_touch in search results, got %+v", found)
	}

	// Execute docs_list and an unknown tool in one batch.
	exec := mcpCall(t, c, "execute_tools", map[string]any{
		"calls": []map[string]any{
			{"name": "docs_list", "arguments": map[string]any{}},
			{"name": "nonexistent_tool", "arguments": map[string]any{}},
		},
	})
	if exec["isError"] == true {
		t.Fatalf("partial success should not mark whole batch as error: %+v", exec)
	}
	results := exec["structuredContent"].(map[string]any)["results"].([]any)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	first := results[0].(map[string]any)
	if first["is_error"] == true {
		t.Fatalf("docs_list inside execute_tools failed: %+v", first)
	}
	second := results[1].(map[string]any)
	if second["is_error"] != true {
		t.Fatalf("unknown tool should fail: %+v", second)
	}

	// Verify CatalogMinTools auto-triggers catalog mode when threshold is met.
	cAuto := mcpClient(t, func(p *asaka.Panel) {
		p.WithMCP(asaka.MCPConfig{Name: "Auto Catalog", CatalogMinTools: 3})
	}).WithToken("test")
	autoTools := mcpRPC(t, cAuto, "tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	if len(autoTools) != 2 {
		t.Fatalf("expected CatalogMinTools=3 to collapse 3 tools into 2 catalog tools, got %d", len(autoTools))
	}
}

func TestMCPResourcesAndTemplates(t *testing.T) {
	c := mcpClient(t).WithToken("test")
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `INSERT INTO rs_docs (id, title, owner_id, amount, tenant_id) VALUES (1, 'Mine', 1, 50, 1), (2, 'NotMine', 2, 80, 1), (3, 'OtherTenant', 1, 90, 2)`); err != nil {
		t.Fatal(err)
	}

	// resources/list exposes asaka://panel/schema
	resList := mcpRPC(t, c, "resources/list", map[string]any{})["result"].(map[string]any)["resources"].([]any)
	if len(resList) != 1 || resList[0].(map[string]any)["uri"] != "asaka://panel/schema" {
		t.Fatalf("unexpected resources/list: %+v", resList)
	}

	// resources/templates/list exposes schema and record templates
	tplList := mcpRPC(t, c, "resources/templates/list", map[string]any{})["result"].(map[string]any)["resourceTemplates"].([]any)
	uris := map[string]bool{}
	for _, raw := range tplList {
		uris[raw.(map[string]any)["uriTemplate"].(string)] = true
	}
	if !uris["asaka://schema/{slug}"] || !uris["asaka://resources/{slug}/{id}"] {
		t.Fatalf("unexpected templates: %+v", uris)
	}

	// Read panel schema (must include docs, must not include private)
	panelRead := mcpRPC(t, c, "resources/read", map[string]any{"uri": "asaka://panel/schema"})
	panelText := panelRead["result"].(map[string]any)["contents"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(panelText, `"docs"`) || strings.Contains(panelText, `"private"`) {
		t.Fatalf("unexpected panel schema: %s", panelText)
	}

	// Read single resource schema
	schemaRead := mcpRPC(t, c, "resources/read", map[string]any{"uri": "asaka://schema/docs"})
	schemaText := schemaRead["result"].(map[string]any)["contents"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(schemaText, `"docs"`) {
		t.Fatalf("unexpected resource schema: %s", schemaText)
	}

	// Read owned record via resource template
	recRead := mcpRPC(t, c, "resources/read", map[string]any{"uri": "asaka://resources/docs/1"})
	recText := recRead["result"].(map[string]any)["contents"].([]any)[0].(map[string]any)["text"].(string)
	var recJSON map[string]any
	if err := json.Unmarshal([]byte(recText), &recJSON); err != nil {
		t.Fatalf("invalid record JSON: %v", err)
	}
	if recJSON["data"].(map[string]any)["title"] != "Mine" {
		t.Fatalf("unexpected record payload: %+v", recJSON)
	}

	// Reading another user's record, another tenant's record, or private resource must fail
	for _, deniedURI := range []string{
		"asaka://resources/docs/2",
		"asaka://resources/docs/3",
		"asaka://resources/private/1",
		"asaka://schema/private",
	} {
		resp := mcpRPC(t, c, "resources/read", map[string]any{"uri": deniedURI})
		if resp["error"] == nil {
			t.Fatalf("expected error reading %s, got %+v", deniedURI, resp)
		}
	}
}

func TestMCPPrompts(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithMCP(asaka.MCPConfig{
			Name: "Prompt MCP",
			Prompts: []asaka.MCPPrompt{
				{
					Name:        "month_close",
					Title:       "Month Close Checklist",
					Description: "Steps for closing a billing period.",
					Arguments: []asaka.MCPPromptArgument{
						{Name: "month", Description: "YYYY-MM", Required: true},
					},
					Content: "Close billing for {{month}} after checking pending approvals.",
				},
				{
					Name:        "dynamic_brief",
					Description: "Dynamic prompt built per request.",
					Build: func(r *web.Request, args map[string]string) (string, error) {
						return "Tenant=" + r.Header.Get("X-Asaka-Tenant") + " Focus=" + args["focus"], nil
					},
				},
			},
		})
		p.Resources[0].MCPPrompts = []asaka.MCPPrompt{{
			Name:        "docs_review_policy",
			Description: "Document review rules.",
			Content:     "Always inspect document versions before touching records.",
		}}
	}).WithToken("test")

	list := mcpRPC(t, c, "prompts/list", map[string]any{})["result"].(map[string]any)["prompts"].([]any)
	if len(list) != 3 {
		t.Fatalf("expected 3 prompts, got %d: %+v", len(list), list)
	}

	// Static template substitution
	got := mcpRPC(t, c, "prompts/get", map[string]any{
		"name":      "month_close",
		"arguments": map[string]string{"month": "2026-12"},
	})
	text := got["result"].(map[string]any)["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if text != "Close billing for 2026-12 after checking pending approvals." {
		t.Fatalf("unexpected prompt text: %q", text)
	}

	// Missing required argument fails
	missing := mcpRPC(t, c, "prompts/get", map[string]any{"name": "month_close"})
	if missing["error"] == nil {
		t.Fatalf("expected error for missing required prompt argument, got %+v", missing)
	}

	// Dynamic prompt builder
	dyn := mcpRPC(t, c.WithHeader("X-Asaka-Tenant", "1"), "prompts/get", map[string]any{
		"name":      "dynamic_brief",
		"arguments": map[string]string{"focus": "overdue"},
	})
	dynText := dyn["result"].(map[string]any)["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if dynText != "Tenant=1 Focus=overdue" {
		t.Fatalf("unexpected dynamic prompt text: %q", dynText)
	}
}

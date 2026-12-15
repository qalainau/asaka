package asakatest_test

import (
	"testing"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/asaka/asakatest"
	"go.laravel.com/auth"
	"go.laravel.com/web"
)

type mcpTestUser struct{ ID string }

func (u mcpTestUser) AuthIdentifier() string    { return u.ID }
func (u mcpTestUser) AuthPassword() string      { return "" }
func (u mcpTestUser) AuthRememberToken() string { return "" }

func TestMCPTesterFluentAssertions(t *testing.T) {
	panel := asaka.New("Admin", "/admin").
		WithoutAuth().
		WithDialect(asaka.DialectSQLite).
		WithAPI(asaka.APIConfig{
			Guard: auth.Via(func(r *web.Request) (*mcpTestUser, error) {
				if r.BearerToken() == "secret" {
					return &mcpTestUser{ID: "1"}, nil
				}
				return nil, nil
			}),
		}).
		WithMCP(asaka.MCPConfig{
			Name:        "AsakaTest MCP",
			CatalogMode: true,
			Prompts: []asaka.MCPPrompt{{
				Name:        "sop",
				Description: "Standard operating procedure",
				Arguments:   []asaka.MCPPromptArgument{{Name: "team", Required: true}},
				Content:     "SOP for {{team}}",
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

	unauth := asakatest.NewMCPPanel(t, panel)

	// Unauthenticated request returns 401.
	if rec := unauth.RawPost(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); rec.Code != 401 {
		t.Fatalf("expected 401 without token, got %d: %s", rec.Code, rec.Body.String())
	}

	mcp := unauth.WithToken("secret")

	init := mcp.Initialize()
	if info := init["serverInfo"].(map[string]any); info["name"] != "AsakaTest MCP" {
		t.Fatalf("unexpected serverInfo: %+v", info)
	}

	tools := mcp.ListTools()
	if len(tools) != 2 {
		t.Fatalf("expected 2 catalog tools, got %d", len(tools))
	}

	mcp.CallTool("search_tools", map[string]any{"query": "orders"}).
		AssertOK().
		AssertTextContains("Found 2 matching tools").
		AssertStructuredPath("total", 2).
		AssertStructuredCount("tools", 2).
		AssertStructuredPath("tools.0.resource", "orders")

	mcp.CallTool("execute_tools", map[string]any{
		"calls": []map[string]any{{"name": "unknown_tool"}},
	}).AssertError().AssertStructuredPath("results.0.is_error", true)

	resources := mcp.ListResources()
	if len(resources) != 1 || resources[0]["uri"] != "asaka://panel/schema" {
		t.Fatalf("unexpected resources: %+v", resources)
	}
	mcp.ReadResource("asaka://panel/schema").
		AssertMIMEType("application/json").
		AssertContains(`"orders"`)

	templates := mcp.ListResourceTemplates()
	if len(templates) != 2 {
		t.Fatalf("expected 2 resource templates, got %d", len(templates))
	}

	prompts := mcp.ListPrompts()
	if len(prompts) != 1 || prompts[0]["name"] != "sop" {
		t.Fatalf("unexpected prompts: %+v", prompts)
	}
	mcp.GetPrompt("sop", map[string]string{"team": "billing"}).
		AssertContains("SOP for billing")
}

package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/web"
)

func TestAssistantWidgetsRefreshAndPrivacy(t *testing.T) {
	model := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "w", Name: "widget_sales", Input: json.RawMessage(`{"period":"week"}`)}}}}}
	visible := true
	calls := 0
	var panel *asaka.Panel
	var seenTenant string
	var seenFilters map[string]string
	c := mcpClient(t, func(p *asaka.Panel) {
		panel = p
		widget := asaka.CustomWidget("sales", "Sales", "pivot", func(ctx context.Context, filters map[string]string) (any, error) {
			calls++
			seenFilters = filters
			request, ok := ctx.(*web.Request)
			if !ok {
				t.Fatal("resolver did not receive request context")
			}
			seenTenant, _ = panel.SelectedTenantID(request)
			return map[string]any{"value": "PRIVATE_SENTINEL"}, nil
		}).WithFilters(asaka.SelectFilter("period", "Period", []asaka.Option{{Value: "week", Label: "This week"}, {Value: "month", Label: "This month"}})).WithVisible(func(context.Context) bool { return visible })
		p.Widgets = []asaka.Widget{widget}
		p.Resources[0].Policy = asaka.Policy{}
		p.Resources[0].HeaderWidgets = []asaka.Widget{widget}
		p.Resources[0].FooterWidgets = []asaka.Widget{widget}
		p.RegisterPages(&asaka.Page{Slug: "widgets", Title: "Widgets", Widgets: []asaka.Widget{widget}})
		p.WithAssistant(asaka.AssistantConfig{Model: model, Widgets: []asaka.Widget{widget}, Charts: true, PerMinute: 1000})
	})
	out := c.PostJSON("/admin/assistant", map[string]any{"message": "Show sales"}).AssertOK().JSON[map[string]any]()
	if calls != 1 || seenTenant != "1" || seenFilters["period"] != "week" {
		t.Fatal(calls, seenTenant, seenFilters)
	}
	item := out["items"].([]any)[2].(map[string]any)["results"].([]any)[0].(map[string]any)
	if strings.Contains(item["content"].(string), "PRIVATE_SENTINEL") {
		t.Fatal(item)
	}
	display := item["display"].(map[string]any)
	if display["widget"].(map[string]any)["data"].(map[string]any)["value"] != "PRIVATE_SENTINEL" {
		t.Fatal(display)
	}
	for _, request := range model.requests {
		b, _ := json.Marshal(request)
		if strings.Contains(string(b), "PRIVATE_SENTINEL") {
			t.Fatal("data reached model")
		}
	}
	count := len(model.requests)
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_sales", "input": map[string]any{"period": "month"}}).AssertOK().AssertSee("PRIVATE_SENTINEL")
	if len(model.requests) != count || calls != 2 || seenFilters["period"] != "month" || seenTenant != "1" {
		t.Fatal(model.requests, calls, seenFilters, seenTenant)
	}
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_sales", "input": map[string]any{}}).AssertOK()
	if len(seenFilters) != 0 {
		t.Fatal(seenFilters)
	}
	for _, input := range []any{map[string]any{"period": "invalid"}, map[string]any{"period": 3}, map[string]any{"sql": "select *"}, []string{"week"}} {
		c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_sales", "input": input}).AssertStatus(422)
	}
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "show_chart", "input": map[string]any{}}).AssertStatus(404)
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_unknown", "input": map[string]any{}}).AssertStatus(404)
	visible = false
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_sales", "input": map[string]any{}}).AssertStatus(404)
	c.PostJSON("/admin/assistant", map[string]any{"message": "Tools?"}).AssertOK()
	for _, tool := range model.requests[len(model.requests)-1].Tools {
		if tool.Name == "widget_sales" {
			t.Fatal("hidden widget offered")
		}
	}
	// Switching tenants is reflected in resolver context without another model call.
	c.PostJSON("/admin/tenant/switch", map[string]any{"tenant_id": "2"}).AssertOK()
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_sales", "input": map[string]any{}}).AssertStatus(404)
	visible = true
	c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_sales", "input": map[string]any{}}).AssertOK()
	if seenTenant != "2" {
		t.Fatal(seenTenant)
	}
	// Dashboards, custom pages and resource header/footer share payload and visibility.
	apiSeed(t, c, 1, "Alpha")
	for _, url := range []string{"/admin", "/admin/pages/widgets", "/admin/docs", "/admin/docs/create"} {
		visible = true
		c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(url).AssertOK().AssertSee("PRIVATE_SENTINEL")
		if seenTenant != "2" {
			t.Fatal(url, seenTenant)
		}
		visible = false
		before := calls
		response := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(url).AssertOK()
		if strings.Contains(response.Body, "PRIVATE_SENTINEL") || calls != before {
			t.Fatal("hidden widget resolved or sent", url, response.Body)
		}
	}
}

func TestAssistantWidgetEnumFailureAndTableCap(t *testing.T) {
	model := &scriptedAssistant{replies: []asaka.AssistantReply{{ToolCalls: []asaka.AssistantToolCall{{ID: "w", Name: "widget_rows", Input: json.RawMessage(`{"period":"bad"}`)}}}}}
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: model, Widgets: []asaka.Widget{
			asaka.TableWidget("rows", "Rows", nil, func(context.Context, map[string]string) ([]map[string]any, error) {
				calls++
				rows := make([]map[string]any, 250)
				for i := range rows {
					rows[i] = map[string]any{"id": i}
				}
				return rows, nil
			}).WithFilters(asaka.SelectFilter("period", "Period", []asaka.Option{{Value: "week"}})),
		}})
	})
	out := c.PostJSON("/admin/assistant", map[string]any{"message": "Show rows"}).AssertOK().JSON[map[string]any]()
	result := out["items"].([]any)[2].(map[string]any)["results"].([]any)[0].(map[string]any)
	if result["is_error"] != true || calls != 0 {
		t.Fatal(result, calls)
	}
	display := c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_rows", "input": map[string]any{}}).AssertOK().JSON[map[string]any]()["display"].(map[string]any)
	if len(display["widget"].(map[string]any)["rows"].([]any)) != 200 {
		t.Fatal(display)
	}
}

func TestWidgetReviewDashboardNonJSON(t *testing.T) {
	for _, kind := range []string{"custom", "table"} {
		t.Run(kind, func(t *testing.T) {
			var w asaka.Widget
			if kind == "custom" {
				w = asaka.CustomWidget("invalid", "Invalid", "pivot", func(context.Context, map[string]string) (any, error) {
					return map[string]any{"number": math.NaN()}, nil
				})
			} else {
				w = asaka.TableWidget("invalid", "Invalid", nil, func(context.Context, map[string]string) ([]map[string]any, error) {
					return []map[string]any{{"number": math.NaN()}}, nil
				})
			}
			c := mcpClient(t, func(p *asaka.Panel) {
				p.Widgets = []asaka.Widget{w}
				p.WithAssistant(asaka.AssistantConfig{Model: &scriptedAssistant{}, Widgets: []asaka.Widget{w}})
			})
			response := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin").AssertOK()
			if strings.Contains(response.Body, `"number"`) {
				t.Fatal(response.Body)
			}
			c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_invalid"}).AssertStatus(500)
		})
	}
}

func TestWidgetReviewContextAndPrompt(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			model := &scriptedAssistant{}
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				cfg := asaka.AssistantConfig{Model: model, Charts: enabled}
				if enabled {
					cfg.Widgets = []asaka.Widget{asaka.StatsWidget("orders-get", "", func(context.Context, map[string]string) ([]asaka.WidgetStat, error) { calls++; return nil, nil })}
				}
				p.WithAssistant(cfg)
			})
			c.PostJSON("/admin/assistant", map[string]any{"message": "Hello", "context": map[string]any{"resource": "widget_orders", "id": 1}}).AssertOK()
			if calls != 0 {
				t.Fatal("widget used as resource get")
			}
			system := model.requests[0].System
			if strings.Contains(system, "widget_*") != enabled || strings.Contains(system, "show_chart") != enabled {
				t.Fatal(system)
			}
		})
	}
}

func TestWidgetReviewRefreshBuckets(t *testing.T) {
	for _, first := range []string{"page", "widget"} {
		t.Run(first, func(t *testing.T) {
			c := mcpClient(t, func(p *asaka.Panel) {
				p.Resources[0].Policy = asaka.Policy{}
				p.WithAssistant(asaka.AssistantConfig{Model: &scriptedAssistant{}, PerMinute: 1, Widgets: []asaka.Widget{asaka.StatsWidget("stats", "", nil)}})
			})
			bodies := map[string]any{"page": map[string]any{"tool": "docs_list", "input": map[string]any{}}, "widget": map[string]any{"tool": "widget_stats", "input": map[string]any{}}}
			other := "page"
			if first == "page" {
				other = "widget"
			}
			c.PostJSON("/admin/assistant/"+first, bodies[first]).AssertOK()
			c.PostJSON("/admin/assistant/"+first, bodies[first]).AssertStatus(429)
			c.PostJSON("/admin/assistant/"+other, bodies[other]).AssertOK()
		})
	}
}

func TestWidgetReviewRefreshVisibilityRace(t *testing.T) {
	for _, panicVisible := range []bool{false, true} {
		t.Run(fmt.Sprint(panicVisible), func(t *testing.T) {
			checks := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				p.WithAssistant(asaka.AssistantConfig{Model: &scriptedAssistant{}, Widgets: []asaka.Widget{asaka.StatsWidget("stats", "", nil).WithVisible(func(context.Context) bool {
					checks++
					if panicVisible {
						panic("private")
					}
					return checks < 3
				})}})
			})
			c.PostJSON("/admin/assistant/widget", map[string]any{"tool": "widget_stats"}).AssertStatus(404)
		})
	}
}

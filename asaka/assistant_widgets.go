package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/web"
)

var assistantWidgetFilterName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

var assistantWidgetNameChars = regexp.MustCompile(`[^a-z0-9_]`)

func assistantWidgetName(id string) string {
	return "widget_" + assistantWidgetNameChars.ReplaceAllString(strings.ToLower(id), "_")
}

func (p *Panel) assistantWidgetError() error {
	ids, names := map[string]bool{}, map[string]bool{}
	for _, w := range p.assistant.Widgets {
		name := assistantWidgetName(w.ID)
		if strings.TrimSpace(w.ID) == "" || !mcpToolName.MatchString(name) || ids[w.ID] || names[name] {
			return fmt.Errorf("asaka: invalid or duplicate assistant widget %q tool %q", w.ID, name)
		}
		ids[w.ID], names[name] = true, true
		filters := map[string]bool{}
		for _, f := range w.Filters {
			if !assistantWidgetFilterName.MatchString(f.Name) || filters[f.Name] {
				return fmt.Errorf("asaka: widget %q has invalid or duplicate filter %q", w.ID, f.Name)
			}
			filters[f.Name] = true
		}
	}
	// Resource tools must not overwrite an assistant-only widget tool.
	for _, res := range p.Resources {
		if res == nil || !res.API {
			continue
		}
		for _, op := range []string{"list", "get"} {
			if names[res.Slug+"_"+op] || p.assistant.Charts && res.Slug+"_"+op == "show_chart" {
				return fmt.Errorf("asaka: assistant tool name collision %q", res.Slug+"_"+op)
			}
		}
		for _, group := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, a := range group {
				if a.API && (names[res.Slug+"_"+a.Name] || p.assistant.Charts && res.Slug+"_"+a.Name == "show_chart") {
					return fmt.Errorf("asaka: assistant tool name collision %q", res.Slug+"_"+a.Name)
				}
			}
		}
	}
	return nil
}

func (m *mcpRequest) addAssistantWidgets() {
	if m.p.assistant == nil {
		return
	}
	if m.tools == nil {
		m.tools = map[string]assistantBinding{}
	}
	tenantAvailable := !m.p.tenantUnknown(m.r, nil)
	for _, widget := range m.p.assistant.Widgets {
		w := widget
		if !tenantAvailable || !w.available(m.r) {
			continue
		}
		props := map[string]any{}
		for _, f := range w.Filters {
			values, labels := []string{}, []string{}
			for _, o := range f.Options {
				values = append(values, o.Value)
				labels = append(labels, o.Value+"="+o.Label)
			}
			props[f.Name] = map[string]any{"type": "string", "enum": values, "description": f.Label + " options: " + strings.Join(labels, ", ")}
		}
		name := assistantWidgetName(w.ID)
		m.tools[name] = assistantBinding{widget: &w, operation: "widget", tool: AssistantTool{Name: name, Description: strings.TrimSpace(w.Heading+" "+w.Description) + ". Shows it to the user; you will not see the data.", InputSchema: map[string]any{"type": "object", "properties": props, "additionalProperties": false}}}
	}
	if m.p.assistant.Charts {
		m.tools["show_chart"] = assistantBinding{generated: true, tool: AssistantTool{Name: "show_chart", Description: "Draw a chart from data already in the conversation; this is not linked to live data.", InputSchema: assistantChartSchema()}}
	}
}

func assistantChartSchema() map[string]any {
	text := map[string]any{"type": "string", "maxLength": 80}
	number := map[string]any{"type": "number"}
	point := map[string]any{"type": "object", "properties": map[string]any{"x": number, "y": number, "r": number, "label": text}, "required": []string{"x", "y"}, "additionalProperties": false}
	dataset := map[string]any{"type": "object", "properties": map[string]any{"label": text, "data": map[string]any{"type": "array", "maxItems": 500, "items": number}, "points": map[string]any{"type": "array", "maxItems": 500, "items": point}}, "required": []string{"label"}, "additionalProperties": false, "oneOf": []any{map[string]any{"required": []string{"data"}}, map[string]any{"required": []string{"points"}}}}
	return map[string]any{"type": "object", "properties": map[string]any{"title": text, "type": map[string]any{"type": "string", "enum": []string{ChartLine, ChartBar, ChartArea, ChartPie, ChartDoughnut, ChartScatter, ChartBubble, ChartRadar, ChartPolarArea}}, "labels": map[string]any{"type": "array", "maxItems": 100, "items": text}, "datasets": map[string]any{"type": "array", "maxItems": 8, "items": dataset}, "x_label": text, "y_label": text}, "required": []string{"title", "type", "labels", "datasets"}, "additionalProperties": false}
}

func assistantValidateInput(schema map[string]any, input json.RawMessage) error {
	var args map[string]any
	if err := json.Unmarshal(input, &args); err != nil || args == nil {
		return fmt.Errorf("input must be a JSON object with finite numbers")
	}
	resolved, err := resolveMCPSchema(schema)
	if err != nil {
		return err
	}
	return resolved.Validate(args)
}

func (m *mcpRequest) executeAssistant(ctx context.Context, b assistantBinding, input json.RawMessage) (result *mcp.CallToolResult, display any) {
	if b.widget == nil && !b.generated {
		return m.execute(ctx, b, input), nil
	}
	// Resolver errors (including panics) must never expose application data to the model.
	defer func() {
		if recover() != nil {
			result, display = mcpFailure("Widget could not be shown"), nil
		}
	}()
	request := m.r.WithContext(ctx)
	defer m.p.tenantChoice.Delete(request)
	if b.widget != nil && (m.p.tenantUnknown(request, nil) || !b.widget.available(request)) {
		return mcpFailure("not available"), nil
	}
	if err := assistantValidateInput(b.tool.InputSchema, input); err != nil {
		return mcpFailure("Fix the tool input: " + err.Error()), nil
	}
	if b.generated {
		return assistantGeneratedChart(input)
	}
	values := map[string]string{}
	_ = json.Unmarshal(input, &values)
	w := b.widget
	payload := resolveSingleWidget(request, *w, maps.Clone(values))
	if payload.resolveError == errWidgetUnavailable {
		return mcpFailure("not available"), nil
	}
	if payload.resolveError != nil {
		return mcpFailure("Widget could not be shown"), nil
	}
	if len(payload.Rows) > 200 {
		payload.Rows = payload.Rows[:200]
	}
	if _, err := json.Marshal(payload); err != nil {
		return mcpFailure("Widget could not be shown"), nil
	}
	result = &mcp.CallToolResult{StructuredContent: map[string]any{"shown": w.ID, "heading": w.Heading, "filters": values}}
	return result, map[string]any{"kind": "widget", "tool": b.tool.Name, "input": values, "widget": payload, "filters": w.Filters, "values": values}
}

func assistantGeneratedChart(input json.RawMessage) (*mcp.CallToolResult, any) {
	var body struct {
		Title string `json:"title"`
		Type  string `json:"type"`
		ChartData
	}
	if err := json.Unmarshal(input, &body); err != nil {
		return mcpFailure("Fix the chart: use finite numbers"), nil
	}
	if err := validateAssistantChart(body.Title, body.Type, body.ChartData); err != nil {
		return mcpFailure("Fix the chart: " + err.Error()), nil
	}
	return &mcp.CallToolResult{StructuredContent: map[string]any{"shown": "chart"}}, map[string]any{"kind": "chart", "generated": true, "chart_type": body.Type, "chart": body.ChartData, "title": body.Title}
}

func validateAssistantChart(title, kind string, chart ChartData) error {
	if kind == "" || !IsChartType(kind) {
		return fmt.Errorf("choose one of the nine supported chart types")
	}
	if len(chart.Labels) > 100 || len(chart.Datasets) > 8 {
		return fmt.Errorf("use at most 100 labels and 8 datasets")
	}
	labels := append([]string{title, chart.XLabel, chart.YLabel}, chart.Labels...)
	count := 0
	for _, ds := range chart.Datasets {
		labels = append(labels, ds.Label)
		count += len(ds.Data) + len(ds.Points)
		for _, v := range ds.Data {
			if !finite(v) {
				return fmt.Errorf("all numbers must be finite")
			}
		}
		for _, pt := range ds.Points {
			labels = append(labels, pt.Label)
			if !finite(pt.X) || !finite(pt.Y) || !finite(pt.R) {
				return fmt.Errorf("all numbers must be finite")
			}
		}
	}
	if count > 500 {
		return fmt.Errorf("use at most 500 points total")
	}
	for _, label := range labels {
		if utf8.RuneCountInString(label) > 80 {
			return fmt.Errorf("labels must be at most 80 characters")
		}
	}
	return nil
}

// handleAssistantWidget refreshes an allowed widget without invoking the model.
func (p *Panel) handleAssistantWidget(r *web.Request) *web.Response {
	var body struct {
		Tool  string          `json:"tool"`
		Input json.RawMessage `json:"input"`
	}
	if response := p.assistantBody(r, &body); response != nil {
		return response
	}
	if response := p.assistantLimit(r, false, "widget"); response != nil {
		return response
	}
	m := p.assistantTools(r)
	b, ok := m.tools[body.Tool]
	if !ok || b.widget == nil || !b.widget.available(r) {
		return apiErrorResponse(404)
	}
	if len(body.Input) == 0 {
		body.Input = json.RawMessage(`{}`)
	}
	if assistantValidateInput(b.tool.InputSchema, body.Input) != nil {
		return apiErrorResponse(422)
	}
	result, display := m.executeAssistant(r.Context(), b, body.Input)
	if result.IsError {
		if assistantContent(result) == "not available" {
			return apiErrorResponse(404)
		}
		return apiErrorResponse(500)
	}
	return web.JSON(map[string]any{"display": display})
}

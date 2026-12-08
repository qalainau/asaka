package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"

	"go.laravel.com/routing"
)

func TestAssistantWidgetStartupValidation(t *testing.T) {
	for name, widgets := range map[string][]Widget{
		"empty":                {StatsWidget("", "", nil)},
		"duplicate":            {StatsWidget("same", "", nil), TableWidget("same", "", nil, nil)},
		"normalized collision": {StatsWidget("A-b", "", nil), StatsWidget("a_b", "", nil)},
		"range filter":         {StatsWidget("a", "", nil).WithFilters(DateRangeFilter("date", "Date"))},
		"missing options":      {StatsWidget("a", "", nil).WithFilters(SelectFilter("date", "Date", nil))},
		"duplicate filter":     {StatsWidget("a", "", nil).WithFilters(SelectFilter("x", "X", []Option{{Value: "a"}}), SelectFilter("x", "X", []Option{{Value: "b"}}))},
		"chart":                {ChartWidget("a", "", "unknown", nil)},
		"custom stats":         {CustomWidget("a", "", "stats", nil)},
		"custom chart":         {CustomWidget("a", "", "chart", nil)},
		"custom table":         {CustomWidget("a", "", "table", nil)},
	} {
		t.Run(name, func(t *testing.T) {
			p := New("Widgets", "/admin").WithoutAuth().Register(&Resource{Slug: "docs", Table: "docs", API: true}).WithAssistant(AssistantConfig{Model: internalAssistant{}, Widgets: widgets})
			if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err == nil {
				t.Fatal("Package accepted invalid widgets")
			}
			defer func() {
				if recover() == nil {
					t.Fatal("Mount accepted invalid widgets")
				}
			}()
			p.Mount(routing.New())
		})
	}
}

func TestAssistantGeneratedChartValidation(t *testing.T) {
	good := ChartData{Labels: []string{"One"}, Datasets: []ChartDataset{{Label: "Series", Data: []float64{1}}}}
	for _, kind := range []string{ChartLine, ChartBar, ChartArea, ChartPie, ChartDoughnut, ChartScatter, ChartBubble, ChartRadar, ChartPolarArea} {
		if err := validateAssistantChart("Title", kind, good); err != nil {
			t.Fatal(err)
		}
	}
	for name, chart := range map[string]ChartData{
		"labels":            {Labels: make([]string, 101)},
		"datasets":          {Datasets: make([]ChartDataset, 9)},
		"points":            {Datasets: []ChartDataset{{Data: make([]float64, 501)}}},
		"total":             {Datasets: []ChartDataset{{Data: make([]float64, 300)}, {Points: make([]ChartPoint, 201)}}},
		"long label":        {Labels: []string{strings.Repeat("界", 81)}},
		"long point label":  {Datasets: []ChartDataset{{Points: []ChartPoint{{Label: strings.Repeat("x", 81)}}}}},
		"NaN":               {Datasets: []ChartDataset{{Data: []float64{math.NaN()}}}},
		"Infinity":          {Datasets: []ChartDataset{{Points: []ChartPoint{{X: math.Inf(1)}}}}},
		"negative Infinity": {Datasets: []ChartDataset{{Points: []ChartPoint{{Y: math.Inf(-1)}}}}},
		"radius":            {Datasets: []ChartDataset{{Points: []ChartPoint{{R: math.NaN()}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			if validateAssistantChart("Title", ChartBar, chart) == nil {
				t.Fatal("accepted invalid chart")
			}
		})
	}
	for _, raw := range []string{`{"title":"T","type":"bar","labels":[],"datasets":[{"label":"S","data":[1e999]}]}`, `{"title":"T","type":"unknown","labels":[],"datasets":[]}`, `{"title":"T","type":"bar","labels":[],"datasets":[{"label":"S","data":[null]}]}`} {
		if assistantValidateInput(assistantChartSchema(), json.RawMessage(raw)) == nil {
			t.Fatal("accepted", raw)
		}
	}
}

func TestAssistantWidgetPrivateContentAndErrors(t *testing.T) {
	for _, mode := range []string{"ok", "error", "panic", "hidden"} {
		t.Run(mode, func(t *testing.T) {
			w := CustomWidget("pivot", "Pivot", "pivot", func(context.Context, map[string]string) (any, error) {
				if mode == "error" {
					return nil, errors.New("SENTINEL")
				}
				if mode == "panic" {
					panic("SENTINEL")
				}
				return map[string]any{"private": "SENTINEL"}, nil
			}).WithVisible(func(context.Context) bool { return mode != "hidden" })
			r := i18nRequest("en")
			m := &mcpRequest{p: New("Widgets", "/admin").WithAssistant(AssistantConfig{Model: internalAssistant{}, Widgets: []Widget{w}}), r: r}
			m.addAssistantWidgets()
			if mode == "hidden" {
				if len(m.tools) != 0 {
					t.Fatal("hidden tool offered")
				}
				return
			}
			result, display := m.executeAssistant(r.Context(), m.tools["widget_pivot"], json.RawMessage(`{}`))
			if strings.Contains(assistantContent(result), "SENTINEL") {
				t.Fatal("resolver data reached model")
			}
			if mode == "ok" {
				data, _ := json.Marshal(display)
				if !strings.Contains(string(data), "SENTINEL") {
					t.Fatal("missing UI data")
				}
			} else if !result.IsError || display != nil {
				t.Fatal(result, display)
			}
		})
	}
}

func TestWidgetCustomPayloadAndVisibility(t *testing.T) {
	var called atomic.Int32 // widgets resolve in parallel goroutines
	w := CustomWidget("pivot", "Pivot", "pivot", func(context.Context, map[string]string) (any, error) {
		called.Add(1)
		return map[string]any{"total": 42}, nil
	})
	hidden := w.WithVisible(func(context.Context) bool { return false })
	for _, widgets := range [][]Widget{{hidden}, {hidden, hidden}, {w, hidden, w}} {
		called.Store(0)
		payload := resolveWidgets(context.Background(), widgets, nil)
		if len(payload) != int(called.Load()) {
			t.Fatal(payload, called.Load())
		}
		for _, p := range payload {
			if fmt.Sprint(p.Data) != "map[total:42]" {
				t.Fatal(p)
			}
		}
	}
}

func TestAssistantWidgetToolsAreOptInAndGeneratedChartDisplay(t *testing.T) {
	r := i18nRequest("en")
	for _, enabled := range []bool{false, true} {
		p := New("Widgets", "/admin").WithAssistant(AssistantConfig{Model: internalAssistant{}, Charts: enabled})
		// A dashboard widget alone must never become an assistant tool.
		p.Widgets = []Widget{StatsWidget("dashboard", "Dashboard", nil)}
		m := &mcpRequest{p: p, r: r}
		m.addAssistantWidgets()
		_, ok := m.tools["show_chart"]
		if ok != enabled || len(m.tools) != map[bool]int{true: 1, false: 0}[enabled] {
			t.Fatal(m.tools)
		}
		if enabled {
			input := json.RawMessage(`{"title":"Conversation","type":"bar","labels":["One"],"datasets":[{"label":"Series","data":[2]}]}`)
			result, display := m.executeAssistant(r.Context(), m.tools["show_chart"], input)
			if result.IsError || assistantContent(result) != `{"shown":"chart"}` {
				t.Fatal(result)
			}
			d := display.(map[string]any)
			if d["generated"] != true || d["chart_type"] != "bar" || d["chart"].(ChartData).Datasets[0].Data[0] != 2 {
				t.Fatal(d)
			}
		}
	}
}

func TestAssistantWidgetVisibilityIsRechecked(t *testing.T) {
	r := i18nRequest("en")
	visible := true
	calls := 0
	w := StatsWidget("stats", "Stats", func(context.Context, map[string]string) ([]WidgetStat, error) { calls++; return nil, nil }).WithVisible(func(context.Context) bool { return visible })
	m := &mcpRequest{p: New("Widgets", "/admin").WithAssistant(AssistantConfig{Model: internalAssistant{}, Widgets: []Widget{w}}), r: r}
	m.addAssistantWidgets()
	b := m.tools["widget_stats"]
	visible = false
	result, display := m.executeAssistant(r.Context(), b, json.RawMessage(`{}`))
	if !result.IsError || assistantContent(result) != "not available" || display != nil || calls != 0 {
		t.Fatal(result, display, calls)
	}
}

func TestWidgetReviewNames(t *testing.T) {
	for _, tc := range []struct{ id, filter, want string }{
		{strings.Repeat("x", 58), "ok", "widget_" + strings.Repeat("x", 58)},
		{"sales", "bad name", "bad name"},
		{"sales", strings.Repeat("x", 65), strings.Repeat("x", 65)},
	} {
		p := New("Widgets", "/admin").WithAssistant(AssistantConfig{Model: internalAssistant{}, Widgets: []Widget{StatsWidget(tc.id, "", nil).WithFilters(SelectFilter(tc.filter, "", []Option{{Value: "a"}}))}})
		if err := p.assistantWidgetError(); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.id) {
			t.Fatalf("error: %v", err)
		}
	}
	p := New("Widgets", "/admin").WithAssistant(AssistantConfig{Model: internalAssistant{}, Widgets: []Widget{StatsWidget("sales", "", nil).WithFilters(SelectFilter("a.b-c_d", "", []Option{{Value: "a"}}))}})
	if err := p.assistantWidgetError(); err != nil {
		t.Fatal(err)
	}
	p.Resources = []*Resource{{API: true, Slug: "widget", HeaderActions: []Action{{API: true, Name: "sales"}}}}
	if err := p.assistantWidgetError(); err == nil || !strings.Contains(err.Error(), "widget_sales") {
		t.Fatal(err)
	}
}

func TestWidgetReviewVisibility(t *testing.T) {
	for _, count := range []int{1, 2} {
		calls := 0
		widgets := make([]Widget, count)
		for i := range widgets {
			widgets[i] = StatsWidget("stats", "", nil).WithVisible(func(context.Context) bool { calls++; return true })
		}
		if got := resolveWidgets(context.Background(), widgets, nil); len(got) != count || calls != count {
			t.Fatal(got, calls)
		}
	}
	w := StatsWidget("panic", "", nil).WithVisible(func(context.Context) bool { panic("private") })
	if got := resolveWidgets(context.Background(), []Widget{w}, nil); len(got) != 0 {
		t.Fatal(got)
	}
	r := i18nRequest("en")
	m := &mcpRequest{p: New("Widgets", "/admin").WithAssistant(AssistantConfig{Model: internalAssistant{}, Widgets: []Widget{w}}), r: r}
	m.addAssistantWidgets()
	if len(m.tools) != 0 {
		t.Fatal(m.tools)
	}
	if got := resolveSingleWidget(r, w, nil); got.resolveError != errWidgetUnavailable {
		t.Fatal(got)
	}
}

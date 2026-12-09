package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"go.laravel.com/routing"
)

func TestChartTypesStartup(t *testing.T) {
	for _, kind := range []string{"", ChartLine, ChartBar, ChartArea, ChartPie, ChartDoughnut, ChartScatter, ChartBubble, ChartRadar, ChartPolarArea} {
		t.Run(kind, func(t *testing.T) {
			p := New("Charts", "/admin").WithoutAuth().RegisterWidgets(ChartWidget("test", "Chart", kind, nil))
			if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err != nil {
				t.Fatal(err)
			}
			p.Mount(routing.New())
		})
	}
}

func TestChartUnknownTypeStartup(t *testing.T) {
	for _, location := range []string{"panel", "header", "footer", "page"} {
		t.Run(location, func(t *testing.T) {
			p := New("Charts", "/admin").WithoutAuth()
			w := ChartWidget("broken-chart", "Chart", "unknown", nil)
			switch location {
			case "panel":
				p.Widgets = []Widget{w}
			case "header":
				p.Resources = []*Resource{{Slug: "docs", Table: "docs", HeaderWidgets: []Widget{w}}}
			case "footer":
				p.Resources = []*Resource{{Slug: "docs", Table: "docs", FooterWidgets: []Widget{w}}}
			case "page":
				p.Pages = []*Page{{Slug: "charts", Widgets: []Widget{w}}}
			}
			want := `asaka: chart widget "broken-chart" has unknown type "unknown" (want line, bar, area, pie, doughnut, scatter, bubble, radar or polarArea)`
			if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Package: %v", err)
			}
			defer func() {
				if got := recover(); fmt.Sprint(got) != want {
					t.Fatalf("Mount: %v", got)
				}
			}()
			p.Mount(nil)
		})
	}
}

func TestChartPayloadFiniteJSON(t *testing.T) {
	nonfinite := []float64{math.NaN(), math.Inf(1), math.Inf(-1)}
	data := append([]float64{-5}, nonfinite...)
	pts := []ChartPoint{{X: 1, Y: 2, R: 3, Label: "A"}, {X: 2, Y: 3, R: -1}}
	for _, v := range nonfinite {
		pts = append(pts, ChartPoint{X: v, Y: 1}, ChartPoint{X: 1, Y: v}, ChartPoint{X: 1, Y: 2, R: v})
	}
	chart := ChartData{Labels: []string{"A", "B", "C", "D"}, XLabel: "Time", YLabel: "Value", Datasets: []ChartDataset{{Label: "Series", Data: data, Points: pts}}}
	w := ChartWidget("chart", "Chart", ChartBubble, func(context.Context, map[string]string) (ChartData, error) { return chart, nil })
	stat := StatsWidget("stats", "Stats", func(context.Context, map[string]string) ([]WidgetStat, error) {
		return []WidgetStat{{Label: "Total", Value: "1", Sparkline: data}}, nil
	})
	b, err := json.Marshal(resolveWidgets(context.Background(), []Widget{w, stat}, nil))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	c := out[0]["chart"].(map[string]any)
	if c["x_label"] != "Time" || c["y_label"] != "Value" {
		t.Fatal(c)
	}
	ds := c["datasets"].([]any)[0].(map[string]any)
	if got := fmt.Sprint(ds["data"]); got != "[-5 <nil> <nil> <nil>]" {
		t.Fatal(got)
	}
	points := ds["points"].([]any)
	if len(points) != 5 || points[0].(map[string]any)["label"] != "A" || points[0].(map[string]any)["r"] != float64(3) {
		t.Fatal(points)
	}
	for _, point := range points[1:] {
		if r := point.(map[string]any)["r"]; r != nil && r != float64(0) {
			t.Fatal(point)
		}
	}
	stats := out[1]["stats"].([]any)[0].(map[string]any)
	if fmt.Sprint(stats["sparkline"]) != "[-5 <nil> <nil> <nil>]" {
		t.Fatal(stats)
	}
	if !math.IsNaN(data[1]) || pts[1].R != -1 {
		t.Fatal("resolver data mutated")
	}
}

func TestChartPayloadEmptyDatasetsMarshalAsArray(t *testing.T) {
	for _, tc := range []struct {
		name     string
		datasets []ChartDataset
		want     string
	}{
		{name: "empty", datasets: []ChartDataset{}, want: `"datasets":[]`},
		{name: "nil", datasets: nil, want: `"datasets":null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(WidgetPayload{Chart: &ChartData{Datasets: tc.datasets}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), tc.want) {
				t.Fatalf("JSON %s does not contain %s", data, tc.want)
			}
		})
	}
}

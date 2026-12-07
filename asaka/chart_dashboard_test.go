package asaka_test

import (
	"context"
	"math"
	"testing"

	"github.com/qalainau/asaka/asaka"
)

func TestChartDashboardNonFiniteValues(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.RegisterWidgets(
			asaka.ChartWidget("chart", "Chart", asaka.ChartScatter, func(context.Context, map[string]string) (asaka.ChartData, error) {
				return asaka.ChartData{XLabel: "Time", YLabel: "Value", Labels: []string{"A", "B", "C"}, Datasets: []asaka.ChartDataset{{Label: "Series", Data: []float64{math.NaN(), math.Inf(1), math.Inf(-1)}, Points: []asaka.ChartPoint{{X: 1, Y: 2, R: math.NaN(), Label: "valid-point"}, {X: math.NaN(), Y: 2, Label: "dropped-point"}}}}}, nil
			}),
			asaka.StatsWidget("stats", "Stats", func(context.Context, map[string]string) ([]asaka.WidgetStat, error) {
				return []asaka.WidgetStat{{Label: "Total", Value: "1", Sparkline: []float64{1, math.NaN(), math.Inf(1), math.Inf(-1)}}}, nil
			}),
		)
	})
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin").AssertOK().
		AssertSee(`"data":[null,null,null]`).AssertSee(`"sparkline":[1,null,null,null]`).AssertSee(`"x_label":"Time"`).AssertSee(`"y_label":"Value"`).AssertSee(`"points":[{"x":1,"y":2,"label":"valid-point"}]`)
}

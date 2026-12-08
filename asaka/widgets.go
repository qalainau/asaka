package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
)

// Supported chart types. An empty type defaults to ChartBar.
const (
	ChartLine      = "line"
	ChartBar       = "bar"
	ChartArea      = "area"
	ChartPie       = "pie"
	ChartDoughnut  = "doughnut"
	ChartScatter   = "scatter"
	ChartBubble    = "bubble"
	ChartRadar     = "radar"
	ChartPolarArea = "polarArea"
)

// IsChartType reports whether kind is a supported chart type (including the default).
func IsChartType(kind string) bool {
	switch kind {
	case "", ChartLine, ChartBar, ChartArea, ChartPie, ChartDoughnut, ChartScatter, ChartBubble, ChartRadar, ChartPolarArea:
		return true
	}
	return false
}

// ChartPoint represents a scatter or bubble point; R is the bubble size in data units.
type ChartPoint struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	R     float64 `json:"r,omitempty"`
	Label string  `json:"label,omitempty"`
}

// WidgetStat represents a single KPI card inside a StatsOverviewWidget.
type WidgetStat struct {
	Label       string    `json:"label"`
	Value       string    `json:"value"`
	Description string    `json:"description,omitempty"`
	Trend       string    `json:"trend,omitempty"` // e.g. "+12.4%", "-3.1%"
	TrendUp     *bool     `json:"trend_up,omitempty"`
	Tone        string    `json:"tone,omitempty"` // default, emerald, amber, sky, rose, violet
	Icon        string    `json:"icon,omitempty"`
	URL         string    `json:"url,omitempty"`
	Sparkline   []float64 `json:"sparkline,omitempty"`
}

// ChartDataset represents a single data series inside a ChartWidget.
type ChartDataset struct {
	Label  string       `json:"label"`
	Data   []float64    `json:"data"`
	Color  string       `json:"color,omitempty"`
	Points []ChartPoint `json:"points,omitempty"`
}

// ChartData is returned by ChartWidget.Resolve.
type ChartData struct {
	XLabel   string         `json:"x_label,omitempty"`
	YLabel   string         `json:"y_label,omitempty"`
	Labels   []string       `json:"labels"`
	Datasets []ChartDataset `json:"datasets"`
}

// WidgetPayload is the serialized JSON payload sent to the React WidgetRenderer.
type WidgetPayload struct {
	ID              string           `json:"id"`
	Type            string           `json:"type"` // stats, chart, table
	Heading         string           `json:"heading,omitempty"`
	Description     string           `json:"description,omitempty"`
	ColumnSpan      int              `json:"column_span,omitempty"` // 1 or 2 (full)
	Footer          bool             `json:"footer,omitempty"`      // dashboard: render below the built-in cards and charts
	PollIntervalSec int              `json:"poll_interval_sec,omitempty"`
	ChartType       string           `json:"chart_type,omitempty"` // one of the Chart* constants
	Stats           []WidgetStat     `json:"stats,omitempty"`
	Chart           *ChartData       `json:"chart,omitempty"`
	Columns         []Column         `json:"columns,omitempty"`
	Rows            []map[string]any `json:"rows,omitempty"`
	ActionURL       string           `json:"action_url,omitempty"`
	ActionLabel     string           `json:"action_label,omitempty"`
	Data            any              `json:"data,omitempty"`
	resolveError    error
}

// Widget defines a pluggable Dashboard or Resource Header/Footer widget.
type Widget struct {
	ID              string
	Type            string // stats, chart, table
	Heading         string
	Description     string
	ColumnSpan      int
	Sort            int
	Footer          bool
	PollIntervalSec int
	ChartType       string // one of the Chart* constants
	Columns         []Column
	ActionURL       string
	ActionLabel     string
	custom          bool
	Filters         []Filter
	Visible         func(context.Context) bool
	ResolveCustom   func(context.Context, map[string]string) (any, error)
	ResolveStats    func(ctx context.Context, filters map[string]string) ([]WidgetStat, error)
	ResolveChart    func(ctx context.Context, filters map[string]string) (ChartData, error)
	ResolveTable    func(ctx context.Context, filters map[string]string) ([]map[string]any, error)
}

func StatsWidget(id, heading string, resolve func(ctx context.Context, filters map[string]string) ([]WidgetStat, error)) Widget {
	return Widget{
		ID:           id,
		Type:         "stats",
		Heading:      heading,
		ColumnSpan:   2,
		ResolveStats: resolve,
	}
}

func ChartWidget(id, heading, chartType string, resolve func(ctx context.Context, filters map[string]string) (ChartData, error)) Widget {
	if chartType == "" {
		chartType = ChartBar
	}
	return Widget{
		ID:           id,
		Type:         "chart",
		Heading:      heading,
		ChartType:    chartType,
		ColumnSpan:   1,
		ResolveChart: resolve,
	}
}

func TableWidget(id, heading string, columns []Column, resolve func(ctx context.Context, filters map[string]string) ([]map[string]any, error)) Widget {
	return Widget{
		ID:           id,
		Type:         "table",
		Heading:      heading,
		Columns:      columns,
		ColumnSpan:   2,
		ResolveTable: resolve,
	}
}

// CustomWidget uses an application-registered React widget kind.
func CustomWidget(id, heading, kind string, resolve func(context.Context, map[string]string) (any, error)) Widget {
	return Widget{ID: id, Heading: heading, Type: kind, custom: true, ResolveCustom: resolve, ColumnSpan: 2}
}
func (w Widget) WithFilters(filters ...Filter) Widget                  { w.Filters = filters; return w }
func (w Widget) WithVisible(visible func(context.Context) bool) Widget { w.Visible = visible; return w }
func (w Widget) available(ctx context.Context) (visible bool) {
	defer func() {
		if recover() != nil {
			visible = false
		}
	}()
	return w.Visible == nil || w.Visible(ctx)
}

func (w Widget) WithDescription(d string) Widget { w.Description = d; return w }
func (w Widget) WithColumnSpan(span int) Widget  { w.ColumnSpan = span; return w }
func (w Widget) WithSort(s int) Widget           { w.Sort = s; return w }
func (w Widget) WithPolling(sec int) Widget      { w.PollIntervalSec = sec; return w }
func (w Widget) WithAction(label, u string) Widget {
	w.ActionLabel = label
	w.ActionURL = u
	return w
}

// AtBottom places a dashboard widget below the built-in KPI cards, charts and recent orders.
func (w Widget) AtBottom() Widget { w.Footer = true; return w }

// resolveWidgets executes all widget resolvers concurrently using goroutines
// while preserving the original widget order.
func resolveWidgets(ctx context.Context, widgets []Widget, filters map[string]string) []WidgetPayload {
	visible := make([]Widget, 0, len(widgets))
	for _, w := range widgets {
		if w.available(ctx) {
			visible = append(visible, w)
		}
	}
	widgets = visible
	if len(widgets) == 0 {
		return nil
	}
	out := make([]WidgetPayload, len(widgets))
	if len(widgets) == 1 {
		out[0] = resolveVisibleWidget(ctx, widgets[0], filters)
		return out
	}

	var wg sync.WaitGroup
	wg.Add(len(widgets))
	for i, w := range widgets {
		i, w := i, w
		go func() {
			defer wg.Done()
			defer func() {
				_ = recover()
			}()
			out[i] = resolveVisibleWidget(ctx, w, filters)
		}()
	}
	wg.Wait()
	return out
}

var errWidgetUnavailable = errors.New("not available")

func resolveSingleWidget(ctx context.Context, w Widget, filters map[string]string) WidgetPayload {
	if !w.available(ctx) {
		return WidgetPayload{resolveError: errWidgetUnavailable}
	}
	return resolveVisibleWidget(ctx, w, filters)
}

func resolveVisibleWidget(ctx context.Context, w Widget, filters map[string]string) WidgetPayload {
	wp := WidgetPayload{
		ID:              w.ID,
		Type:            w.Type,
		Heading:         w.Heading,
		Description:     w.Description,
		ColumnSpan:      w.ColumnSpan,
		Footer:          w.Footer,
		PollIntervalSec: w.PollIntervalSec,
		ChartType:       w.ChartType,
		Columns:         w.Columns,
		ActionURL:       w.ActionURL,
		ActionLabel:     w.ActionLabel,
	}
	var err error
	switch {
	case w.ResolveCustom != nil:
		wp.Data, err = w.ResolveCustom(ctx, filters)
	case w.Type == "stats" && w.ResolveStats != nil:
		wp.Stats, err = w.ResolveStats(ctx, filters)
	case w.Type == "chart" && w.ResolveChart != nil:
		var data ChartData
		data, err = w.ResolveChart(ctx, filters)
		if err == nil {
			wp.Chart = &data
		}
	case w.Type == "table" && w.ResolveTable != nil:
		wp.Rows, err = w.ResolveTable(ctx, filters)
	}
	if err == nil {
		if _, marshalErr := json.Marshal(wp.Data); marshalErr != nil {
			err = marshalErr
		}
		if _, marshalErr := json.Marshal(wp.Rows); marshalErr != nil {
			err = marshalErr
		}
	}
	wp.resolveError = err
	if err != nil {
		wp.Stats, wp.Chart, wp.Rows, wp.Data = nil, nil, nil, nil
	}
	return wp
}

// MarshalJSON keeps non-finite resolver values out of the page JSON without
// changing the public resolver API or mutating its backing slices.
func (wp WidgetPayload) MarshalJSON() ([]byte, error) {
	type payload WidgetPayload
	type statPayload struct {
		WidgetStat
		Sparkline []*float64 `json:"sparkline,omitempty"`
	}
	type datasetPayload struct {
		ChartDataset
		Data   []*float64   `json:"data"`
		Points []ChartPoint `json:"points,omitempty"`
	}
	type chartPayload struct {
		ChartData
		Datasets []datasetPayload `json:"datasets"`
	}
	var stats []statPayload
	for _, s := range wp.Stats {
		stats = append(stats, statPayload{WidgetStat: s, Sparkline: finiteValues(s.Sparkline)})
	}
	var chart *chartPayload
	if wp.Chart != nil {
		chart = &chartPayload{ChartData: *wp.Chart}
		if wp.Chart.Datasets != nil {
			chart.Datasets = make([]datasetPayload, 0, len(wp.Chart.Datasets))
		}
		for _, ds := range wp.Chart.Datasets {
			var points []ChartPoint
			for _, pt := range ds.Points {
				if !finite(pt.X) || !finite(pt.Y) {
					continue
				}
				if !finite(pt.R) || pt.R < 0 {
					pt.R = 0
				}
				points = append(points, pt)
			}
			chart.Datasets = append(chart.Datasets, datasetPayload{ChartDataset: ds, Data: finiteValues(ds.Data), Points: points})
		}
	}
	return json.Marshal(struct {
		payload
		Stats []statPayload `json:"stats,omitempty"`
		Chart *chartPayload `json:"chart,omitempty"`
	}{payload: payload(wp), Stats: stats, Chart: chart})
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func finiteValues(values []float64) []*float64 {
	if values == nil {
		return nil
	}
	out := make([]*float64, len(values))
	for i, v := range values {
		if finite(v) {
			out[i] = &v
		}
	}
	return out
}

func (p *Panel) chartWidgetError() error {
	check := func(widgets []Widget) error {
		for _, w := range widgets {
			if (w.custom || w.ResolveCustom != nil) && (w.Type == "stats" || w.Type == "chart" || w.Type == "table" || w.Type == "") {
				return fmt.Errorf("asaka: custom widget %q has reserved or empty kind %q", w.ID, w.Type)
			}
			for _, f := range w.Filters {
				if (f.Type != "select" && f.Type != "") || len(f.Options) == 0 {
					return fmt.Errorf("asaka: widget %q requires select filters with options", w.ID)
				}
			}
			if w.Type == "chart" && !IsChartType(w.ChartType) {
				return fmt.Errorf("asaka: chart widget %q has unknown type %q (want line, bar, area, pie, doughnut, scatter, bubble, radar or polarArea)", w.ID, w.ChartType)
			}
		}
		return nil
	}
	if p.assistant != nil {
		if err := check(p.assistant.Widgets); err != nil {
			return err
		}
		if err := p.assistantWidgetError(); err != nil {
			return err
		}
	}
	if err := check(p.Widgets); err != nil {
		return err
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		if err := check(res.HeaderWidgets); err != nil {
			return err
		}
		if err := check(res.FooterWidgets); err != nil {
			return err
		}
	}
	for _, page := range p.Pages {
		if page == nil {
			continue
		}
		if err := check(page.Widgets); err != nil {
			return err
		}
	}
	return nil
}

package asaka

import (
	"context"
	"sync"
)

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
	Label string    `json:"label"`
	Data  []float64 `json:"data"`
	Color string    `json:"color,omitempty"`
}

// ChartData is returned by ChartWidget.Resolve.
type ChartData struct {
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
	ChartType       string           `json:"chart_type,omitempty"` // line, bar, doughnut, pie, area
	Stats           []WidgetStat     `json:"stats,omitempty"`
	Chart           *ChartData       `json:"chart,omitempty"`
	Columns         []Column         `json:"columns,omitempty"`
	Rows            []map[string]any `json:"rows,omitempty"`
	ActionURL       string           `json:"action_url,omitempty"`
	ActionLabel     string           `json:"action_label,omitempty"`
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
	ChartType       string // line, bar, doughnut, pie, area
	Columns         []Column
	ActionURL       string
	ActionLabel     string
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
		chartType = "bar"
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
	if len(widgets) == 0 {
		return nil
	}
	out := make([]WidgetPayload, len(widgets))
	if len(widgets) == 1 {
		out[0] = resolveSingleWidget(ctx, widgets[0], filters)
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
			out[i] = resolveSingleWidget(ctx, w, filters)
		}()
	}
	wg.Wait()
	return out
}

func resolveSingleWidget(ctx context.Context, w Widget, filters map[string]string) WidgetPayload {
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
	switch w.Type {
	case "stats":
		if w.ResolveStats != nil {
			if stats, err := w.ResolveStats(ctx, filters); err == nil {
				wp.Stats = stats
			}
		}
	case "chart":
		if w.ResolveChart != nil {
			if data, err := w.ResolveChart(ctx, filters); err == nil {
				wp.Chart = &data
			}
		}
	case "table":
		if w.ResolveTable != nil {
			if rows, err := w.ResolveTable(ctx, filters); err == nil {
				wp.Rows = rows
			}
		}
	}
	return wp
}

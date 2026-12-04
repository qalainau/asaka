package asaka

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"time"

	"go.laravel.com/web"
)

// DBPoolStatsProvider returns live sql.DBStats for connection pool telemetry.
// Pass sqlDB.Stats directly (e.g. panel.WithDBStats(sqlDB.Stats)).
type DBPoolStatsProvider func() sql.DBStats

// WithDBStats registers a sql.DBStats provider for DBPoolWidget, /health, and /metrics.
func (p *Panel) WithDBStats(fn DBPoolStatsProvider) *Panel {
	p.dbStatsFn = fn
	return p
}

// WithServerTiming enables automatic HTTP Server-Timing headers and footer latency telemetry.
func (p *Panel) WithServerTiming(enabled bool) *Panel {
	p.ServerTiming = enabled
	return p
}

// DBPoolWidget returns a zero-SQL widget showing live Go database/sql connection pool stats.
func (p *Panel) DBPoolWidget() Widget {
	return StatsWidget("go-db-pool", "DB Connection Pool", func(_ context.Context, _ map[string]string) ([]WidgetStat, error) {
		var st sql.DBStats
		if p.dbStatsFn != nil {
			st = p.dbStatsFn()
		}
		tone := "emerald"
		if st.WaitCount > 0 {
			tone = "amber"
		}
		return []WidgetStat{
			{
				Label:       "Open / Max Conns",
				Value:       fmt.Sprintf("%d / %d", st.OpenConnections, st.MaxOpenConnections),
				Description: fmt.Sprintf("In-use: %d • Idle: %d", st.InUse, st.Idle),
				Tone:        "sky",
			},
			{
				Label:       "Pool Wait Count",
				Value:       fmt.Sprintf("%d", st.WaitCount),
				Description: fmt.Sprintf("Total wait: %s", st.WaitDuration.Round(time.Millisecond)),
				Tone:        tone,
			},
			{
				Label:       "Idle Closed",
				Value:       fmt.Sprintf("%d", st.MaxIdleClosed+st.MaxIdleTimeClosed),
				Description: fmt.Sprintf("Lifetime closed: %d", st.MaxLifetimeClosed),
				Tone:        "violet",
			},
		}, nil
	}).WithDescription("Live Go sql.DBStats read directly from connection pool (0ms SQL cost)")
}

func (p *Panel) handleHealth(r *web.Request) *web.Response {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	payload := map[string]any{
		"status":     "ok",
		"panel":      p.idKey(),
		"uptime_sec": int64(time.Since(processStartedAt).Seconds()),
		"heap_mb":    float64(int(float64(m.Alloc)/(1024*1024)*10)) / 10,
		"sys_mb":     float64(int(float64(m.Sys)/(1024*1024)*10)) / 10,
		"goroutines": runtime.NumGoroutine(),
		"gc_cycles":  m.NumGC,
		"go_version": runtime.Version(),
	}
	if p.dbStatsFn != nil {
		st := p.dbStatsFn()
		payload["db_pool"] = map[string]any{
			"open":       st.OpenConnections,
			"in_use":     st.InUse,
			"idle":       st.Idle,
			"max_open":   st.MaxOpenConnections,
			"wait_count": st.WaitCount,
			"wait_ms":    st.WaitDuration.Milliseconds(),
		}
	}
	if p.jobs != nil {
		running, completed, failed, cancelled := p.jobs.Stats()
		payload["jobs"] = map[string]int{
			"running":   running,
			"completed": completed,
			"failed":    failed,
			"cancelled": cancelled,
		}
	}
	return web.JSON(payload)
}

func (p *Panel) handleMetrics(r *web.Request) *web.Response {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	var b strings.Builder
	b.WriteString("# HELP asaka_heap_alloc_bytes Current heap bytes allocated.\n")
	b.WriteString("# TYPE asaka_heap_alloc_bytes gauge\n")
	fmt.Fprintf(&b, "asaka_heap_alloc_bytes %d\n", m.Alloc)

	b.WriteString("# HELP asaka_goroutines Number of active goroutines.\n")
	b.WriteString("# TYPE asaka_goroutines gauge\n")
	fmt.Fprintf(&b, "asaka_goroutines %d\n", runtime.NumGoroutine())

	b.WriteString("# HELP asaka_gc_cycles_total Total completed GC cycles.\n")
	b.WriteString("# TYPE asaka_gc_cycles_total counter\n")
	fmt.Fprintf(&b, "asaka_gc_cycles_total %d\n", m.NumGC)

	b.WriteString("# HELP asaka_uptime_seconds Process uptime in seconds.\n")
	b.WriteString("# TYPE asaka_uptime_seconds counter\n")
	fmt.Fprintf(&b, "asaka_uptime_seconds %.2f\n", time.Since(processStartedAt).Seconds())

	if p.dbStatsFn != nil {
		st := p.dbStatsFn()
		b.WriteString("# HELP asaka_db_open_connections Current open database connections.\n")
		b.WriteString("# TYPE asaka_db_open_connections gauge\n")
		fmt.Fprintf(&b, "asaka_db_open_connections %d\n", st.OpenConnections)
		fmt.Fprintf(&b, "asaka_db_in_use_connections %d\n", st.InUse)
		fmt.Fprintf(&b, "asaka_db_idle_connections %d\n", st.Idle)
		fmt.Fprintf(&b, "asaka_db_wait_count_total %d\n", st.WaitCount)
	}

	if p.jobs != nil {
		running, completed, failed, cancelled := p.jobs.Stats()
		fmt.Fprintf(&b, "asaka_jobs_running %d\n", running)
		fmt.Fprintf(&b, "asaka_jobs_completed_total %d\n", completed)
		fmt.Fprintf(&b, "asaka_jobs_failed_total %d\n", failed)
		fmt.Fprintf(&b, "asaka_jobs_cancelled_total %d\n", cancelled)
	}

	return web.Text(b.String()).
		WithStatus(http.StatusOK).
		WithHeader("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
}

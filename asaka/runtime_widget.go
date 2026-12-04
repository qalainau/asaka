package asaka

import (
	"context"
	"fmt"
	"runtime"
	"time"
)

var processStartedAt = time.Now()

// RuntimeWidget returns a zero-dependency Go runtime telemetry widget displaying
// live heap memory, active goroutines, last GC pause, and server uptime.
// Designed for single-binary Go deployments where runtime metrics are available
// in sub-millisecond time without external agents.
func RuntimeWidget() Widget {
	return StatsWidget("go-runtime-pulse", "Go Runtime Telemetry", func(_ context.Context, _ map[string]string) ([]WidgetStat, error) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)

		allocMB := float64(m.Alloc) / (1024 * 1024)
		sysMB := float64(m.Sys) / (1024 * 1024)
		lastPauseMs := 0.0
		if m.NumGC > 0 {
			lastPauseMs = float64(m.PauseNs[(m.NumGC+255)%256]) / 1e6
		}

		return []WidgetStat{
			{
				Label:       "Heap In-Use",
				Value:       fmt.Sprintf("%.1f MB", allocMB),
				Description: fmt.Sprintf("OS reserved: %.1f MB", sysMB),
				Tone:        "emerald",
			},
			{
				Label:       "Active Goroutines",
				Value:       fmt.Sprintf("%d", runtime.NumGoroutine()),
				Description: fmt.Sprintf("%s • %d CPUs", runtime.Version(), runtime.NumCPU()),
				Tone:        "sky",
			},
			{
				Label:       "Last GC Pause",
				Value:       fmt.Sprintf("%.2f ms", lastPauseMs),
				Description: fmt.Sprintf("%d GC cycles total", m.NumGC),
				Tone:        "violet",
			},
			{
				Label:       "Process Uptime",
				Value:       formatRuntimeUptime(time.Since(processStartedAt)),
				Description: "Single Go binary (zero PHP-FPM overhead)",
				Tone:        "amber",
			},
		}, nil
	}).WithDescription("Live Go runtime telemetry read directly from process memory (0ms SQL cost)")
}

func formatRuntimeUptime(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	hours := int(d.Hours())
	if hours < 24 {
		return fmt.Sprintf("%dh %dm", hours, int(d.Minutes())%60)
	}
	days := hours / 24
	return fmt.Sprintf("%dd %dh", days, hours%24)
}

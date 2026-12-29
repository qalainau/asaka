package asaka

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// ============================================================================
// 1. System Health Plugin (HealthPlugin)
// ============================================================================

// HealthCheck is a named check run by HealthPlugin.
type HealthCheck struct {
	Name  string
	Check func(ctx context.Context) (ok bool, detail string)
}

// HealthPluginConfig configures HealthPlugin.
type HealthPluginConfig struct {
	Group       string
	StoragePath string
	Authorize   func(*web.Request) bool
	Checks      []HealthCheck
}

type healthPlugin struct {
	cfg       HealthPluginConfig
	startedAt time.Time
}

// HealthPlugin adds a System Health page and JSON diagnostics endpoint that
// checks the database, storage writability, production env settings, Go runtime
// memory/goroutines, uptime, and build info.
func HealthPlugin(cfg ...HealthPluginConfig) RoutePlugin {
	var c HealthPluginConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.Group == "" {
		c.Group = "System"
	}
	if c.StoragePath == "" {
		c.StoragePath = "storage"
	}
	return &healthPlugin{cfg: c, startedAt: time.Now()}
}

func (h *healthPlugin) ID() string { return "asaka.health" }

func (h *healthPlugin) Register(p *Panel) error {
	p.RegisterPages(&Page{
		Slug:        "system-health",
		Title:       "System Health",
		Icon:        "activity",
		Group:       h.cfg.Group,
		Description: "Live database, storage, configuration, and Go runtime health checks.",
		CanAccess:   h.cfg.Authorize,
		Widgets: []Widget{
			RuntimeWidget(),
			StatsWidget("health_status", "Overall Status", func(ctx context.Context, _ map[string]string) ([]WidgetStat, error) {
				report := h.evaluate(ctx)
				if report["ok"].(bool) {
					return []WidgetStat{{Label: "Overall Status", Value: "Healthy", Tone: "emerald", Description: fmt.Sprintf("Uptime %s", report["uptime"])}}, nil
				}
				return []WidgetStat{{Label: "Overall Status", Value: "Degraded", Tone: "rose", Description: "One or more checks failed"}}, nil
			}),
			TableWidget("health_checks", "Checks", []Column{
				TextColumn("name", "Check"),
				BadgeColumn("status", "Status", []Option{
					{Value: "ok", Label: "OK", Color: "emerald"},
					{Value: "fail", Label: "Failed", Color: "rose"},
				}),
				TextColumn("detail", "Detail"),
			}, func(ctx context.Context, _ map[string]string) ([]map[string]any, error) {
				report := h.evaluate(ctx)
				return report["checks"].([]map[string]any), nil
			}),
		},
	})
	return nil
}

func (h *healthPlugin) MountRoutes(route *routing.Router, p *Panel) {
	route.Get(p.Prefix+"/_plugins/health", p.withGuard(func(r *web.Request) *web.Response {
		if h.cfg.Authorize != nil && !h.cfg.Authorize(r) {
			return web.Abort(http.StatusForbidden)
		}
		report := h.evaluate(r)
		status := http.StatusOK
		if ok, _ := report["ok"].(bool); !ok {
			status = http.StatusServiceUnavailable
		}
		return web.JSON(report).WithStatus(status)
	}))
}

func (h *healthPlugin) evaluate(ctx context.Context) map[string]any {
	var checks []map[string]any
	allOK := true
	add := func(name string, ok bool, detail string) {
		st := "ok"
		if !ok {
			st = "fail"
			allOK = false
		}
		checks = append(checks, map[string]any{"name": name, "status": st, "detail": detail})
	}

	// Database check
	if conn := db.From(ctx); conn != nil {
		start := time.Now()
		var one int
		if err := conn.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
			add("Database", false, err.Error())
		} else {
			add("Database", true, fmt.Sprintf("Connected (%s)", time.Since(start).Round(time.Microsecond)))
		}
	} else {
		add("Database", false, "No database connection in context")
	}

	// Storage writability check
	if err := os.MkdirAll(h.cfg.StoragePath, 0o750); err != nil {
		add("Storage Disk", false, err.Error())
	} else {
		probe := filepath.Join(h.cfg.StoragePath, ".asaka-health-probe")
		if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
			add("Storage Disk", false, err.Error())
		} else {
			_ = os.Remove(probe)
			add("Storage Disk", true, fmt.Sprintf("Writable (%s)", h.cfg.StoragePath))
		}
	}

	// Production config check
	env := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	debugMode := strings.EqualFold(strings.TrimSpace(os.Getenv("APP_DEBUG")), "true")
	if env == "production" && debugMode {
		add("Production Settings", false, "APP_DEBUG=true while APP_ENV=production")
	} else if env == "production" && strings.TrimSpace(os.Getenv("APP_KEY")) == "" {
		add("Production Settings", false, "APP_KEY is empty in production")
	} else {
		if env == "" {
			env = "local"
		}
		add("Production Settings", true, fmt.Sprintf("APP_ENV=%s, APP_DEBUG=%v", env, debugMode))
	}

	// Custom checks
	for _, c := range h.cfg.Checks {
		if c.Check == nil {
			continue
		}
		ok, detail := c.Check(ctx)
		add(c.Name, ok, detail)
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	buildVer := runtime.Version()
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		buildVer = bi.Main.Version + " (" + runtime.Version() + ")"
	}
	return map[string]any{
		"ok":         allOK,
		"uptime":     time.Since(h.startedAt).Round(time.Second).String(),
		"go_version": buildVer,
		"goroutines": runtime.NumGoroutine(),
		"heap_mb":    float64(mem.HeapAlloc) / (1024 * 1024),
		"checks":     checks,
	}
}

// ============================================================================
// 2. Log Viewer Plugin (LogViewerPlugin)
// ============================================================================

// LogEntry represents one log line returned by LogViewerPlugin.
type LogEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

// LogRing is a thread-safe in-memory log buffer that can be fed directly or
// attached alongside a log file in LogViewerPlugin.
type LogRing struct {
	mu      sync.RWMutex
	entries []LogEntry
	max     int
}

// NewLogRing creates a bounded ring buffer keeping at most maxEntries lines.
func NewLogRing(maxEntries int) *LogRing {
	if maxEntries <= 0 {
		maxEntries = 1000
	}
	return &LogRing{max: maxEntries}
}

// Add appends a log entry to the ring buffer.
func (lr *LogRing) Add(level, message string) {
	if lr == nil {
		return
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	lr.entries = append(lr.entries, LogEntry{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Level:     strings.ToUpper(strings.TrimSpace(level)),
		Message:   message,
	})
	if len(lr.entries) > lr.max {
		lr.entries = lr.entries[len(lr.entries)-lr.max:]
	}
}

func (lr *LogRing) snapshot() []LogEntry {
	if lr == nil {
		return nil
	}
	lr.mu.RLock()
	defer lr.mu.RUnlock()
	out := make([]LogEntry, len(lr.entries))
	copy(out, lr.entries)
	return out
}

// LogViewerConfig configures LogViewerPlugin.
type LogViewerConfig struct {
	Group         string
	Path          string   // log file path (default: storage/logs/laravel.log)
	Ring          *LogRing // optional in-memory log buffer
	MaxLines      int      // default: 500
	RetentionDays int      // default: 14
	Authorize     func(*web.Request) bool
}

type logViewerPlugin struct {
	cfg LogViewerConfig
}

// LogViewerPlugin adds a searchable warnings & errors Log Viewer page and JSON
// endpoint to the panel.
func LogViewerPlugin(cfg ...LogViewerConfig) RoutePlugin {
	var c LogViewerConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.Group == "" {
		c.Group = "System"
	}
	if c.Path == "" {
		c.Path = filepath.Join("storage", "logs", "laravel.log")
	}
	if c.MaxLines <= 0 {
		c.MaxLines = 500
	}
	if c.RetentionDays <= 0 {
		c.RetentionDays = 14
	}
	return &logViewerPlugin{cfg: c}
}

func (l *logViewerPlugin) ID() string { return "asaka.logs" }

func (l *logViewerPlugin) Register(p *Panel) error {
	p.RegisterPages(&Page{
		Slug:        "log-viewer",
		Title:       "Log Viewer",
		Icon:        "file-text",
		Group:       l.cfg.Group,
		Description: fmt.Sprintf("Recent application warnings and errors (up to %d days).", l.cfg.RetentionDays),
		CanAccess:   l.cfg.Authorize,
		Widgets: []Widget{
			TableWidget("recent_logs", "Recent Log Entries", []Column{
				TextColumn("timestamp", "Time"),
				BadgeColumn("level", "Level", []Option{
					{Value: "ERROR", Label: "ERROR", Color: "rose"},
					{Value: "WARN", Label: "WARN", Color: "amber"},
					{Value: "INFO", Label: "INFO", Color: "sky"},
				}),
				TextColumn("message", "Message"),
			}, func(_ context.Context, _ map[string]string) ([]map[string]any, error) {
				entries := l.readEntries("", "", 100)
				rows := make([]map[string]any, len(entries))
				for i, e := range entries {
					rows[i] = map[string]any{"timestamp": e.Timestamp, "level": e.Level, "message": e.Message}
				}
				return rows, nil
			}),
		},
	})
	return nil
}

func (l *logViewerPlugin) MountRoutes(route *routing.Router, p *Panel) {
	route.Get(p.Prefix+"/_plugins/logs", p.withGuard(func(r *web.Request) *web.Response {
		if l.cfg.Authorize != nil && !l.cfg.Authorize(r) {
			return web.Abort(http.StatusForbidden)
		}
		level := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
		search := strings.TrimSpace(r.URL.Query().Get("q"))
		entries := l.readEntries(level, search, l.cfg.MaxLines)
		return web.JSON(map[string]any{
			"entries":        entries,
			"count":          len(entries),
			"retention_days": l.cfg.RetentionDays,
		})
	}))
}

func parseLogLine(line string) LogEntry {
	trimmed := strings.TrimSpace(line)
	level := "INFO"
	upper := strings.ToUpper(trimmed)
	switch {
	case strings.Contains(upper, "ERROR") || strings.Contains(upper, "FATAL") || strings.Contains(upper, "PANIC"):
		level = "ERROR"
	case strings.Contains(upper, "WARN"):
		level = "WARN"
	}
	ts := ""
	msg := trimmed
	if len(trimmed) >= 19 && (trimmed[4] == '-' && trimmed[7] == '-') {
		ts = trimmed[:19]
		if len(trimmed) > 20 {
			msg = strings.TrimSpace(trimmed[20:])
		}
	}
	return LogEntry{Timestamp: ts, Level: level, Message: msg}
}

func (l *logViewerPlugin) readEntries(level, search string, limit int) []LogEntry {
	var all []LogEntry
	if l.cfg.Ring != nil {
		all = append(all, l.cfg.Ring.snapshot()...)
	}
	if f, err := os.Open(l.cfg.Path); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			all = append(all, parseLogLine(line))
		}
	}

	searchLower := strings.ToLower(search)
	var filtered []LogEntry
	// Iterate newest first.
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		if level != "" && e.Level != level {
			continue
		}
		if searchLower != "" && !strings.Contains(strings.ToLower(e.Message), searchLower) {
			continue
		}
		filtered = append(filtered, e)
		if len(filtered) >= limit {
			break
		}
	}
	return filtered
}

// ============================================================================
// 3. Calendar Plugin (CalendarPlugin)
// ============================================================================

// CalendarSource binds a resource's date column to CalendarPlugin.
type CalendarSource struct {
	Resource    string // registered resource slug
	DateColumn  string // date/timestamp column name
	TitleColumn string // display title column name
	Color       string // optional badge color (cyan, indigo, emerald, amber, rose)
}

// CalendarConfig configures CalendarPlugin.
type CalendarConfig struct {
	Title   string
	Group   string
	Sources []CalendarSource
}

type calendarPlugin struct {
	cfg CalendarConfig
}

// CalendarPlugin adds a Calendar page and permission-scoped JSON feed showing
// records from configured resources by date range (month, week, or list).
func CalendarPlugin(cfg CalendarConfig) RoutePlugin {
	if cfg.Title == "" {
		cfg.Title = "Calendar"
	}
	return &calendarPlugin{cfg: cfg}
}

func (c *calendarPlugin) ID() string { return "asaka.calendar" }

func (c *calendarPlugin) Register(p *Panel) error {
	p.RegisterPages(&Page{
		Slug:        "calendar",
		Title:       c.cfg.Title,
		Icon:        "calendar",
		Group:       c.cfg.Group,
		Description: "Records across resources organized by date, scoped to your permissions.",
	})
	return nil
}

func (c *calendarPlugin) MountRoutes(route *routing.Router, p *Panel) {
	route.Get(p.Prefix+"/_plugins/calendar", p.withGuard(func(r *web.Request) *web.Response {
		fromStr := strings.TrimSpace(r.URL.Query().Get("from"))
		toStr := strings.TrimSpace(r.URL.Query().Get("to"))
		now := time.Now()
		if fromStr == "" {
			fromStr = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		}
		if toStr == "" {
			toStr = time.Date(now.Year(), now.Month()+1, 0, 23, 59, 59, 0, time.UTC).Format("2006-01-02")
		}

		conn := db.From(r)
		if conn == nil {
			return web.JSON(map[string]any{"events": []any{}, "from": fromStr, "to": toStr})
		}

		var events []map[string]any
		for _, src := range c.cfg.Sources {
			base := p.findResource(src.Resource)
			if base == nil {
				continue
			}
			// Apply caller's VisibleFor and resource policy strictly.
			res := p.requestResource(r, base)
			if !res.Policy.AllowsView(r) {
				continue
			}
			hasDate, hasTitle := false, false
			for _, col := range res.Columns {
				if col.Name == src.DateColumn {
					hasDate = true
				}
				if col.Name == src.TitleColumn {
					hasTitle = true
				}
			}
			if !hasDate || !hasTitle {
				continue
			}

			whereParts := []string{
				fmt.Sprintf(`base.%s IS NOT NULL`, quoteIdent(src.DateColumn)),
				fmt.Sprintf(`base.%s >= $1`, quoteIdent(src.DateColumn)),
				fmt.Sprintf(`base.%s <= $2`, quoteIdent(src.DateColumn)),
			}
			args := []any{fromStr, toStr + " 23:59:59"}
			argIdx := 3
			if res.SoftDeletes {
				whereParts = append(whereParts, `base."deleted_at" IS NULL`)
			}
			whereParts, args, _ = p.appendReadWhere(r, res, "base", whereParts, args, argIdx)

			q, rargs := p.Dialect.RewriteSQLWithArgs(
				fmt.Sprintf(`SELECT base."id", base.%s, base.%s FROM %s AS base WHERE %s ORDER BY base.%s ASC LIMIT 500`,
					quoteIdent(src.TitleColumn), quoteIdent(src.DateColumn), quoteIdent(res.Table), strings.Join(whereParts, " AND "), quoteIdent(src.DateColumn)),
				args...,
			)
			rows, err := conn.QueryContext(r, q, rargs...)
			if err != nil {
				continue
			}
			for rows.Next() {
				var id, title, dateVal any
				if err := rows.Scan(&id, &title, &dateVal); err != nil {
					continue
				}
				recMap := map[string]any{"id": id, src.TitleColumn: title, src.DateColumn: dateVal}
				if !res.Policy.AllowsViewRecord(r, recMap) {
					continue
				}
				color := src.Color
				if color == "" {
					color = "cyan"
				}
				idStr := fmt.Sprint(id)
				events = append(events, map[string]any{
					"id":       idStr,
					"resource": res.Slug,
					"label":    p.tr(r).L(res.Label),
					"title":    stringifyValue(title),
					"date":     stringifyValue(dateVal),
					"color":    color,
					"url":      fmt.Sprintf("%s/%s/%s", strings.TrimRight(p.Prefix, "/"), res.Slug, idStr),
				})
			}
			rows.Close()
		}
		if events == nil {
			events = []map[string]any{}
		}
		return web.JSON(map[string]any{
			"from":   fromStr,
			"to":     toStr,
			"events": events,
		})
	}))
}

func stringifyValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case time.Time:
		return x.Format("2006-01-02")
	default:
		return fmt.Sprint(x)
	}
}

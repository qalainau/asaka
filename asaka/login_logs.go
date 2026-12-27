package asaka

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/rate"
	"go.laravel.com/web"
)

// Login log event names stored in asaka_login_logs.event.
const (
	LoginEventSucceeded     = "login_succeeded"
	LoginEventFailed        = "login_failed"
	LoginEventRateLimited   = "login_rate_limited"
	LoginEventLogout        = "logout"
	LoginEventPasswordReset = "password_reset"
)

// LoginLogConfig enables automatic authentication audit logging into asaka_login_logs.
type LoginLogConfig struct {
	Enabled          bool
	RegisterResource bool                                           // true registers Access Control › Login Logs read-only resource
	SkipRateLimited  bool                                           // true skips recording rate-limited login attempts
	CanView          func(r *web.Request) bool                      // optional view policy override for the built-in resource
	OnEvent          func(ctx context.Context, entry LoginLogEntry) // optional hook for external alerting/SIEM
}

// LoginLogEntry represents one authentication event recorded in asaka_login_logs.
type LoginLogEntry struct {
	ID        int64     `json:"id"`
	Panel     string    `json:"panel"`
	Event     string    `json:"event"`
	UserID    string    `json:"user_id,omitempty"`
	Email     string    `json:"email,omitempty"`
	IPAddress string    `json:"ip_address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	RequestID string    `json:"request_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func loginLogsDDL(d Dialect) []string {
	switch d {
	case DialectMySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS ` + "`asaka_login_logs`" + ` (
				` + "`id`" + ` BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
				` + "`panel`" + ` VARCHAR(120) NOT NULL DEFAULT '',
				` + "`event`" + ` VARCHAR(64) NOT NULL,
				` + "`user_id`" + ` VARCHAR(120) NOT NULL DEFAULT '',
				` + "`email`" + ` VARCHAR(255) NOT NULL DEFAULT '',
				` + "`ip_address`" + ` VARCHAR(64) NOT NULL DEFAULT '',
				` + "`user_agent`" + ` VARCHAR(512) NOT NULL DEFAULT '',
				` + "`reason`" + ` VARCHAR(120) NOT NULL DEFAULT '',
				` + "`request_id`" + ` VARCHAR(120) NOT NULL DEFAULT '',
				` + "`created_at`" + ` DATETIME(6) NOT NULL,
				INDEX ` + "`asaka_login_logs_panel_created_idx`" + ` (` + "`panel`" + `, ` + "`created_at`" + `),
				INDEX ` + "`asaka_login_logs_email_idx`" + ` (` + "`email`" + `),
				INDEX ` + "`asaka_login_logs_ip_idx`" + ` (` + "`ip_address`" + `),
				INDEX ` + "`asaka_login_logs_event_idx`" + ` (` + "`event`" + `)
			)`,
		}
	case DialectSQLite:
		return []string{
			`CREATE TABLE IF NOT EXISTS "asaka_login_logs" (
				"id" INTEGER PRIMARY KEY AUTOINCREMENT,
				"panel" TEXT NOT NULL DEFAULT '',
				"event" TEXT NOT NULL,
				"user_id" TEXT NOT NULL DEFAULT '',
				"email" TEXT NOT NULL DEFAULT '',
				"ip_address" TEXT NOT NULL DEFAULT '',
				"user_agent" TEXT NOT NULL DEFAULT '',
				"reason" TEXT NOT NULL DEFAULT '',
				"request_id" TEXT NOT NULL DEFAULT '',
				"created_at" DATETIME NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_panel_created_idx" ON "asaka_login_logs" ("panel", "created_at")`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_email_idx" ON "asaka_login_logs" ("email")`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_ip_idx" ON "asaka_login_logs" ("ip_address")`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_event_idx" ON "asaka_login_logs" ("event")`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS "asaka_login_logs" (
				"id" BIGSERIAL PRIMARY KEY,
				"panel" VARCHAR(120) NOT NULL DEFAULT '',
				"event" VARCHAR(64) NOT NULL,
				"user_id" VARCHAR(120) NOT NULL DEFAULT '',
				"email" VARCHAR(255) NOT NULL DEFAULT '',
				"ip_address" VARCHAR(64) NOT NULL DEFAULT '',
				"user_agent" VARCHAR(512) NOT NULL DEFAULT '',
				"reason" VARCHAR(120) NOT NULL DEFAULT '',
				"request_id" VARCHAR(120) NOT NULL DEFAULT '',
				"created_at" TIMESTAMPTZ NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_panel_created_idx" ON "asaka_login_logs" ("panel", "created_at")`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_email_idx" ON "asaka_login_logs" ("email")`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_ip_idx" ON "asaka_login_logs" ("ip_address")`,
			`CREATE INDEX IF NOT EXISTS "asaka_login_logs_event_idx" ON "asaka_login_logs" ("event")`,
		}
	}
}

func (p *Panel) loginLogsTableExists(ctx context.Context, conn *db.DB, d Dialect) bool {
	if d == DialectPostgres {
		var name sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_login_logs')`).Scan(&name)
		return err == nil && name.Valid
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM `+d.QuoteIdent("asaka_login_logs")+` WHERE 1=0`)
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

func (p *Panel) ensureLoginLogsTable(ctx context.Context) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	d := dialectOf(conn)
	if p.loginLogsTableExists(ctx, conn, d) {
		return nil
	}
	for _, stmt := range loginLogsDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

// RecordLoginLog persists one authentication event to asaka_login_logs.
// It automatically fills Panel, IPAddress, UserAgent, RequestID, and CreatedAt from r when omitted.
func (p *Panel) RecordLoginLog(r *web.Request, entry LoginLogEntry) error {
	ctx := context.Background()
	if r != nil {
		ctx = r
		if entry.IPAddress == "" {
			entry.IPAddress = r.IP()
		}
		if entry.UserAgent == "" {
			entry.UserAgent = r.Header.Get("User-Agent")
		}
		if entry.RequestID == "" {
			entry.RequestID = strings.TrimSpace(r.Header.Get("X-Request-ID"))
		}
	}
	if entry.Panel == "" {
		entry.Panel = p.idKey()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	entry.Panel = truncateRunes(entry.Panel, 120)
	entry.Event = truncateRunes(entry.Event, 64)
	entry.UserID = truncateRunes(entry.UserID, 120)
	entry.Email = truncateRunes(strings.ToLower(entry.Email), 255)
	entry.IPAddress = truncateRunes(entry.IPAddress, 64)
	entry.UserAgent = truncateRunes(entry.UserAgent, 512)
	entry.Reason = truncateRunes(entry.Reason, 120)
	entry.RequestID = truncateRunes(entry.RequestID, 120)

	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	if err := p.ensureLoginLogsTable(ctx); err != nil {
		return err
	}
	d := dialectOf(conn)
	q := `INSERT INTO "asaka_login_logs" ("panel", "event", "user_id", "email", "ip_address", "user_agent", "reason", "request_id", "created_at") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	id, err := insertReturningID(ctx, conn, d, q,
		entry.Panel, entry.Event, entry.UserID, entry.Email, entry.IPAddress, entry.UserAgent, entry.Reason, entry.RequestID, entry.CreatedAt,
	)
	if err != nil {
		return err
	}
	entry.ID = id
	if p.LoginLogs != nil && p.LoginLogs.OnEvent != nil {
		p.LoginLogs.OnEvent(ctx, entry)
	}
	return nil
}

func (p *Panel) logAuthEvent(r *web.Request, event, userID, email, reason string) {
	if p != nil && r != nil && (event == LoginEventFailed || event == LoginEventRateLimited) {
		p.recordLoginAttack(r, email)
	}
	if p == nil || p.LoginLogs == nil || !p.LoginLogs.Enabled {
		return
	}
	if event == LoginEventRateLimited {
		if p.LoginLogs.SkipRateLimited {
			return
		}
		// Cap rate-limit log writes per IP so brute-force floods cannot bloat the database.
		if r != nil {
			key := "asaka:" + p.Prefix + ":login-log-rl|" + r.IPNetwork()
			if _, err := rate.Attempt(r, key, rate.PerMinute(10)); err != nil {
				return
			}
		}
	}
	if err := p.RecordLoginLog(r, LoginLogEntry{
		Event:  event,
		UserID: userID,
		Email:  email,
		Reason: reason,
	}); err != nil && r != nil {
		r.Report(err)
	}
}

// PruneLoginLogs deletes login log rows for this panel older than olderThan.
func (p *Panel) PruneLoginLogs(ctx context.Context, olderThan time.Duration) (int64, error) {
	if olderThan <= 0 {
		return 0, nil
	}
	conn := db.From(ctx)
	if conn == nil {
		return 0, nil
	}
	d := dialectOf(conn)
	if !p.loginLogsTableExists(ctx, conn, d) {
		return 0, nil
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	q, args := d.RewriteSQLWithArgs(
		`DELETE FROM "asaka_login_logs" WHERE "panel" = $1 AND "created_at" < $2`,
		p.idKey(), cutoff,
	)
	res, err := conn.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// BuildLoginLogsResource returns a read-only Resource for browsing asaka_login_logs
// in the admin panel. Create, update, and delete are disabled to preserve audit integrity.
func BuildLoginLogsResource() *Resource {
	eventOptions := []Option{
		{Value: LoginEventSucceeded, Label: "Succeeded", Color: "emerald"},
		{Value: LoginEventFailed, Label: "Failed", Color: "rose"},
		{Value: LoginEventRateLimited, Label: "Rate Limited", Color: "amber"},
		{Value: LoginEventLogout, Label: "Logout", Color: "slate"},
		{Value: LoginEventPasswordReset, Label: "Password Reset", Color: "sky"},
	}
	return &Resource{
		Slug:          "login-logs",
		Table:         "asaka_login_logs",
		Label:         "Login Logs",
		SingularLabel: "Login Log",
		Group:         "Access Control",
		Icon:          "shield",
		SkipTenant:    true,
		HasViewPage:   true,
		DefaultSort:   "id",
		DefaultDir:    "desc",
		PerPage:       25,
		Policy: Policy{
			CanCreate: func(*web.Request) bool { return false },
			CanUpdate: func(*web.Request) bool { return false },
			CanDelete: func(*web.Request) bool { return false },
		},
		Columns: []Column{
			DateColumn("created_at", "Time").MakeSortable(),
			BadgeColumn("event", "Event", eventOptions).MakeSortable(),
			TextColumn("email", "Email").MakeSortable().MakeSearchable().MakeCopyable(),
			TextColumn("ip_address", "IP Address").MakeSortable().MakeSearchable().MakeCopyable(),
			TextColumn("user_id", "User ID").MakeSortable().MakeSearchable().MakeToggleable(),
			TextColumn("reason", "Reason").MakeSearchable().MakeToggleable(),
			TextColumn("user_agent", "User Agent").WithLimit(60).MakeSearchable().MakeToggleable(),
			TextColumn("request_id", "Request ID").MakeCopyable().MakeToggleable(true),
			TextColumn("panel", "Panel").MakeToggleable(true),
		},
		Filters: []Filter{
			SelectFilter("event", "Event", eventOptions),
			DateRangeFilter("created_at", "Time"),
		},
		Tabs: []TableTab{
			{Key: "all", Label: "All"},
			{Key: "succeeded", Label: "Succeeded", BadgeColor: "emerald", WhereSQL: `"event" = $1`, WhereArgs: []any{LoginEventSucceeded}},
			{Key: "failed", Label: "Failed", BadgeColor: "rose", WhereSQL: `"event" = $1`, WhereArgs: []any{LoginEventFailed}},
			{Key: "rate_limited", Label: "Rate Limited", BadgeColor: "amber", WhereSQL: `"event" = $1`, WhereArgs: []any{LoginEventRateLimited}},
			{Key: "logout", Label: "Logout", BadgeColor: "slate", WhereSQL: `"event" = $1`, WhereArgs: []any{LoginEventLogout}},
		},
		InfolistSchema: Infolist(
			InfoSection("Authentication Event",
				BadgeEntry("event", "Event", eventOptions).Node(),
				DateEntry("created_at", "Time").Node(),
				TextEntry("email", "Email").MakeCopyable().Node(),
				TextEntry("user_id", "User ID").MakeCopyable().Node(),
				TextEntry("reason", "Reason").Node(),
				TextEntry("panel", "Panel").Node(),
			).WithColumns(2),
			InfoSection("Client Metadata",
				TextEntry("ip_address", "IP Address").MakeCopyable().Node(),
				TextEntry("request_id", "Request ID").MakeCopyable().Node(),
				TextEntry("user_agent", "User Agent").MakeSpanFull().Node(),
			).WithColumns(2),
		),
	}
}

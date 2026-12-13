package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

// NotificationAction represents a clickable button inside a toast or database notification.
type NotificationAction struct {
	Label        string `json:"label"`
	URL          string `json:"url"`
	Tone         string `json:"tone,omitempty"`
	OpenInNewTab bool   `json:"open_in_new_tab,omitempty"`
}

// Notification represents a Filament-style toast or persistent database notification.
type Notification struct {
	ID         int64                `json:"id,omitempty"`
	Title      string               `json:"title"`
	Body       string               `json:"body,omitempty"`
	Tone       string               `json:"tone"` // success, warning, danger, info
	Icon       string               `json:"icon,omitempty"`
	DurationMs int                  `json:"duration_ms,omitempty"`
	Actions    []NotificationAction `json:"actions,omitempty"`
	ReadAt     *string              `json:"read_at,omitempty"`
	CreatedAt  string               `json:"created_at,omitempty"`
}

// Notify creates a new fluent Notification builder.
func Notify(title string) *Notification {
	return &Notification{
		Title:      title,
		Tone:       "info",
		DurationMs: 4500,
	}
}

func (n *Notification) Success() *Notification {
	n.Tone = "success"
	return n
}

func (n *Notification) Warning() *Notification {
	n.Tone = "warning"
	return n
}

func (n *Notification) Danger() *Notification {
	n.Tone = "danger"
	return n
}

func (n *Notification) Info() *Notification {
	n.Tone = "info"
	return n
}

func (n *Notification) WithBody(body string) *Notification {
	n.Body = body
	return n
}

func (n *Notification) WithIcon(icon string) *Notification {
	n.Icon = icon
	return n
}

func (n *Notification) WithDuration(ms int) *Notification {
	n.DurationMs = ms
	return n
}

func (n *Notification) Persistent() *Notification {
	n.DurationMs = 0
	return n
}

func (n *Notification) WithAction(label, url string, openInNewTab ...bool) *Notification {
	trimmed := strings.TrimSpace(url)
	if trimmed == "" || !bellURLAllowed(trimmed) {
		return n
	}
	newTab := len(openInNewTab) > 0 && openInNewTab[0]
	n.Actions = append(n.Actions, NotificationAction{
		Label:        label,
		URL:          trimmed,
		OpenInNewTab: newTab,
	})
	return n
}

const sessionNotificationsKey = "asaka_notifications"

// Send flashes this notification to the current request session so the frontend
// renders it as a rich toast immediately on the next Inertia response.
func (n *Notification) Send(r *web.Request) {
	if r == nil || r.Session() == nil {
		return
	}
	var list []Notification
	if raw := r.Session().Get(sessionNotificationsKey); raw != nil {
		if s, ok := raw.(string); ok && s != "" {
			_ = json.Unmarshal([]byte(s), &list)
		}
	}
	list = append(list, *n)
	if encoded, err := json.Marshal(list); err == nil {
		r.Session().Flash(sessionNotificationsKey, string(encoded))
	}
}

var notificationsTableMu sync.Mutex

// notificationsTableExists keeps ensureNotificationsTable from running DDL when
// the table is there: on MySQL, DDL commits the caller's transaction.
func notificationsTableExists(ctx context.Context, conn *db.DB, d Dialect) bool {
	if d == DialectPostgres {
		var reg *string
		return conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_notifications')`).Scan(&reg) == nil && reg != nil && *reg != ""
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM `+d.QuoteIdent("asaka_notifications")+` WHERE 1=0`)
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

func notificationsHasPanelColumn(ctx context.Context, conn *db.DB, d Dialect) bool {
	if conn == nil {
		return false
	}
	var q string
	switch d {
	case DialectSQLite:
		q = `SELECT 1 FROM pragma_table_info('asaka_notifications') WHERE name = 'panel' LIMIT 1`
	case DialectMySQL:
		q = `SELECT 1 FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asaka_notifications' AND column_name = 'panel' LIMIT 1`
	default:
		q = `SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'asaka_notifications' AND column_name = 'panel' LIMIT 1`
	}
	var one int
	return conn.QueryRowContext(ctx, q).Scan(&one) == nil
}

func migrateNotificationsPanelColumn(ctx context.Context, conn *db.DB) error {
	d := dialectOf(conn)
	if notificationsHasPanelColumn(ctx, conn, d) {
		return nil
	}
	var stmt string
	switch d {
	case DialectMySQL:
		stmt = "ALTER TABLE `asaka_notifications` ADD COLUMN `panel` VARCHAR(191) NOT NULL DEFAULT ''"
	case DialectSQLite:
		stmt = `ALTER TABLE "asaka_notifications" ADD COLUMN "panel" TEXT NOT NULL DEFAULT ''`
	default:
		stmt = `ALTER TABLE "asaka_notifications" ADD COLUMN IF NOT EXISTS "panel" TEXT NOT NULL DEFAULT ''`
	}
	_, err := conn.ExecContext(ctx, stmt)
	if err != nil && !notificationsHasPanelColumn(ctx, conn, d) {
		return err
	}
	return nil
}

func ensureNotificationsPanelColumn(ctx context.Context, conn *db.DB) error {
	d := dialectOf(conn)
	if notificationsHasPanelColumn(ctx, conn, d) || (d == DialectMySQL && db.InTransaction(ctx)) {
		return nil
	}
	return migrateNotificationsPanelColumn(ctx, conn)
}

func ensureNotificationsTable(ctx context.Context, conn *db.DB) error {
	d := dialectOf(conn)
	if notificationsTableExists(ctx, conn, d) {
		return ensureNotificationsPanelColumn(ctx, conn)
	}

	notificationsTableMu.Lock()
	defer notificationsTableMu.Unlock()
	if notificationsTableExists(ctx, conn, d) {
		return ensureNotificationsPanelColumn(ctx, conn)
	}
	for _, stmt := range notificationsDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// notificationsDDL is the DDL of asaka_notifications for d, one statement per
// element. The runtime (ensureNotificationsTable) and the package's migration
// run the same statements.
func notificationsDDL(d Dialect) []string {
	if d == DialectMySQL {
		// MySQL cannot default TEXT/JSON columns to a literal and has no
		// CREATE INDEX IF NOT EXISTS, so it gets its own DDL.
		return []string{`
			CREATE TABLE IF NOT EXISTS ` + "`asaka_notifications`" + ` (
				` + "`id`" + ` BIGINT AUTO_INCREMENT PRIMARY KEY,
				` + "`panel`" + ` VARCHAR(191) NOT NULL DEFAULT '',
				` + "`recipient_id`" + ` VARCHAR(191) NOT NULL DEFAULT '',
				` + "`title`" + ` VARCHAR(255) NOT NULL,
				` + "`body`" + ` TEXT NOT NULL,
				` + "`tone`" + ` VARCHAR(32) NOT NULL DEFAULT 'info',
				` + "`icon`" + ` VARCHAR(64) NOT NULL DEFAULT '',
				` + "`actions_json`" + ` JSON NOT NULL,
				` + "`read_at`" + ` DATETIME(6) NULL,
				` + "`created_at`" + ` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				INDEX ` + "`idx_asaka_notifications_recipient_read`" + ` (` + "`recipient_id`, `read_at`, `id`" + `)
			)
		`}
	}
	return []string{d.RewriteSQL(`
		CREATE TABLE IF NOT EXISTS "asaka_notifications" (
			"id" BIGSERIAL PRIMARY KEY,
			"panel" TEXT NOT NULL DEFAULT '',
			"recipient_id" TEXT NOT NULL DEFAULT '',
			"title" TEXT NOT NULL,
			"body" TEXT NOT NULL DEFAULT '',
			"tone" TEXT NOT NULL DEFAULT 'info',
			"icon" TEXT NOT NULL DEFAULT '',
			"actions_json" JSONB NOT NULL DEFAULT '[]'::jsonb,
			"read_at" TIMESTAMPTZ NULL,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`), `
		CREATE INDEX IF NOT EXISTS "idx_asaka_notifications_recipient_read"
		ON "asaka_notifications" ("recipient_id", "read_at", "id" DESC)
	`}
}

// SendToDatabase persists this notification to the asaka_notifications table.
// recipientID may be "" for panel-wide notifications or a user ID string.
func (n *Notification) SendToDatabase(ctx context.Context, recipientID string) error {
	return n.SendToPanelDatabase(ctx, "", recipientID)
}

// SendToPanelDatabase persists this notification scoped to a specific panel ID
// (or "" for all panels) in the asaka_notifications table and publishes it to SSE.
func (n *Notification) SendToPanelDatabase(ctx context.Context, panelID, recipientID string) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	// MySQL commits the open transaction when it runs DDL, so inside one the
	// table is never made here: it comes from the package migration.
	if db.InTransaction(ctx) && !notificationsTableExists(ctx, conn, dialectOf(conn)) {
		return errors.New("asaka: asaka_notifications does not exist and cannot be created inside a transaction; run `laravel migrate` (asaka.Package adds its migration)")
	}
	if err := ensureNotificationsTable(ctx, conn); err != nil {
		return err
	}
	actionsJSON, _ := json.Marshal(n.Actions)
	if len(actionsJSON) == 0 || string(actionsJSON) == "null" {
		actionsJSON = []byte("[]")
	}
	now := time.Now()
	d := dialectOf(conn)
	var (
		insertedID int64
		err        error
	)
	if notificationsHasPanelColumn(ctx, conn, d) {
		insertedID, err = insertReturningID(ctx, conn, d, `
			INSERT INTO "asaka_notifications" ("panel", "recipient_id", "title", "body", "tone", "icon", "actions_json", "created_at")
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, panelID, recipientID, n.Title, n.Body, n.Tone, n.Icon, string(actionsJSON), now)
	} else {
		insertedID, err = insertReturningID(ctx, conn, d, `
			INSERT INTO "asaka_notifications" ("recipient_id", "title", "body", "tone", "icon", "actions_json", "created_at")
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, recipientID, n.Title, n.Body, n.Tone, n.Icon, string(actionsJSON), now)
	}
	if err != nil {
		return err
	}
	published := *n
	if insertedID > 0 {
		published.ID = insertedID
	}
	if published.CreatedAt == "" {
		published.CreatedAt = now.UTC().Format(time.RFC3339)
	}
	// A rolled-back notification must not reach a toast: wait for the commit
	// (outside a transaction this runs at once).
	return db.AfterCommit(ctx, func(context.Context) error {
		defaultNotificationHub.publishPanel(panelID, recipientID, published)
		return nil
	})
}

func (p *Panel) popSessionNotifications(r *web.Request) []Notification {
	if r == nil || r.Session() == nil {
		return nil
	}
	raw := r.Session().Get(sessionNotificationsKey)
	if raw == nil {
		return nil
	}
	s, ok := raw.(string)
	if !ok || s == "" {
		return nil
	}
	var list []Notification
	_ = json.Unmarshal([]byte(s), &list)
	return list
}

func (p *Panel) notificationRecipient(r *web.Request) string {
	if p.NotificationRecipient != nil {
		return p.NotificationRecipient(r)
	}
	if p.hasNotificationAccounts() {
		if id := resolveRBACUserID(p, nil, r); id != "" {
			return id
		}
		if r != nil {
			if id := auth.ID(r); id != "" {
				return id
			}
		}
	}
	return ""
}

func (p *Panel) hasNotificationAccounts() bool {
	return p.accounts != nil || (p.Auth != nil && p.Auth.Enabled) || p.Guard != nil
}

func (p *Panel) allowsBroadcastNotifications() bool {
	return !p.hasNotificationAccounts() || p.broadcastNotifications
}

// notificationScope is shared by the list, read, and delete endpoints. Missing account
// identities fail closed, even if a custom recipient resolver returns empty.
func (p *Panel) notificationScope(placeholder string) string {
	own := `"recipient_id" = ` + placeholder
	if p.hasNotificationAccounts() {
		own = `(` + own + ` AND "recipient_id" <> '')`
	}
	if p.allowsBroadcastNotifications() {
		return `("recipient_id" = '' OR ` + own + `)`
	}
	return own
}

func (p *Panel) handleNotificationsIndex(r *web.Request) *web.Response {
	conn := db.From(r)
	if err := ensureNotificationsTable(r, conn); err != nil {
		return web.JSON(map[string]any{"notifications": []Notification{}, "unread_count": 0})
	}

	recipient := p.notificationRecipient(r)
	where := p.notificationScope("$1")
	args := []any{recipient}
	if notificationsHasPanelColumn(r, conn, dialectOf(conn)) {
		where += ` AND ("panel" = '' OR "panel" = $2)`
		args = append(args, p.idKey())
	}
	listSQL, listArgs := dialectOf(conn).RewriteSQLWithArgs(`
		SELECT "id", "title", "body", "tone", "icon", "actions_json"::text, "read_at", "created_at"
		FROM "asaka_notifications"
		WHERE `+where+`
		ORDER BY "id" DESC
		LIMIT 30
	`, args...)
	rows, err := conn.QueryContext(r, listSQL, listArgs...)
	if err != nil {
		return web.JSON(map[string]any{"notifications": []Notification{}, "unread_count": 0})
	}
	defer rows.Close()

	list := []Notification{}
	unread := 0
	for rows.Next() {
		var (
			item        Notification
			actionsText string
			readAt      *time.Time
			createdAt   time.Time
		)
		if err := rows.Scan(&item.ID, &item.Title, &item.Body, &item.Tone, &item.Icon, &actionsText, &readAt, &createdAt); err != nil {
			continue
		}
		if actionsText != "" {
			_ = json.Unmarshal([]byte(actionsText), &item.Actions)
		}
		if readAt != nil {
			s := readAt.Format(time.RFC3339)
			item.ReadAt = &s
		} else {
			unread++
		}
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		list = append(list, item)
	}

	return web.JSON(map[string]any{
		"notifications": list,
		"unread_count":  unread,
	})
}

func (p *Panel) handleNotificationMarkRead(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	conn := db.From(r)
	if err := ensureNotificationsTable(r, conn); err != nil {
		return web.Fail(err)
	}
	recipient := p.notificationRecipient(r)
	where := `"id" = $1 AND ` + p.notificationScope("$2")
	args := []any{id, recipient}
	if notificationsHasPanelColumn(r, conn, dialectOf(conn)) {
		where += ` AND ("panel" = '' OR "panel" = $3)`
		args = append(args, p.idKey())
	}
	readSQL, readArgs := dialectOf(conn).RewriteSQLWithArgs(`UPDATE "asaka_notifications" SET "read_at" = NOW() WHERE `+where, args...)
	if _, err := conn.ExecContext(r, readSQL, readArgs...); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"ok": true})
}

func (p *Panel) handleNotificationsMarkAllRead(r *web.Request) *web.Response {
	conn := db.From(r)
	if err := ensureNotificationsTable(r, conn); err != nil {
		return web.Fail(err)
	}
	recipient := p.notificationRecipient(r)
	where := `"read_at" IS NULL AND ` + p.notificationScope("$1")
	args := []any{recipient}
	if notificationsHasPanelColumn(r, conn, dialectOf(conn)) {
		where += ` AND ("panel" = '' OR "panel" = $2)`
		args = append(args, p.idKey())
	}
	readAllSQL, readAllArgs := dialectOf(conn).RewriteSQLWithArgs(`UPDATE "asaka_notifications" SET "read_at" = NOW() WHERE `+where, args...)
	if _, err := conn.ExecContext(r, readAllSQL, readAllArgs...); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"ok": true})
}

func (p *Panel) handleNotificationDelete(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	conn := db.From(r)
	if err := ensureNotificationsTable(r, conn); err != nil {
		return web.Fail(err)
	}
	recipient := p.notificationRecipient(r)
	query, args := p.notificationDeleteQuery(id, recipient)
	if notificationsHasPanelColumn(r, conn, dialectOf(conn)) {
		query += ` AND ("panel" = '' OR "panel" = $3)`
		args = append(args, p.idKey())
	}
	query, args = dialectOf(conn).RewriteSQLWithArgs(query, args...)
	if _, err := conn.ExecContext(r, query, args...); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"ok": true})
}

// notificationDeleteQuery never lets signed-in panels delete shared broadcast rows.
func (p *Panel) notificationDeleteQuery(id int64, recipient string) (string, []any) {
	scope := p.notificationScope("$2")
	if p.hasNotificationAccounts() {
		scope += ` AND "recipient_id" <> ''`
	} else {
		// Public panels may delete only their own recipient's rows.
		scope += ` AND "recipient_id" = $2`
	}
	return `DELETE FROM "asaka_notifications" WHERE "id" = $1 AND ` + scope, []any{id, recipient}
}

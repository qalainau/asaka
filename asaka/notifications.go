package asaka

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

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
	newTab := len(openInNewTab) > 0 && openInNewTab[0]
	n.Actions = append(n.Actions, NotificationAction{
		Label:        label,
		URL:          url,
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

func ensureNotificationsTable(ctx context.Context, conn *db.DB) error {
	var reg *string
	if err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_notifications')`).Scan(&reg); err == nil && reg != nil && *reg != "" {
		return nil
	}

	notificationsTableMu.Lock()
	defer notificationsTableMu.Unlock()
	if err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_notifications')`).Scan(&reg); err == nil && reg != nil && *reg != "" {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS "asaka_notifications" (
			"id" BIGSERIAL PRIMARY KEY,
			"recipient_id" TEXT NOT NULL DEFAULT '',
			"title" TEXT NOT NULL,
			"body" TEXT NOT NULL DEFAULT '',
			"tone" TEXT NOT NULL DEFAULT 'info',
			"icon" TEXT NOT NULL DEFAULT '',
			"actions_json" JSONB NOT NULL DEFAULT '[]'::jsonb,
			"read_at" TIMESTAMPTZ NULL,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS "idx_asaka_notifications_recipient_read"
		ON "asaka_notifications" ("recipient_id", "read_at", "id" DESC)
	`); err != nil {
		return err
	}
	return nil
}

// SendToDatabase persists this notification to the asaka_notifications table.
// recipientID may be "" for panel-wide notifications or a user ID string.
func (n *Notification) SendToDatabase(ctx context.Context, recipientID string) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	if err := ensureNotificationsTable(ctx, conn); err != nil {
		return err
	}
	actionsJSON, _ := json.Marshal(n.Actions)
	if len(actionsJSON) == 0 || string(actionsJSON) == "null" {
		actionsJSON = []byte("[]")
	}
	now := time.Now()
	var insertedID int64
	err := conn.QueryRowContext(ctx, `
		INSERT INTO "asaka_notifications" ("recipient_id", "title", "body", "tone", "icon", "actions_json", "created_at")
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING "id"
	`, recipientID, n.Title, n.Body, n.Tone, n.Icon, string(actionsJSON), now).Scan(&insertedID)
	if err != nil {
		return err
	}
	published := *n
	if insertedID > 0 {
		published.ID = insertedID
	}
	if published.CreatedAt == "" {
		published.CreatedAt = now.Format("2006-01-02 15:04")
	}
	defaultNotificationHub.publish(recipientID, published)
	return nil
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
	return ""
}

func (p *Panel) handleNotificationsIndex(r *web.Request) *web.Response {
	conn := db.From(r)
	if err := ensureNotificationsTable(r, conn); err != nil {
		return web.JSON(map[string]any{"notifications": []Notification{}, "unread_count": 0})
	}

	recipient := p.notificationRecipient(r)
	rows, err := conn.QueryContext(r, `
		SELECT "id", "title", "body", "tone", "icon", "actions_json"::text, "read_at", "created_at"
		FROM "asaka_notifications"
		WHERE "recipient_id" = '' OR "recipient_id" = $1
		ORDER BY "id" DESC
		LIMIT 30
	`, recipient)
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
		item.CreatedAt = createdAt.Format("2006-01-02 15:04")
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
	if _, err := conn.ExecContext(r, `UPDATE "asaka_notifications" SET "read_at" = NOW() WHERE "id" = $1 AND ("recipient_id" = '' OR "recipient_id" = $2)`, id, recipient); err != nil {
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
	if _, err := conn.ExecContext(r, `UPDATE "asaka_notifications" SET "read_at" = NOW() WHERE "read_at" IS NULL AND ("recipient_id" = '' OR "recipient_id" = $1)`, recipient); err != nil {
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
	query, args := notificationDeleteQuery(id, recipient)
	if _, err := conn.ExecContext(r, query, args...); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"ok": true})
}

// notificationDeleteQuery only matches rows addressed to recipient, so broadcast
// rows (empty recipient_id) can be deleted only when no recipient is configured.
func notificationDeleteQuery(id int64, recipient string) (string, []any) {
	return `DELETE FROM "asaka_notifications" WHERE "id" = $1 AND "recipient_id" = $2`, []any{id, recipient}
}

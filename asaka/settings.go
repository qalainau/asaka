package asaka

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

func settingsDDL(d Dialect) []string {
	switch d {
	case DialectMySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS ` + "`asaka_settings`" + ` (
				` + "`panel`" + ` VARCHAR(120) NOT NULL,
				` + "`group_key`" + ` VARCHAR(120) NOT NULL,
				` + "`tenant_key`" + ` VARCHAR(120) NOT NULL DEFAULT '',
				` + "`data_json`" + ` LONGTEXT NOT NULL,
				` + "`updated_at`" + ` DATETIME(6) NOT NULL,
				PRIMARY KEY (` + "`panel`, `group_key`, `tenant_key`" + `)
			)`,
		}
	case DialectSQLite:
		return []string{
			`CREATE TABLE IF NOT EXISTS "asaka_settings" (
				"panel" TEXT NOT NULL,
				"group_key" TEXT NOT NULL,
				"tenant_key" TEXT NOT NULL DEFAULT '',
				"data_json" TEXT NOT NULL,
				"updated_at" DATETIME NOT NULL,
				PRIMARY KEY ("panel", "group_key", "tenant_key")
			)`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS "asaka_settings" (
				"panel" VARCHAR(120) NOT NULL,
				"group_key" VARCHAR(120) NOT NULL,
				"tenant_key" VARCHAR(120) NOT NULL DEFAULT '',
				"data_json" TEXT NOT NULL,
				"updated_at" TIMESTAMPTZ NOT NULL,
				PRIMARY KEY ("panel", "group_key", "tenant_key")
			)`,
		}
	}
}

func (p *Panel) ensureSettingsTable(ctx context.Context) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	d := dialectOf(conn)
	if p.settingsTableExists(ctx, conn, d) {
		return nil
	}
	for _, stmt := range settingsDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (p *Panel) settingsTableExists(ctx context.Context, conn *db.DB, d Dialect) bool {
	if d == DialectPostgres {
		var name sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_settings')`).Scan(&name)
		return err == nil && name.Valid
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM `+d.QuoteIdent("asaka_settings")+` WHERE 1=0`)
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

// LoadSettings loads a typed settings struct stored under (panel, group, tenantKey).
// If no row exists yet, it returns defaults[0] (or the zero value of T) without error.
func LoadSettings[T any](ctx context.Context, p *Panel, group, tenantKey string, defaults ...T) (T, error) {
	var out T
	if len(defaults) > 0 {
		out = defaults[0]
	}
	conn := db.From(ctx)
	if conn == nil {
		return out, nil
	}
	d := dialectOf(conn)
	if !p.settingsTableExists(ctx, conn, d) {
		return out, nil
	}
	q, args := d.RewriteSQLWithArgs(
		`SELECT "data_json" FROM "asaka_settings" WHERE "panel" = $1 AND "group_key" = $2 AND "tenant_key" = $3`,
		p.idKey(), group, tenantKey,
	)
	var raw string
	err := conn.QueryRowContext(ctx, q, args...).Scan(&raw)
	if err != nil {
		if err == sql.ErrNoRows {
			return out, nil
		}
		return out, err
	}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, err
	}
	return out, nil
}

// SaveSettings persists value as JSON under (panel, group, tenantKey).
func SaveSettings[T any](ctx context.Context, p *Panel, group, tenantKey string, value T) error {
	if err := p.ensureSettingsTable(ctx); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	conn := db.From(ctx)
	d := dialectOf(conn)
	now := time.Now()
	panelID := p.idKey()

	var q string
	var args []any
	switch d {
	case DialectMySQL:
		q = `INSERT INTO ` + "`asaka_settings`" + ` (` + "`panel`, `group_key`, `tenant_key`, `data_json`, `updated_at`" + `) VALUES (?, ?, ?, ?, ?) ON DUPLICATE KEY UPDATE ` + "`data_json`" + ` = VALUES(` + "`data_json`" + `), ` + "`updated_at`" + ` = VALUES(` + "`updated_at`" + `)`
		args = []any{panelID, group, tenantKey, string(raw), now}
	default:
		q, args = d.RewriteSQLWithArgs(
			`INSERT INTO "asaka_settings" ("panel", "group_key", "tenant_key", "data_json", "updated_at") VALUES ($1, $2, $3, $4, $5) ON CONFLICT ("panel", "group_key", "tenant_key") DO UPDATE SET "data_json" = EXCLUDED."data_json", "updated_at" = EXCLUDED."updated_at"`,
			panelID, group, tenantKey, string(raw), now,
		)
	}
	_, err = conn.ExecContext(ctx, q, args...)
	return err
}

// SettingsConfig declares a typed Settings page backed by asaka_settings.
type SettingsConfig[T any] struct {
	Slug           string
	Group          string
	Title          string
	Description    string
	Icon           string
	NavGroup       string
	Cluster        string
	NavigationSort int
	SubmitLabel    string
	Defaults       T
	FormSchema     []SchemaNode
	CanAccess      func(*web.Request) bool
	// TenantKey optionally resolves the tenant scope for the settings page.
	// When nil, Asaka uses the active panel tenant (or "" when unscoped).
	TenantKey func(ctx context.Context) string
	// AfterSave optionally runs after the settings are saved to the database.
	AfterSave func(ctx context.Context, value T) error
	// SavedMessage overrides the default flash message after saving.
	SavedMessage string
}

// RegisterSettings mounts a declarative typed Settings page on p backed by
// asaka_settings, reusing Asaka's CustomPage UI, validation, and audit logging.
func RegisterSettings[T any](p *Panel, cfg SettingsConfig[T]) *Panel {
	group := cfg.Group
	if group == "" {
		group = cfg.Slug
	}
	title := cfg.Title
	if title == "" {
		title = "Settings"
	}
	icon := cfg.Icon
	if icon == "" {
		icon = "settings"
	}
	resolveTenant := func(ctx context.Context) string {
		if cfg.TenantKey != nil {
			return cfg.TenantKey(ctx)
		}
		if r, ok := ctx.(*web.Request); ok && p.TenantColumn != "" {
			if _, val, ok := p.tenantScope(r, &Resource{}); ok && val != nil {
				return fmt.Sprint(val)
			}
		}
		return ""
	}
	page := &Page{
		Slug:           cfg.Slug,
		Title:          title,
		Description:    cfg.Description,
		Icon:           icon,
		Group:          cfg.NavGroup,
		Cluster:        cfg.Cluster,
		NavigationSort: cfg.NavigationSort,
		SubmitLabel:    cfg.SubmitLabel,
		FormSchema:     cfg.FormSchema,
		CanAccess:      cfg.CanAccess,
	}
	PageFillUsing(page, func(ctx context.Context) (T, error) {
		return LoadSettings(ctx, p, group, resolveTenant(ctx), cfg.Defaults)
	})
	PageSubmitUsing(page, func(ctx context.Context, value T) (string, error) {
		tKey := resolveTenant(ctx)
		if err := SaveSettings(ctx, p, group, tKey, value); err != nil {
			return "", err
		}
		if cfg.AfterSave != nil {
			if err := cfg.AfterSave(ctx, value); err != nil {
				return "", err
			}
		}
		p.recordActivityKey(ctx, "settings:"+group, nil, "settings_updated", fmt.Sprintf("Updated settings %q", group), nil)
		if cfg.SavedMessage != "" {
			return cfg.SavedMessage, nil
		}
		return "Settings saved.", nil
	})
	return p.RegisterPages(page)
}

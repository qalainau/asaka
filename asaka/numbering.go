package asaka

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
)

// NumberReset controls when a DocumentNumbering sequence resets back to StartFrom.
type NumberReset string

const (
	NumberResetNever   NumberReset = "never"
	NumberResetYearly  NumberReset = "yearly"
	NumberResetMonthly NumberReset = "monthly"
	NumberResetDaily   NumberReset = "daily"
)

// DocumentNumbering configures automatic, transaction-locked sequential document
// numbers on a Resource (e.g. "EST-202612-0001", "INV-2026-00042").
type DocumentNumbering struct {
	// Field is the column name receiving the generated number (e.g. "order_number").
	Field string
	// Prefix is prepended before the period/sequence (e.g. "ORD-").
	Prefix string
	// Separator is placed between the period token and the padded sequence (default "-").
	// Ignored when Reset is NumberResetNever or empty.
	Separator string
	// Reset controls periodic counter resets: never (default), yearly, monthly, daily.
	Reset NumberReset
	// Padding is the zero-padded digit width of the sequence (default 4 -> "0001").
	Padding int
	// StartFrom is the initial sequence value for each period (default 1).
	StartFrom int64
	// DateField optionally names another field on the record whose date determines
	// the reset period (e.g. "issued_at"). When empty or blank, time.Now() is used.
	DateField string
	// ReadOnly prevents users from supplying a custom number on create or changing
	// the assigned number on update.
	ReadOnly bool
	// Format optionally overrides the default "<Prefix><Period><Separator><PaddedSeq>"
	// formatting.
	Format func(prefix, period string, seq int64) string
	// Now optionally overrides the clock (useful in tests).
	Now func() time.Time
}

func (n *DocumentNumbering) periodFor(ref time.Time) string {
	switch n.Reset {
	case NumberResetYearly:
		return ref.Format("2006")
	case NumberResetMonthly:
		return ref.Format("200601")
	case NumberResetDaily:
		return ref.Format("20060102")
	default:
		return ""
	}
}

func (n *DocumentNumbering) formatSeq(period string, seq int64) string {
	if n.Format != nil {
		return n.Format(n.Prefix, period, seq)
	}
	pad := n.Padding
	if pad <= 0 {
		pad = 4
	}
	numStr := fmt.Sprintf("%0*d", pad, seq)
	if period == "" {
		return n.Prefix + numStr
	}
	sep := n.Separator
	if sep == "" {
		sep = "-"
	}
	return n.Prefix + period + sep + numStr
}

func (n *DocumentNumbering) startFrom() int64 {
	if n.StartFrom > 0 {
		return n.StartFrom
	}
	return 1
}

func (n *DocumentNumbering) referenceTime(values map[string]any) time.Time {
	if n.DateField != "" && values != nil {
		if t, ok := parseFlexibleDate(values[n.DateField]); ok {
			return t
		}
	}
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func sequencesDDL(d Dialect) []string {
	switch d {
	case DialectMySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS ` + "`asaka_sequences`" + ` (
				` + "`scope_key`" + ` VARCHAR(255) PRIMARY KEY,
				` + "`next_value`" + ` BIGINT NOT NULL,
				` + "`updated_at`" + ` DATETIME(6) NOT NULL
			)`,
		}
	case DialectSQLite:
		return []string{
			`CREATE TABLE IF NOT EXISTS "asaka_sequences" (
				"scope_key" TEXT PRIMARY KEY,
				"next_value" INTEGER NOT NULL,
				"updated_at" DATETIME NOT NULL
			)`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS "asaka_sequences" (
				"scope_key" VARCHAR(255) PRIMARY KEY,
				"next_value" BIGINT NOT NULL,
				"updated_at" TIMESTAMPTZ NOT NULL
			)`,
		}
	}
}

func (p *Panel) ensureSequencesTable(ctx context.Context) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	d := dialectOf(conn)
	if p.sequencesTableExists(ctx, conn, d) {
		return nil
	}
	for _, stmt := range sequencesDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (p *Panel) sequencesTableExists(ctx context.Context, conn *db.DB, d Dialect) bool {
	if d == DialectPostgres {
		var name sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_sequences')`).Scan(&name)
		return err == nil && name.Valid
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM `+d.QuoteIdent("asaka_sequences")+` WHERE 1=0`)
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

func (p *Panel) sequenceScopeKey(res *Resource, tenantKey, period string) string {
	if period == "" {
		period = "all"
	}
	return fmt.Sprintf("%s:%s:%s:%s", p.idKey(), res.Slug, tenantKey, period)
}

// NextDocumentNumber atomically allocates and returns the next formatted document
// number for res under tenantKey using refTime (or time.Now() when zero).
func (p *Panel) NextDocumentNumber(ctx context.Context, res *Resource, tenantKey string, refTime time.Time) (string, error) {
	if res == nil || res.Numbering == nil {
		return "", errors.New("asaka: resource has no DocumentNumbering configured")
	}
	if err := p.ensureSequencesTable(ctx); err != nil {
		return "", err
	}
	cfg := res.Numbering
	if refTime.IsZero() {
		if cfg.Now != nil {
			refTime = cfg.Now()
		} else {
			refTime = time.Now()
		}
	}
	period := cfg.periodFor(refTime)
	scopeKey := p.sequenceScopeKey(res, tenantKey, period)
	start := cfg.startFrom()

	var allocated int64
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		conn := db.From(txCtx)
		d := dialectOf(conn)
		selectSQL := `SELECT "next_value" FROM "asaka_sequences" WHERE "scope_key" = $1`
		if d != DialectSQLite {
			selectSQL += " FOR UPDATE"
		}
		selectSQL, selectArgs := d.RewriteSQLWithArgs(selectSQL, scopeKey)
		var current int64
		err := conn.QueryRowContext(txCtx, selectSQL, selectArgs...).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			allocated = start
			insSQL, insArgs := d.RewriteSQLWithArgs(
				`INSERT INTO "asaka_sequences" ("scope_key", "next_value", "updated_at") VALUES ($1, $2, $3)`,
				scopeKey, start+1, time.Now(),
			)
			if _, insErr := conn.ExecContext(txCtx, insSQL, insArgs...); insErr != nil {
				// Concurrent insert race: re-read with lock and increment.
				if err2 := conn.QueryRowContext(txCtx, selectSQL, selectArgs...).Scan(&current); err2 != nil {
					return insErr
				}
				allocated = current
				updSQL, updArgs := d.RewriteSQLWithArgs(
					`UPDATE "asaka_sequences" SET "next_value" = $1, "updated_at" = $2 WHERE "scope_key" = $3`,
					current+1, time.Now(), scopeKey,
				)
				_, err2 := conn.ExecContext(txCtx, updSQL, updArgs...)
				return err2
			}
			return nil
		}
		if err != nil {
			return err
		}
		allocated = current
		updSQL, updArgs := d.RewriteSQLWithArgs(
			`UPDATE "asaka_sequences" SET "next_value" = $1, "updated_at" = $2 WHERE "scope_key" = $3`,
			current+1, time.Now(), scopeKey,
		)
		_, err = conn.ExecContext(txCtx, updSQL, updArgs...)
		return err
	})
	if err != nil {
		return "", err
	}
	return cfg.formatSeq(period, allocated), nil
}

// PreviewDocumentNumber returns the next document number that would be allocated
// without advancing the counter.
func (p *Panel) PreviewDocumentNumber(ctx context.Context, res *Resource, tenantKey string, refTime time.Time) (string, error) {
	if res == nil || res.Numbering == nil {
		return "", errors.New("asaka: resource has no DocumentNumbering configured")
	}
	cfg := res.Numbering
	if refTime.IsZero() {
		if cfg.Now != nil {
			refTime = cfg.Now()
		} else {
			refTime = time.Now()
		}
	}
	period := cfg.periodFor(refTime)
	scopeKey := p.sequenceScopeKey(res, tenantKey, period)
	conn := db.From(ctx)
	d := dialectOf(conn)
	if !p.sequencesTableExists(ctx, conn, d) {
		return cfg.formatSeq(period, cfg.startFrom()), nil
	}
	q, args := d.RewriteSQLWithArgs(`SELECT "next_value" FROM "asaka_sequences" WHERE "scope_key" = $1`, scopeKey)
	var nextVal int64
	if err := conn.QueryRowContext(ctx, q, args...).Scan(&nextVal); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return cfg.formatSeq(period, cfg.startFrom()), nil
		}
		return "", err
	}
	return cfg.formatSeq(period, nextVal), nil
}

// applyCreateNumbering fills payload[Numbering.Field] before field validation
// when the field is empty or ReadOnly.
func (p *Panel) applyCreateNumbering(ctx context.Context, res *Resource, payload map[string]any, tenantKey string) error {
	if res == nil || res.Numbering == nil || res.Numbering.Field == "" {
		return nil
	}
	cfg := res.Numbering
	existing := strings.TrimSpace(fmt.Sprint(payload[cfg.Field]))
	if payload[cfg.Field] == nil {
		existing = ""
	}
	if !cfg.ReadOnly && existing != "" {
		return nil
	}
	ref := cfg.referenceTime(payload)
	num, err := p.NextDocumentNumber(ctx, res, tenantKey, ref)
	if err != nil {
		return err
	}
	payload[cfg.Field] = num
	return nil
}

// parseFlexibleDate parses common date/datetime strings and time.Time values.
func parseFlexibleDate(raw any) (time.Time, bool) {
	if raw == nil {
		return time.Time{}, false
	}
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, false
		}
		return v, true
	case *time.Time:
		if v == nil || v.IsZero() {
			return time.Time{}, false
		}
		return *v, true
	case []byte:
		return parseDateString(string(v))
	case string:
		return parseDateString(v)
	default:
		return parseDateString(fmt.Sprint(v))
	}
}

func parseDateString(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		"2006-01-02",
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
		"2006-01-02T15:04",
		"2006/01/02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

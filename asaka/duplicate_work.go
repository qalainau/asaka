package asaka

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

func workFingerprint(parts ...any) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func addWorkLock(ctx context.Context, key string, ttl time.Duration) (added bool, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("cache unavailable: %v", v)
		}
		if err != nil {
			slog.WarnContext(ctx, "asaka: duplicate work cache unavailable; using fallback", "error", err)
		}
	}()
	return cache.Add(ctx, key, true, ttl)
}
func forgetWorkLock(ctx context.Context, key string) {
	if key == "" {
		return
	}
	defer func() {
		if v := recover(); v != nil {
			slog.WarnContext(ctx, "asaka: duplicate work lock release failed", "error", v)
		}
	}()
	if err := cache.Forget(context.WithoutCancel(ctx), key); err != nil {
		slog.WarnContext(ctx, "asaka: duplicate work lock release failed", "error", err)
	}
}
func (p *Panel) exportWorkKey(r *web.Request, res *Resource) string {
	q := url.Values{}
	for k, vals := range r.URL.Query() {
		if k == "_" {
			continue
		}
		q[k] = append([]string(nil), vals...)
		sort.Strings(q[k])
	}
	_, tenant, has := p.tenantScope(r, res)
	text, kind := "", ""
	if has {
		text, kind, _ = encodeTenant(tenant)
	}
	return "asaka:export:" + workFingerprint(p.Prefix, res.Slug, p.requestOwner(r), text, kind, q.Encode())
}

func migrateActionFingerprint(ctx context.Context, conn *db.DB) error {
	d := dialectOf(conn)
	columnQuery := `SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'asaka_action_runs' AND column_name = 'fingerprint'`
	indexQuery := `SELECT 1 FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'asaka_action_runs' AND indexname = 'asaka_action_runs_fingerprint_status'`
	if d == DialectSQLite {
		columnQuery = `SELECT 1 FROM pragma_table_info('asaka_action_runs') WHERE name = 'fingerprint'`
		indexQuery = `SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'asaka_action_runs_fingerprint_status'`
	} else if d == DialectMySQL {
		columnQuery = `SELECT 1 FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'asaka_action_runs' AND column_name = 'fingerprint'`
		indexQuery = `SELECT 1 FROM information_schema.statistics WHERE table_schema = DATABASE() AND table_name = 'asaka_action_runs' AND index_name = 'asaka_action_runs_fingerprint_status' LIMIT 1`
	}
	var one int
	if err := conn.QueryRowContext(ctx, columnQuery).Scan(&one); err != nil {
		q, _ := d.RewriteSQLWithArgs(`ALTER TABLE "asaka_action_runs" ADD COLUMN "fingerprint" VARCHAR(64) NULL`)
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := conn.QueryRowContext(ctx, indexQuery).Scan(&one); err != nil {
		q, _ := d.RewriteSQLWithArgs(`CREATE INDEX "asaka_action_runs_fingerprint_status" ON "asaka_action_runs" ("fingerprint", "status")`)
		_, err := conn.ExecContext(ctx, q)
		return err
	}
	return nil
}

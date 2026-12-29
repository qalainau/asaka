package asaka

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	maxSharedTagRunes       = 100
	maxSharedTagSuggestions = 20
)

func sharedTagsDDL(d Dialect) []string {
	switch d.Normalized() {
	case DialectMySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_tags (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				tenant_key VARCHAR(120) NOT NULL DEFAULT '',
				pool VARCHAR(120) NOT NULL,
				name VARCHAR(120) NOT NULL,
				canonical VARCHAR(120) NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE KEY uq_asaka_tags_pool_canonical (tenant_key, pool, canonical)
			)`,
			`CREATE TABLE IF NOT EXISTS asaka_taggables (
				tag_id BIGINT NOT NULL,
				tenant_key VARCHAR(120) NOT NULL DEFAULT '',
				resource VARCHAR(120) NOT NULL,
				record_id VARCHAR(120) NOT NULL,
				pool VARCHAR(120) NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (tag_id, resource, record_id, pool),
				INDEX idx_asaka_taggables_lookup (tenant_key, resource, record_id, pool),
				INDEX idx_asaka_taggables_pool (tenant_key, pool, resource)
			)`,
		}
	case DialectSQLite:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_tags (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				tenant_key TEXT NOT NULL DEFAULT '',
				pool TEXT NOT NULL,
				name TEXT NOT NULL,
				canonical TEXT NOT NULL,
				created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (tenant_key, pool, canonical)
			)`,
			`CREATE TABLE IF NOT EXISTS asaka_taggables (
				tag_id INTEGER NOT NULL,
				tenant_key TEXT NOT NULL DEFAULT '',
				resource TEXT NOT NULL,
				record_id TEXT NOT NULL,
				pool TEXT NOT NULL,
				created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (tag_id, resource, record_id, pool)
			)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_taggables_lookup ON asaka_taggables (tenant_key, resource, record_id, pool)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_taggables_pool ON asaka_taggables (tenant_key, pool, resource)`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_tags (
				id BIGSERIAL PRIMARY KEY,
				tenant_key TEXT NOT NULL DEFAULT '',
				pool TEXT NOT NULL,
				name TEXT NOT NULL,
				canonical TEXT NOT NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				UNIQUE (tenant_key, pool, canonical)
			)`,
			`CREATE TABLE IF NOT EXISTS asaka_taggables (
				tag_id BIGINT NOT NULL,
				tenant_key TEXT NOT NULL DEFAULT '',
				resource TEXT NOT NULL,
				record_id TEXT NOT NULL,
				pool TEXT NOT NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				PRIMARY KEY (tag_id, resource, record_id, pool)
			)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_taggables_lookup ON asaka_taggables (tenant_key, resource, record_id, pool)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_taggables_pool ON asaka_taggables (tenant_key, pool, resource)`,
		}
	}
}

func ensureSharedTagsTables(ctx context.Context, conn *db.DB, d Dialect) error {
	if conn == nil {
		return nil
	}
	for _, stmt := range sharedTagsDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// NormalizeTag trims and collapses internal whitespace while preserving signs
// (so "C", "C++" and "C#" stay distinct). Tags are case-insensitively unified
// via canonical and capped at 100 runes.
func NormalizeTag(raw string) (display, canonical string, ok bool) {
	parts := strings.Fields(strings.TrimSpace(raw))
	if len(parts) == 0 {
		return "", "", false
	}
	display = strings.Join(parts, " ")
	if utf8.RuneCountInString(display) > maxSharedTagRunes {
		runes := []rune(display)
		display = string(runes[:maxSharedTagRunes])
	}
	canonical = strings.ToLower(display)
	return display, canonical, true
}

func parseTagSlice(raw any) []string {
	switch v := raw.(type) {
	case nil:
		return nil
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// TagsOf returns the shared tag names attached to a record in the given pool.
func TagsOf(ctx context.Context, resource string, recordID any, pool string) ([]string, error) {
	return TagsOfInTenant(ctx, "", resource, recordID, pool)
}

// TagsOfInTenant returns the shared tag names attached to a record within a tenant.
func TagsOfInTenant(ctx context.Context, tenantKey, resource string, recordID any, pool string) ([]string, error) {
	conn := db.From(ctx)
	if conn == nil {
		return nil, nil
	}
	d := dialectOf(conn)
	q, args := d.RewriteSQLWithArgs(
		`SELECT t."name" FROM asaka_taggables tg JOIN asaka_tags t ON t."id" = tg."tag_id" WHERE tg."tenant_key" = $1 AND tg."resource" = $2 AND tg."record_id" = $3 AND tg."pool" = $4 ORDER BY t."name" ASC`,
		tenantKey, resource, fmt.Sprint(recordID), pool,
	)
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// SyncSharedTags replaces the shared tags attached to (resource, recordID, pool).
func SyncSharedTags(ctx context.Context, d Dialect, tenantKey, resource string, recordID any, pool string, rawTags []string) error {
	conn := db.From(ctx)
	if conn == nil || strings.TrimSpace(pool) == "" {
		return nil
	}
	if err := ensureSharedTagsTables(ctx, conn, d); err != nil {
		return err
	}
	recKey := fmt.Sprint(recordID)
	delSQL, delArgs := d.RewriteSQLWithArgs(
		`DELETE FROM asaka_taggables WHERE "tenant_key" = $1 AND "resource" = $2 AND "record_id" = $3 AND "pool" = $4`,
		tenantKey, resource, recKey, pool,
	)
	if _, err := conn.ExecContext(ctx, delSQL, delArgs...); err != nil {
		return err
	}

	seen := map[string]bool{}
	now := time.Now()
	for _, raw := range rawTags {
		display, canonical, ok := NormalizeTag(raw)
		if !ok || seen[canonical] {
			continue
		}
		seen[canonical] = true

		tagID, err := findOrCreateSharedTag(ctx, conn, d, tenantKey, pool, display, canonical, now)
		if err != nil {
			return err
		}
		insSQL, insArgs := d.RewriteSQLWithArgs(
			`INSERT INTO asaka_taggables ("tag_id", "tenant_key", "resource", "record_id", "pool", "created_at") VALUES ($1, $2, $3, $4, $5, $6)`,
			tagID, tenantKey, resource, recKey, pool, now,
		)
		if _, err := conn.ExecContext(ctx, insSQL, insArgs...); err != nil {
			return err
		}
	}
	return nil
}

func findOrCreateSharedTag(ctx context.Context, conn *db.DB, d Dialect, tenantKey, pool, display, canonical string, now time.Time) (int64, error) {
	selSQL, selArgs := d.RewriteSQLWithArgs(
		`SELECT "id" FROM asaka_tags WHERE "tenant_key" = $1 AND "pool" = $2 AND "canonical" = $3`,
		tenantKey, pool, canonical,
	)
	var id int64
	if err := conn.QueryRowContext(ctx, selSQL, selArgs...).Scan(&id); err == nil && id > 0 {
		return id, nil
	}

	insSQL := `INSERT INTO asaka_tags ("tenant_key", "pool", "name", "canonical", "created_at") VALUES ($1, $2, $3, $4, $5)`
	newID, err := insertReturningID(ctx, conn, d, insSQL, tenantKey, pool, display, canonical, now)
	if err == nil && newID > 0 {
		return newID, nil
	}
	// Concurrent insert race fallback: re-select existing row.
	if err2 := conn.QueryRowContext(ctx, selSQL, selArgs...).Scan(&id); err2 == nil && id > 0 {
		return id, nil
	}
	return 0, err
}

func deleteSharedTagsForRecord(ctx context.Context, d Dialect, tenantKey, resource string, recordID any) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	q, args := d.RewriteSQLWithArgs(
		`DELETE FROM asaka_taggables WHERE "tenant_key" = $1 AND "resource" = $2 AND "record_id" = $3`,
		tenantKey, resource, fmt.Sprint(recordID),
	)
	_, err := conn.ExecContext(ctx, q, args...)
	return err
}

func (p *Panel) syncRecordSharedTags(r *web.Request, res *Resource, recordID any, payload map[string]any) error {
	tKey := p.tenantKeyForRecord(r, res)
	for _, f := range res.EffectiveFields() {
		if f.SharedTagsPool == "" {
			continue
		}
		raw, present := payload[f.Name]
		if !present {
			continue
		}
		if err := SyncSharedTags(r, p.Dialect, tKey, res.Slug, recordID, f.SharedTagsPool, parseTagSlice(raw)); err != nil {
			return err
		}
	}
	return nil
}

func (p *Panel) hydrateRecordsSharedTags(r *web.Request, res *Resource, records []map[string]any) {
	if len(records) == 0 {
		return
	}
	pools := map[string]string{} // fieldName -> pool
	for _, c := range res.Columns {
		if c.SharedTagsPool != "" {
			pools[c.Name] = c.SharedTagsPool
		}
	}
	for _, f := range res.EffectiveFields() {
		if f.SharedTagsPool != "" {
			pools[f.Name] = f.SharedTagsPool
		}
	}
	if len(pools) == 0 {
		return
	}
	conn := db.From(r)
	if conn == nil {
		return
	}
	tKey := p.tenantKeyForRecord(r, res)
	recIDs := make([]string, 0, len(records))
	seenID := map[string]bool{}
	for _, rec := range records {
		if rec["id"] == nil {
			continue
		}
		k := fmt.Sprint(rec["id"])
		if !seenID[k] {
			seenID[k] = true
			recIDs = append(recIDs, k)
		}
	}
	if len(recIDs) == 0 {
		return
	}
	if err := ensureSharedTagsTables(r, conn, p.Dialect); err != nil {
		return
	}

	for fieldName, pool := range pools {
		ph := make([]string, len(recIDs))
		args := make([]any, 0, len(recIDs)+3)
		args = append(args, tKey, res.Slug, pool)
		for i, id := range recIDs {
			ph[i] = fmt.Sprintf("$%d", i+4)
			args = append(args, id)
		}
		q, rargs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(`SELECT tg."record_id", t."name" FROM asaka_taggables tg JOIN asaka_tags t ON t."id" = tg."tag_id" WHERE tg."tenant_key" = $1 AND tg."resource" = $2 AND tg."pool" = $3 AND tg."record_id" IN (%s) ORDER BY t."name" ASC`, strings.Join(ph, ", ")),
			args...,
		)
		rows, err := conn.QueryContext(r, q, rargs...)
		if err != nil {
			continue
		}
		byRec := map[string][]string{}
		for rows.Next() {
			var recID, name string
			if err := rows.Scan(&recID, &name); err == nil {
				byRec[recID] = append(byRec[recID], name)
			}
		}
		rows.Close()
		for _, rec := range records {
			k := fmt.Sprint(rec["id"])
			if tags, ok := byRec[k]; ok {
				rec[fieldName] = tags
			} else {
				rec[fieldName] = []string{}
			}
		}
	}
}

func (p *Panel) tenantKeyForRecord(r *web.Request, res *Resource) string {
	if _, val, ok := p.tenantScope(r, res); ok && val != nil {
		return fmt.Sprint(val)
	}
	return ""
}

// handleSharedTagSuggestions serves GET {prefix}/_tags/{pool}?q=...
// Suggestions only include tags attached to resources the caller may view in
// the current tenant, ranked: exact match, prefix match, substring match,
// then most used first (up to 20).
func (p *Panel) handleSharedTagSuggestions(r *web.Request) *web.Response {
	pool := strings.TrimSpace(r.PathValue("pool"))
	if pool == "" {
		return web.JSON(map[string]any{"tags": []string{}})
	}
	conn := db.From(r)
	if conn == nil {
		return web.JSON(map[string]any{"tags": []string{}})
	}

	allowedResources := make([]string, 0)
	tKey := ""
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		usesPool := false
		visibleOnTable := false
		for _, c := range res.Columns {
			if c.SharedTagsPool == pool && (c.VisibleIf == nil || c.VisibleIf(r)) {
				usesPool = true
				visibleOnTable = true
			}
		}
		for _, f := range res.EffectiveFields() {
			if f.SharedTagsPool == pool && (f.VisibleIf == nil || f.VisibleIf(r)) {
				usesPool = true
			}
		}
		if !usesPool {
			continue
		}
		// Tags shown only on forms require create/update permission; tags on
		// table columns or filters require view permission.
		if visibleOnTable {
			if !res.Policy.AllowsView(r) {
				continue
			}
		} else {
			if !res.Policy.AllowsCreate(r) && !res.Policy.AllowsUpdate(r) {
				continue
			}
		}
		allowedResources = append(allowedResources, res.Slug)
		if tKey == "" {
			tKey = p.tenantKeyForRecord(r, res)
		}
	}
	if len(allowedResources) == 0 {
		return web.JSON(map[string]any{"tags": []string{}})
	}
	if err := ensureSharedTagsTables(r, conn, p.Dialect); err != nil {
		return web.Fail(err)
	}

	ph := make([]string, len(allowedResources))
	args := make([]any, 0, len(allowedResources)+2)
	args = append(args, tKey, pool)
	for i, slug := range allowedResources {
		ph[i] = fmt.Sprintf("$%d", i+3)
		args = append(args, slug)
	}

	q, rargs := p.Dialect.RewriteSQLWithArgs(
		fmt.Sprintf(`SELECT t."name", t."canonical", COUNT(*) AS cnt FROM asaka_taggables tg JOIN asaka_tags t ON t."id" = tg."tag_id" WHERE tg."tenant_key" = $1 AND tg."pool" = $2 AND tg."resource" IN (%s) GROUP BY t."id", t."name", t."canonical"`, strings.Join(ph, ", ")),
		args...,
	)
	rows, err := conn.QueryContext(r, q, rargs...)
	if err != nil {
		return web.Fail(err)
	}
	defer rows.Close()

	type candidate struct {
		name      string
		canonical string
		count     int
		rank      int
	}
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var list []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.name, &c.canonical, &c.count); err != nil {
			continue
		}
		if query != "" {
			switch {
			case c.canonical == query:
				c.rank = 0
			case strings.HasPrefix(c.canonical, query):
				c.rank = 1
			case strings.Contains(c.canonical, query):
				c.rank = 2
			default:
				continue
			}
		}
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].rank != list[j].rank {
			return list[i].rank < list[j].rank
		}
		if list[i].count != list[j].count {
			return list[i].count > list[j].count
		}
		return list[i].name < list[j].name
	})
	if len(list) > maxSharedTagSuggestions {
		list = list[:maxSharedTagSuggestions]
	}
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.name
	}
	return web.JSON(map[string]any{"tags": out})
}

func sharedTagsFilterClause(d Dialect, res *Resource, pool, rawTag string, argIdx int) (string, []any, int) {
	_, canonical, ok := NormalizeTag(rawTag)
	if !ok || strings.TrimSpace(pool) == "" {
		return "", nil, argIdx
	}
	castID := `CAST(base."id" AS TEXT)`
	if d.Normalized() == DialectMySQL {
		castID = `CAST(base."id" AS CHAR)`
	}
	clause := fmt.Sprintf(
		`EXISTS (SELECT 1 FROM asaka_taggables tg JOIN asaka_tags t ON t."id" = tg."tag_id" WHERE tg."resource" = $%d AND tg."pool" = $%d AND tg."record_id" = %s AND t."canonical" = $%d)`,
		argIdx, argIdx+1, castID, argIdx+2,
	)
	return clause, []any{res.Slug, pool, canonical}, argIdx + 3
}

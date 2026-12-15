package asaka

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// resolveTableTabs evaluates live row counts for each configured TableTab on a resource.
func (p *Panel) resolveTableTabs(r *web.Request, conn *db.DB, res *Resource) []TableTab {
	if len(res.Tabs) == 0 {
		return nil
	}
	out := make([]TableTab, len(res.Tabs))
	copy(out, res.Tabs)
	if conn == nil {
		return out
	}

	whereParts := []string{"1=1"}
	args := []any{}
	argIdx := 1
	if res.SoftDeletes {
		whereParts = append(whereParts, `base."deleted_at" IS NULL`)
	}
	whereParts, args, argIdx = p.appendReadWhere(r, res, "base", whereParts, args, argIdx)

	selectExprs := make([]string, len(res.Tabs))
	for i, tab := range res.Tabs {
		if strings.TrimSpace(tab.WhereSQL) == "" {
			selectExprs[i] = `COUNT(*)`
			continue
		}
		rebased := rebaseSQLFor(p.Dialect, tab.WhereSQL, argIdx)
		selectExprs[i] = fmt.Sprintf(`COUNT(CASE WHEN %s THEN 1 END)`, rebased)
		args = append(args, tab.WhereArgs...)
		argIdx += len(tab.WhereArgs)
	}

	q := fmt.Sprintf(
		`SELECT %s FROM %s AS base WHERE %s`,
		strings.Join(selectExprs, ", "), quoteIdent(res.Table), strings.Join(whereParts, " AND "),
	)
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	counts := make([]int64, len(res.Tabs))
	ptrs := make([]any, len(res.Tabs))
	for i := range counts {
		ptrs[i] = &counts[i]
	}

	qctx, cancel := p.queryCtx(r)
	defer cancel()
	if err := conn.QueryRowContext(qctx, q, args...).Scan(ptrs...); err == nil {
		for i := range out {
			out[i].Count = counts[i]
		}
	}
	return out
}

// rebaseSQLPlaceholders shifts $1, $2, ... in a SQL fragment to start at
// startIdx. Strings and quoted identifiers are left alone.
func rebaseSQLPlaceholders(sqlFrag string, startIdx int) string {
	return rebaseSQL(sqlFrag, startIdx, false)
}

// rebaseSQLFor is rebaseSQLPlaceholders for the quoting of d: MySQL takes a
// backslash as the escape of a quote in a string.
func rebaseSQLFor(d Dialect, sqlFrag string, startIdx int) string {
	return rebaseSQL(sqlFrag, startIdx, d.Normalized() == DialectMySQL)
}

func rebaseSQL(sqlFrag string, startIdx int, backslash bool) string {
	if startIdx <= 1 {
		return sqlFrag
	}
	var b strings.Builder
	b.Grow(len(sqlFrag) + 8)
	for i := 0; i < len(sqlFrag); i++ {
		ch := sqlFrag[i]
		switch {
		case (ch == '\'' || ch == '"' || ch == '`'):
			end := i + 1
			for ; end < len(sqlFrag); end++ {
				if backslash && sqlFrag[end] == '\\' && ch != '`' {
					end++
					continue
				}
				if sqlFrag[end] == ch {
					if end+1 < len(sqlFrag) && sqlFrag[end+1] == ch {
						end++ // a doubled quote is part of the string
						continue
					}
					break
				}
			}
			if end >= len(sqlFrag) {
				end = len(sqlFrag) - 1
			}
			b.WriteString(sqlFrag[i : end+1])
			i = end
		case ch == '$' && i+1 < len(sqlFrag) && sqlFrag[i+1] >= '1' && sqlFrag[i+1] <= '9':
			j := i + 1
			for j < len(sqlFrag) && sqlFrag[j] >= '0' && sqlFrag[j] <= '9' {
				j++
			}
			if n, err := strconv.Atoi(sqlFrag[i+1 : j]); err == nil && n > 0 {
				b.WriteString(fmt.Sprintf("$%d", n+startIdx-1))
				i = j - 1
				continue
			}
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// handleRestore restores a soft-deleted record by clearing deleted_at.
func (p *Panel) handleRestore(r *web.Request, res *Resource) *web.Response {
	if !res.SoftDeletes || !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	if res.Model != nil {
		return p.handleRestoreModel(r, res)
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	if res.Policy.CanUpdateRecord != nil {
		if resp := p.authorizeRecord(r, res, id, res.Policy.AllowsUpdateRecord); resp != nil {
			return resp
		}
	}

	whereParts := []string{`"id" = $2`}
	args := []any{time.Now(), id}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 3)

	q := fmt.Sprintf(`UPDATE "%s" SET "deleted_at" = NULL, "updated_at" = $1 WHERE %s`, res.Table, strings.Join(whereParts, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	if _, err := db.From(r).ExecContext(r, q, args...); err != nil {
		return web.Fail(err)
	}
	p.recordActivity(r, res.Slug, &id, "restored", fmt.Sprintf("Restored %s #%d", res.SingularLabel, id))
	msg := p.tr(r).record("flashRestored", res.SingularLabel, id)
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

// handleForceDelete permanently deletes a soft-deleted record.
func (p *Panel) handleForceDelete(r *web.Request, res *Resource) *web.Response {
	if !res.SoftDeletes || !res.Policy.AllowsDelete(r) {
		return web.Abort(http.StatusForbidden)
	}
	if res.Model != nil {
		return p.handleForceDeleteModel(r, res)
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}

	// Only a record in the trash, inside the tenant, may be removed; look
	// before the policy and the hook, so that a refused row runs neither.
	trashed := []string{`"id" = $1`, `"deleted_at" IS NOT NULL`}
	targs := []any{id}
	trashed, targs, _ = p.appendTenantWhere(r, res, "", trashed, targs, 2)
	tq, targs := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE %s`, res.Table, strings.Join(trashed, " AND ")), targs...)
	var inTrash int64
	if err := db.From(r).QueryRowContext(r, tq, targs...).Scan(&inTrash); err != nil {
		return web.Fail(err)
	}
	if inTrash == 0 {
		return web.Abort(http.StatusNotFound)
	}
	if res.Policy.CanDeleteRecord != nil {
		if resp := p.authorizeRecord(r, res, id, res.Policy.AllowsDeleteRecord); resp != nil {
			return resp
		}
	}
	if res.Hooks.BeforeDelete != nil {
		if err := res.Hooks.BeforeDelete(r, id); err != nil {
			return web.Fail(err)
		}
	}

	whereParts := []string{`"id" = $1`, `"deleted_at" IS NOT NULL`}
	args := []any{id}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 2)

	q := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, res.Table, strings.Join(whereParts, " AND "))
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	var result sql.Result
	err = p.deleteRoleUsers(r, res, []any{id}, true, func(ctx context.Context) error {
		var err error
		result, err = db.From(ctx).ExecContext(ctx, q, args...)
		return err
	})
	if err != nil {
		return web.Fail(err)
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		return web.Abort(http.StatusNotFound)
	}

	if res.Hooks.AfterDelete != nil {
		_ = res.Hooks.AfterDelete(r, id)
	}
	p.recordActivity(r, res.Slug, &id, "force_deleted", fmt.Sprintf("Permanently deleted %s #%d", res.SingularLabel, id))
	msg := p.tr(r).record("flashForceDeleted", res.SingularLabel, id)
	Notify(msg).Warning().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

// handleReorder updates the configured ReorderColumn for an ordered list of record IDs.
func (p *Panel) handleReorder(r *web.Request, res *Resource) *web.Response {
	if res.ReorderColumn == "" || !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	// The column is a field that the user may not edit (or may not even see): the order is not theirs to change.
	if res.hiddenFields[res.ReorderColumn] {
		return web.Abort(http.StatusForbidden)
	}
	for _, f := range res.EffectiveFields() {
		if f.Name == res.ReorderColumn && f.NotEditable {
			return web.Abort(http.StatusForbidden)
		}
	}

	var body struct {
		IDs []any `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 {
		return web.JSON(map[string]any{"error": "ids required"}).WithStatus(http.StatusBadRequest)
	}
	if len(body.IDs) > 500 {
		return web.JSON(map[string]any{"error": "too many ids (max 500)"}).WithStatus(http.StatusBadRequest)
	}

	keys := make([]any, 0, len(body.IDs))
	for _, raw := range body.IDs {
		k, ok := parseRawResourceKey(res, raw)
		if !ok {
			return web.JSON(map[string]any{"error": "invalid id in ids"}).WithStatus(http.StatusBadRequest)
		}
		keys = append(keys, k)
	}

	if res.Policy.CanUpdateRecord != nil {
		for _, key := range keys {
			record, err := p.fetchRecordByID(r, res, key, false)
			if err != nil {
				return web.Fail(err)
			}
			if record != nil && !res.Policy.AllowsUpdateRecord(r, record) {
				return res.denied(record)
			}
		}
	}

	conn := db.From(r)
	tx, err := conn.Begin(r)
	if err != nil {
		return web.Fail(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(r)
		}
	}()

	// Keys and positions are bound. The ELSE keeps the column's own type for
	// the CASE, so PostgreSQL does not read the bound positions as text.
	args := []any{time.Now()}
	var order strings.Builder
	inList := make([]string, len(keys))
	for idx, key := range keys {
		args = append(args, sqlKey(key), int64(idx+1))
		fmt.Fprintf(&order, " WHEN $%d THEN $%d", len(args)-1, len(args))
	}
	for idx, key := range keys {
		args = append(args, sqlKey(key))
		inList[idx] = fmt.Sprintf("$%d", len(args))
	}
	whereParts := []string{fmt.Sprintf(`"id" IN (%s)`, strings.Join(inList, ", "))}
	whereParts, args, _ = p.appendReadWhere(r, res, "", whereParts, args, len(args)+1)

	col := quoteIdent(res.ReorderColumn)
	q := fmt.Sprintf(
		`UPDATE %s SET %s = CASE "id"%s ELSE %s END, "updated_at" = $1 WHERE %s`,
		quoteIdent(res.Table), col, order.String(), col, strings.Join(whereParts, " AND "),
	)
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	if _, err := tx.ExecContext(r, q, args...); err != nil {
		return web.Fail(err)
	}
	if err := tx.Commit(r); err != nil {
		return web.Fail(err)
	}
	committed = true

	p.recordActivity(r, res.Slug, nil, "reordered", fmt.Sprintf("Reordered %d %s", len(keys), res.Label))
	return web.JSON(map[string]any{"ok": true, "count": len(keys)})
}

// parseRawResourceKey converts a JSON-decoded id (float64, int64, string, json.Number)
// into the Resource's key type via res.routeKey.
func parseRawResourceKey(res *Resource, raw any) (any, bool) {
	if raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case float64:
		if v != float64(int64(v)) {
			return nil, false
		}
		return res.routeKey(strconv.FormatInt(int64(v), 10))
	case int64:
		return res.routeKey(strconv.FormatInt(v, 10))
	case int:
		return res.routeKey(strconv.Itoa(v))
	case json.Number:
		return res.routeKey(v.String())
	case string:
		return res.routeKey(strings.TrimSpace(v))
	default:
		return res.routeKey(fmt.Sprint(v))
	}
}

package asaka

import (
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
	whereParts, args, argIdx = p.appendTenantWhere(r, res, "base", whereParts, args, argIdx)

	selectExprs := make([]string, len(res.Tabs))
	for i, tab := range res.Tabs {
		if strings.TrimSpace(tab.WhereSQL) == "" {
			selectExprs[i] = `COUNT(*)`
			continue
		}
		rebased := rebaseSQLPlaceholders(tab.WhereSQL, argIdx)
		selectExprs[i] = fmt.Sprintf(`COUNT(*) FILTER (WHERE %s)`, rebased)
		args = append(args, tab.WhereArgs...)
		argIdx += len(tab.WhereArgs)
	}

	q := fmt.Sprintf(
		`SELECT %s FROM %s AS base WHERE %s`,
		strings.Join(selectExprs, ", "), quoteIdent(res.Table), strings.Join(whereParts, " AND "),
	)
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

// rebaseSQLPlaceholders shifts $1, $2, ... in a SQL fragment to start at startIdx.
func rebaseSQLPlaceholders(sqlFrag string, startIdx int) string {
	if startIdx <= 1 {
		return sqlFrag
	}
	var b strings.Builder
	b.Grow(len(sqlFrag) + 8)
	for i := 0; i < len(sqlFrag); i++ {
		if sqlFrag[i] == '$' && i+1 < len(sqlFrag) && sqlFrag[i+1] >= '1' && sqlFrag[i+1] <= '9' {
			j := i + 1
			for j < len(sqlFrag) && sqlFrag[j] >= '0' && sqlFrag[j] <= '9' {
				j++
			}
			n, err := strconv.Atoi(sqlFrag[i+1 : j])
			if err == nil && n > 0 {
				b.WriteString(fmt.Sprintf("$%d", n+startIdx-1))
				i = j - 1
				continue
			}
		}
		b.WriteByte(sqlFrag[i])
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

	whereParts := []string{`"id" = $2`}
	args := []any{time.Now(), id}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 3)

	q := fmt.Sprintf(`UPDATE "%s" SET "deleted_at" = NULL, "updated_at" = $1 WHERE %s`, res.Table, strings.Join(whereParts, " AND "))
	if _, err := db.From(r).ExecContext(r, q, args...); err != nil {
		return web.Fail(err)
	}
	p.recordActivity(r, res.Slug, &id, "restored", fmt.Sprintf("Restored %s #%d", res.SingularLabel, id))
	Notify(fmt.Sprintf("Restored %s #%d.", res.SingularLabel, id)).Success().Send(r)
	r.Session().Flash("flash", fmt.Sprintf("Restored %s #%d.", res.SingularLabel, id))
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

	if res.Hooks.BeforeDelete != nil {
		if err := res.Hooks.BeforeDelete(r, id); err != nil {
			return web.Fail(err)
		}
	}

	whereParts := []string{`"id" = $1`}
	args := []any{id}
	whereParts, args, _ = p.appendTenantWhere(r, res, "", whereParts, args, 2)

	q := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, res.Table, strings.Join(whereParts, " AND "))
	if _, err := db.From(r).ExecContext(r, q, args...); err != nil {
		return web.Fail(err)
	}

	if res.Hooks.AfterDelete != nil {
		_ = res.Hooks.AfterDelete(r, id)
	}
	p.recordActivity(r, res.Slug, &id, "force_deleted", fmt.Sprintf("Permanently deleted %s #%d", res.SingularLabel, id))
	Notify(fmt.Sprintf("Permanently deleted %s #%d.", res.SingularLabel, id)).Warning().Send(r)
	r.Session().Flash("flash", fmt.Sprintf("Permanently deleted %s #%d.", res.SingularLabel, id))
	return web.Redirect(fmt.Sprintf("%s/%s", p.Prefix, res.Slug))
}

// handleReorder updates the configured ReorderColumn for an ordered list of record IDs.
func (p *Panel) handleReorder(r *web.Request, res *Resource) *web.Response {
	if res.ReorderColumn == "" || !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}

	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.IDs) == 0 {
		return web.JSON(map[string]any{"error": "ids required"}).WithStatus(http.StatusBadRequest)
	}
	if len(body.IDs) > 500 {
		return web.JSON(map[string]any{"error": "too many ids (max 500)"}).WithStatus(http.StatusBadRequest)
	}

	if res.Policy.CanUpdateRecord != nil {
		for _, id := range body.IDs {
			record, err := p.fetchRecordByID(r, res, id, false)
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

	idParts := make([]string, len(body.IDs))
	ordParts := make([]string, len(body.IDs))
	for idx, id := range body.IDs {
		idParts[idx] = strconv.FormatInt(id, 10)
		ordParts[idx] = strconv.Itoa(idx + 1)
	}
	idsArray := "{" + strings.Join(idParts, ",") + "}"
	ordsArray := "{" + strings.Join(ordParts, ",") + "}"

	now := time.Now()
	whereParts := []string{`t."id" = v.id`}
	args := []any{now, idsArray, ordsArray}
	whereParts, args, _ = p.appendTenantWhere(r, res, "t", whereParts, args, 4)

	q := fmt.Sprintf(
		`UPDATE %s AS t SET %s = v.ord, "updated_at" = $1 FROM (SELECT unnest($2::bigint[]) AS id, unnest($3::int[]) AS ord) AS v WHERE %s`,
		quoteIdent(res.Table), quoteIdent(res.ReorderColumn), strings.Join(whereParts, " AND "),
	)
	if _, err := tx.ExecContext(r, q, args...); err != nil {
		return web.Fail(err)
	}
	if err := tx.Commit(r); err != nil {
		return web.Fail(err)
	}
	committed = true

	p.recordActivity(r, res.Slug, nil, "reordered", fmt.Sprintf("Reordered %d %s", len(body.IDs), res.Label))
	return web.JSON(map[string]any{"ok": true, "count": len(body.IDs)})
}

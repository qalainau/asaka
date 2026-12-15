package asaka

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	defaultBulkLimit = 10000
	// bulkChunk is how many rows a bulk run reads, and deletes, in one query.
	bulkChunk = 500
	// bulkListed is how many refused or failed rows the result lists on the screen.
	bulkListed    = 100
	bulkResultTTL = 15 * time.Minute
	// bulkRefusedMax is the most refused ids that the screen is given to continue with; with more, "continue" is not offered.
	bulkRefusedMax = 1000
)

// BulkStatus is what happened to one record of a bulk delete or bulk action.
type BulkStatus string

const (
	// BulkDone: the record was changed.
	BulkDone BulkStatus = "done"
	// BulkRejected: the record was refused (the policy, Authorize or asaka.Reject).
	BulkRejected BulkStatus = "rejected"
	// BulkFailed: the record was tried and an error stopped it.
	BulkFailed BulkStatus = "failed"
	// BulkSkipped: the record was not tried (not found, or the run stopped first).
	BulkSkipped BulkStatus = "skipped"
)

// BulkRecord is the outcome for one record. ID is the record's key: a number
// for an integer key, a string for any other.
type BulkRecord struct {
	ID     any        `json:"id"`
	Label  string     `json:"label,omitempty"`
	Status BulkStatus `json:"status"`
	Reason string     `json:"reason,omitempty"`
	// Code names a reason that Asaka wrote itself (forbidden, not_found,
	// blocked, failed, stopped), so the screen can translate it.
	Code string `json:"code,omitempty"`
}

// BulkResult is what a bulk run did, record by record, in the order selected.
type BulkResult struct {
	Records []BulkRecord
}

// Count is the number of records with status s.
func (b BulkResult) Count(s BulkStatus) int {
	n := 0
	for _, r := range b.Records {
		if r.Status == s {
			n++
		}
	}
	return n
}

// RejectError is the error that Reject returns.
type RejectError struct{ Reason string }

func (e *RejectError) Error() string { return e.Reason }

// Reject refuses one record from a WithEach action, with a reason that the
// user sees. The other records go on.
func Reject(reason string) error { return &RejectError{Reason: reason} }

const (
	reasonForbidden = "You do not have permission."
	reasonNotFound  = "Not found."
	reasonBlocked   = "Not run, because other rows were refused."
	reasonStopped   = "Not run, because an earlier row failed."
	reasonFailed    = "The action failed for this row."
	reasonRefused   = "Refused."
	reasonCancelled = "Not run, because the request ended."
	reasonDeleted   = "Already deleted."
)

// bulkLimit is the most rows one bulk run takes.
func (p *Panel) bulkLimit(res *Resource, action *Action) int {
	switch {
	case action != nil && action.bulkLimit > 0:
		return action.bulkLimit
	case res.BulkLimit > 0:
		return res.BulkLimit
	case p.BulkLimit > 0:
		return p.BulkLimit
	}
	return defaultBulkLimit
}

// bulkBody is the body of a bulk delete or bulk action. The selection is
// either "ids" (the picked rows; the top-level ids of older clients mean the
// same) or "all" (every row of the list's query), and except leaves rows out
// of either. Nothing in it says how many rows there are.
type bulkBody struct {
	Versions map[string]string `json:"versions"`
	IDs      []json.RawMessage `json:"ids"`
	Data     map[string]any    `json:"data"`
	// RequestID is made by the screen for each request and echoed in the result, so "continue" resends only the request that the result belongs to.
	RequestID string `json:"request_id"`
	DryRun    bool   `json:"dry_run,omitempty"`
	Selection *struct {
		Mode   string            `json:"mode"`
		IDs    []json.RawMessage `json:"ids"`
		Query  map[string]any    `json:"query"`
		Except []json.RawMessage `json:"except"`
		// ExpectedMax is how many rows the screen believes it selected (the total it showed less the excluded rows).
		ExpectedMax *int `json:"expected_max"`
	} `json:"selection"`
}

func readBulkBody(r *web.Request) (bulkBody, error) {
	var b bulkBody
	err := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes)).Decode(&b)
	return b, err
}

// rawBulkID reads an id that is a JSON string or number.
func rawBulkID(m json.RawMessage) string {
	s := strings.TrimSpace(string(m))
	if strings.HasPrefix(s, `"`) {
		var v string
		if json.Unmarshal(m, &v) != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	if s == "null" || strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") || s == "true" || s == "false" {
		return ""
	}
	return s
}

func bulkKeyString(key any) string { return strings.ToLower(fmt.Sprint(sqlKey(key))) }

// bulkJSONKey is a key as the screen gets it: a number or a string.
func bulkJSONKey(key any) any {
	if n, ok := key.(int64); ok {
		return n
	}
	return fmt.Sprint(key)
}

// bulkEntry is one selected record while a bulk run goes on.
type bulkEntry struct {
	key       any    // nil for an id that is not a key of the Resource
	raw       string // what the body said
	hideLabel bool
	trashed   bool // soft deleted already (read only when the run asked for trashed rows)
	rec       map[string]any
	status    BulkStatus // empty while the record has not been decided
	reason    string
	code      string
}

func (e *bulkEntry) pending() bool { return e.status == "" }

func (e *bulkEntry) set(status BulkStatus, code, reason string) {
	e.status, e.code, e.reason = status, code, reason
}

func (e *bulkEntry) id() any {
	if e.key != nil {
		return bulkJSONKey(e.key)
	}
	return e.raw
}

func (res *Resource) bulkLabel(e *bulkEntry) string {
	if e.hideLabel {
		return ""
	}
	if e.rec != nil {
		for _, c := range res.Columns {
			if v, ok := e.rec[c.Name]; ok && v != nil {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
					if r := []rune(s); len(r) > 60 {
						s = string(r[:60]) + "…"
					}
					return s
				}
				break
			}
		}
	}
	return "#" + fmt.Sprint(e.id())
}

func bulkLimitResponse(t translator, limit int) *web.Response {
	msg := t.T("bulkLimit", "limit", limit)
	return web.JSON(map[string]any{"errors": map[string]string{"_form": msg}, "code": "bulk_limit", "limit": limit}).WithStatus(http.StatusUnprocessableEntity)
}

// bulkEntries turns the body into the records to work on, in the order
// selected: the picked ids, or the ids that the list's own query matches, less
// except. An id that is not a key of the Resource stays in as a record that
// will be skipped. More than the limit is a 422.
func (p *Panel) bulkEntries(r *web.Request, res *Resource, action *Action, b bulkBody) ([]*bulkEntry, *web.Response) {
	mode := "ids"
	rawIDs := b.IDs
	var rawExcept []json.RawMessage
	var query map[string]any
	if sel := b.Selection; sel != nil {
		if sel.Mode != "" {
			mode = sel.Mode
		}
		rawExcept, query = sel.Except, sel.Query
		if len(sel.IDs) > 0 {
			rawIDs = sel.IDs
		}
	}
	limit := p.bulkLimit(res, action)

	except := make(map[string]bool, len(rawExcept))
	for _, m := range rawExcept {
		if s := rawBulkID(m); s != "" {
			if key, ok := res.routeKey(s); ok {
				except[bulkKeyString(key)] = true
			}
			except[strings.ToLower(s)] = true
		}
	}

	var entries []*bulkEntry
	seen := map[string]bool{}
	add := func(key any, raw string) {
		id := strings.ToLower(raw)
		if key != nil {
			id = bulkKeyString(key)
		}
		if seen[id] || except[id] {
			return
		}
		seen[id] = true
		entries = append(entries, &bulkEntry{key: key, raw: raw})
	}

	switch mode {
	case "ids":
		// Repeats do not count against the limit; only a body far beyond it is refused before it is read.
		if len(rawIDs) > 10*limit+len(rawExcept) {
			return nil, bulkLimitResponse(p.tr(r), limit)
		}
		for _, m := range rawIDs {
			s := rawBulkID(m)
			if s == "" {
				continue
			}
			key, ok := res.routeKey(s)
			if !ok {
				key = nil
			}
			add(key, s)
		}
	case "all":
		if !res.Policy.AllowsView(r) {
			return nil, web.Abort(http.StatusForbidden)
		}
		if len(rawExcept) > limit {
			return nil, bulkLimitResponse(p.tr(r), limit)
		}
		q := url.Values{}
		for k, v := range query {
			switch x := v.(type) {
			case string:
				q.Set(k, x)
			case float64:
				q.Set(k, strconv.FormatFloat(x, 'f', -1, 64))
			case bool:
				q.Set(k, strconv.FormatBool(x))
			}
		}
		keys, err := p.matchingKeys(r, res, q, limit+len(rawExcept)+1)
		if err != nil {
			return nil, web.Fail(err)
		}
		for _, key := range keys {
			add(key, "")
		}
	default:
		return nil, nil
	}
	if len(entries) > limit {
		return nil, bulkLimitResponse(p.tr(r), limit)
	}
	if sel := b.Selection; mode == "all" && sel != nil && sel.ExpectedMax != nil && len(entries) > *sel.ExpectedMax {
		return nil, web.JSON(map[string]any{
			"errors": map[string]string{"_form": p.tr(r).T("bulkListChanged")},
			"code":   "list_changed",
		}).WithStatus(http.StatusConflict)
	}
	return entries, nil
}

// matchingKeys reads the keys of the rows that the list shows for q, with the
// list's own filters (listFilter): the tenant, the soft delete rule, the
// filters, the tab and the search. Whatever else q holds is not read.
func (p *Panel) matchingKeys(r *web.Request, res *Resource, q url.Values, max int) ([]any, error) {
	joins, joinMap := res.relationJoins()
	var joinSQL string
	var joinArgs []any
	if strings.TrimSpace(q.Get("search")) != "" {
		joinSQL, joinArgs = p.joinSQLFor(r, res, joins)
	}
	lf := p.buildListFilter(r, res, q, joinMap, joinArgs)
	args := append(append([]any{}, lf.args...), max)
	sqlStr, args := p.Dialect.RewriteSQLWithArgs(
		fmt.Sprintf(`SELECT base."id" FROM "%s" AS base%s WHERE %s ORDER BY base."id" LIMIT $%d`, res.Table, joinSQL, strings.Join(lf.whereParts, " AND "), lf.argIdx),
		args...,
	)
	qctx, cancel := p.queryCtx(r)
	defer cancel()
	rows, err := db.From(r).QueryContext(qctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []any
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		if key, ok := res.routeKey(fmt.Sprint(v)); ok {
			keys = append(keys, key)
		}
	}
	return keys, rows.Err()
}

// loadBulkRecords reads the selected rows again, bulkChunk at a time, under the
// tenant (and without soft deleted rows unless includeTrashed). full reads what
// the list shows plus what a ModelPolicy needs; otherwise only the key. A row
// that is not there is skipped as not found, whatever the reason (another
// tenant, deleted, never existed), so the answer says nothing about it.
func (p *Panel) loadBulkRecords(r *web.Request, res *Resource, entries []*bulkEntry, includeTrashed, full bool) error {
	cols, joinSQL := []string{`base."id"`}, ""
	var joinArgs []any
	if full {
		joins, _ := res.relationJoins()
		cols = res.selectColumnsForPolicy(joins)
		joinSQL, joinArgs = p.joinSQLFor(r, res, joins)
	}
	if full && isAPI(r) {
		var err error
		cols, err = p.apiSelectColumns(r, res, cols)
		if err != nil {
			return err
		}
	}
	reads := res.SoftDeletes && includeTrashed
	if reads {
		cols = append(cols, `base."deleted_at" AS "`+policyAlias+`Trashed"`)
	}
	var live []*bulkEntry
	for _, e := range entries {
		if e.key == nil {
			e.set(BulkSkipped, "not_found", reasonNotFound)
		} else {
			live = append(live, e)
		}
	}
	for start := 0; start < len(live); start += bulkChunk {
		chunk := live[start:min(start+bulkChunk, len(live))]
		ph := make([]string, len(chunk))
		args := append([]any{}, joinArgs...)
		for i, e := range chunk {
			ph[i] = fmt.Sprintf("$%d", len(joinArgs)+i+1)
			args = append(args, sqlKey(e.key))
		}
		whereParts := []string{fmt.Sprintf(`base."id" IN (%s)`, strings.Join(ph, ", "))}
		if res.SoftDeletes && !includeTrashed {
			whereParts = append(whereParts, `base."deleted_at" IS NULL`)
		}
		whereParts, args, _ = p.appendReadWhere(r, res, "base", whereParts, args, len(args)+1)
		q, qArgs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(`SELECT %s FROM "%s" AS base%s WHERE %s`, strings.Join(cols, ", "), res.Table, joinSQL, strings.Join(whereParts, " AND ")),
			args...,
		)
		qctx, cancel := p.queryCtx(r)
		rows, err := queryRowsAsMaps(qctx, db.From(r), q, qArgs...)
		cancel()
		if err != nil {
			return err
		}
		byKey := make(map[string]map[string]any, len(rows))
		for _, row := range rows {
			byKey[strings.ToLower(fmt.Sprint(row["id"]))] = row
		}
		for _, e := range chunk {
			if e.rec = byKey[bulkKeyString(e.key)]; e.rec == nil {
				e.set(BulkSkipped, "not_found", reasonNotFound)
			} else if reads {
				e.trashed = e.rec[policyAlias+"Trashed"] != nil
				delete(e.rec, policyAlias+"Trashed")
			}
		}
	}
	return nil
}

// bulkRun is one bulk delete or bulk action while it goes on.
type bulkRun struct {
	p       *Panel
	r       *web.Request
	res     *Resource
	label   string
	kind    string // delete or action
	entries []*bulkEntry
	// allOrNothing: one refused row stops the whole run.
	allOrNothing bool
	blocked      bool
	requestID    string
}

// refuse asks allow about every row that is still pending. A row that the
// policy hides (DenyAsNotFound) is skipped as not found; any other refusal
// takes the reason that the ability gave with auth.Deny, or the default.
func (b *bulkRun) refuse(allow func(*web.Request, map[string]any) bool) {
	for _, e := range b.entries {
		if !e.pending() || e.rec == nil || allow == nil {
			continue
		}
		delete(e.rec, policyDeny)
		delete(e.rec, policyDenyMsg)
		if allow(b.r, e.rec) {
			continue
		}
		if status, _ := e.rec[policyDeny].(int); status == http.StatusNotFound {
			e.set(BulkSkipped, "not_found", reasonNotFound)
		} else if msg, _ := e.rec[policyDenyMsg].(string); msg != "" {
			e.set(BulkRejected, "", msg)
		} else {
			e.set(BulkRejected, "forbidden", reasonForbidden)
		}
	}
}

// hideUnviewableLabels keeps UI execution permissions independent of viewing.
func (b *bulkRun) hideUnviewableLabels() {
	for _, e := range b.entries {
		if e.rec != nil {
			e.hideLabel = !b.res.Policy.AllowsViewRecord(b.r, e.rec)
		}
	}
}

// refuseWith is refuse for a check that only says yes or no (Authorize).
func (b *bulkRun) refuseWith(allow func(*web.Request, map[string]any) bool) {
	for _, e := range b.entries {
		if e.pending() && e.rec != nil && !allow(b.r, e.rec) {
			e.set(BulkRejected, "forbidden", reasonForbidden)
		}
	}
}

// skipTrashed skips the rows that are soft deleted already. It runs after the
// policy, so a refusal on such a row still counts.
func (b *bulkRun) skipTrashed() {
	for _, e := range b.entries {
		if e.pending() && e.trashed {
			e.set(BulkSkipped, "already_deleted", reasonDeleted)
		}
	}
}

// stopIfRefused ends an all-or-nothing run that has a refused row: the rows
// that were fine are skipped, with the reason.
func (b *bulkRun) stopIfRefused() bool {
	if !b.allOrNothing {
		return false
	}
	for _, e := range b.entries {
		if e.status == BulkRejected {
			b.blocked = true
		}
	}
	if b.blocked {
		for _, e := range b.entries {
			if e.pending() {
				e.set(BulkSkipped, "blocked", reasonBlocked)
			}
		}
	}
	return b.blocked
}

func (b *bulkRun) pendingKeys() []any {
	var keys []any
	for _, e := range b.entries {
		if e.pending() && e.key != nil {
			keys = append(keys, e.key)
		}
	}
	return keys
}

func (b *bulkRun) markPendingDone() {
	for _, e := range b.entries {
		if e.pending() {
			e.set(BulkDone, "", "")
		}
	}
}

func (b *bulkRun) counts() (done, rejected, failed, skipped int) {
	for _, e := range b.entries {
		switch e.status {
		case BulkDone:
			done++
		case BulkRejected:
			rejected++
		case BulkFailed:
			failed++
		case BulkSkipped:
			skipped++
		}
	}
	return
}

// Result is what the run did.
func (b *bulkRun) result() BulkResult {
	out := BulkResult{Records: make([]BulkRecord, len(b.entries))}
	for i, e := range b.entries {
		label := ""
		if e.code != "not_found" {
			label = b.res.bulkLabel(e)
		}
		out.Records[i] = BulkRecord{ID: e.id(), Label: label, Status: e.status, Reason: e.reasonIn(b.p.tr(b.r)), Code: e.code}
	}
	return out
}

// labelIn is the name of the run in t's language: the label of the action, or "Delete".
func (b *bulkRun) labelIn(t translator) string {
	if b.kind == "delete" {
		return t.T("bulkDelete")
	}
	return t.L(b.label)
}

// summary counts each kind of row, in the language of the request.
func (b *bulkRun) summary() string { return b.summaryIn(b.p.tr(b.r)) }

// summaryIn is summary in the language of t; the activity log uses English.
func (b *bulkRun) summaryIn(t translator) string {
	done, rejected, failed, skipped := b.counts()
	label := b.labelIn(t)
	if b.blocked {
		return t.T("bulkNothingChanged", "label", label, "rejected", rejected, "skipped", skipped)
	}
	parts := []string{t.T("bulkDoneCount", "count", done)}
	if rejected > 0 {
		parts = append(parts, t.T("bulkRefused", "count", rejected))
	}
	if failed > 0 {
		parts = append(parts, t.T("bulkFailedCount", "count", failed))
	}
	if skipped > 0 {
		parts = append(parts, t.T("bulkSkippedCount", "count", skipped))
	}
	return t.T("bulkSummary", "label", label, "parts", strings.Join(parts, t.T("listSeparator")))
}

// builtinReasons are the codes whose default reason Asaka writes; a reason that
// the app wrote (Reject, an ability's Deny message) stays as it is.
var builtinReasons = map[string]struct{ key, english string }{
	"not_found":       {"reasonNotFound", reasonNotFound},
	"forbidden":       {"reasonForbidden", reasonForbidden},
	"blocked":         {"reasonBlocked", reasonBlocked},
	"stopped":         {"reasonStopped", reasonStopped},
	"failed":          {"reasonFailed", reasonFailed},
	"refused":         {"reasonRefused", reasonRefused},
	"cancelled":       {"reasonCancelled", reasonCancelled},
	"already_deleted": {"reasonDeleted", reasonDeleted},
}

// reasonIn is the reason of e in t's language, with its code unchanged.
func (e *bulkEntry) reasonIn(t translator) string {
	if d, ok := builtinReasons[e.code]; ok && e.reason == d.english {
		return t.T(d.key)
	}
	return e.reason
}

// finish tells the user what happened: a notification and the flash message
// (msg, or a summary that counts each kind when the run was not all done), and
// the result for the banner of the list. A mixed result is never "done".
func (b *bulkRun) finish(msg string) *web.Response {
	done, rejected, failed, skipped := b.counts()
	if isAPI(b.r) {
		return web.JSON(map[string]any{"request_id": b.requestID, "action": b.labelIn(b.p.tr(b.r)), "kind": b.kind, "total": len(b.entries), "done": done, "rejected": rejected, "failed": failed, "skipped": skipped, "blocked": b.blocked, "all_or_nothing": b.allOrNothing, "entries": b.result().Records, "more": 0, "details": true})
	}
	clean := rejected == 0 && failed == 0 && !b.blocked
	if msg == "" || !clean {
		msg = b.summary()
	}
	n := Notify(msg)
	switch {
	case failed > 0:
		n = n.Danger()
	case !clean || (done == 0 && skipped > 0):
		n = n.Warning()
	default:
		n = n.Success()
	}
	n.Send(b.r)
	// The list's flash is a success message; a mixed result is in the banner instead.
	if clean {
		b.r.Session().Flash("flash", msg)
	}
	b.p.flashBulkResult(b)
	// The result itself is in the session; the count lets a client that keeps no session see that nothing ran.
	return web.Redirect(fmt.Sprintf("%s/%s", b.p.Prefix, b.res.Slug)).WithHeader("X-Asaka-Done", strconv.Itoa(done))
}

// bulkStored is what the next list page needs to show the rows of a result.
// The session cookie is far too small for a hundred rows, so the session
// carries the counts and a token, and the rows are in the application's cache
// (CACHE_STORE) for bulkResultTTL. Ids are strings, so a number never passes
// through a float.
type bulkStored struct {
	Session string            `json:"session"`
	IntKey  bool              `json:"int_key"`
	Listed  []bulkStoredEntry `json:"listed"`
	More    int               `json:"more"`
	Refused []string          `json:"refused"`
}

type bulkStoredEntry struct {
	ID     string     `json:"id"`
	Label  string     `json:"label"`
	Status BulkStatus `json:"status"`
	Reason string     `json:"reason"`
	Code   string     `json:"code"`
}

const bulkResultKey = "bulk_result"

func bulkCacheKey(token string) string { return "asaka:bulk:" + token }

// bulkPut stores v in the cache and returns its token, or "" when the cache
// cannot keep it (the discard store, a failure): the banner then has the counts only.
func bulkPut(r *web.Request, v *bulkStored) (token string) {
	defer func() {
		if recover() != nil {
			token = ""
		}
	}()
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	token = hex.EncodeToString(buf)
	// The request may have ended (a cancelled WithEach run); the result is still kept.
	if err := cache.Put(context.WithoutCancel(r), bulkCacheKey(token), v, bulkResultTTL); err != nil {
		slog.WarnContext(r, "asaka: the result of a bulk run could not be kept in the cache", "error", err)
		return ""
	}
	return token
}

func bulkGet(r *web.Request, token string) (v bulkStored, ok bool) {
	if token == "" {
		return v, false
	}
	defer func() {
		if recover() != nil {
			v, ok = bulkStored{}, false
		}
	}()
	got, found, err := cache.Get[bulkStored](r, bulkCacheKey(token))
	if err != nil || !found || got.Session != r.Session().ID() {
		return v, false
	}
	return got, true
}

func (p *Panel) flashBulkResult(b *bulkRun) {
	done, rejected, failed, skipped := b.counts()
	stored := &bulkStored{Session: b.r.Session().ID(), IntKey: b.res.Model == nil || b.res.Model.integerKey()}
	var refused []string
	for _, e := range b.entries {
		switch e.status {
		case BulkRejected, BulkFailed:
			if len(stored.Listed) < bulkListed {
				stored.Listed = append(stored.Listed, bulkStoredEntry{ID: fmt.Sprint(e.id()), Label: b.res.bulkLabel(e), Status: e.status, Reason: e.reasonIn(b.p.tr(b.r)), Code: e.code})
			} else {
				stored.More++
			}
		}
		if b.blocked && e.status == BulkRejected {
			refused = append(refused, fmt.Sprint(e.id()))
		}
	}
	// Only a whole list lets the run through again; a part of it would be refused once more.
	if len(refused) <= bulkRefusedMax {
		stored.Refused = refused
	}
	b.r.Session().Flash(bulkResultKey, map[string]any{
		"token": bulkPut(b.r, stored), "request_id": b.requestID, "action": b.labelIn(b.p.tr(b.r)), "kind": b.kind, "total": len(b.entries),
		"done": done, "rejected": rejected, "failed": failed, "skipped": skipped,
		"blocked": b.blocked, "all_or_nothing": b.allOrNothing,
	})
}

// bulkResultProp is the result that the last bulk run flashed, for the banner
// of the list, or nil.
func (p *Panel) bulkResultProp(r *web.Request) any {
	if r == nil || r.Session() == nil {
		return nil
	}
	flashed, _ := r.Session().Get(bulkResultKey).(map[string]any)
	if len(flashed) == 0 {
		return nil
	}
	out := make(map[string]any, len(flashed)+4)
	for k, v := range flashed {
		out[k] = v
	}
	token, _ := flashed["token"].(string)
	delete(out, "token")
	entries := []BulkRecord{}
	out["entries"] = entries
	out["more"] = 0
	out["details"] = false
	if stored, ok := bulkGet(r, token); ok {
		id := func(s string) any {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && stored.IntKey {
				return n
			}
			return s
		}
		for _, e := range stored.Listed {
			entries = append(entries, BulkRecord{ID: id(e.ID), Label: e.Label, Status: e.Status, Reason: e.Reason, Code: e.Code})
		}
		out["entries"] = entries
		out["more"] = stored.More
		out["details"] = true
		if len(stored.Refused) > 0 {
			refused := make([]any, len(stored.Refused))
			for i, s := range stored.Refused {
				refused[i] = id(s)
			}
			out["refused_ids"] = refused
		}
	}
	return out
}

// handleBulkDelete deletes the selected rows. A refused row stops the whole
// delete and is reported with its reason; the user can send the same
// selection again with that row in "except".
func (p *Panel) handleBulkDelete(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsDelete(r) {
		return web.Abort(http.StatusForbidden)
	}
	body, err := readBulkBody(r)
	if err != nil {
		return p.redirectToIndex(res)
	}
	entries, resp := p.bulkEntries(r, res, nil, body)
	if resp != nil {
		return resp
	}
	if len(entries) == 0 {
		return p.redirectToIndex(res)
	}

	run := &bulkRun{p: p, r: r, res: res, label: "Delete", kind: "delete", entries: entries, allOrNothing: true, requestID: body.RequestID}
	// The rows are always read first (500 at a time): what is missing or deleted already is skipped, never counted as done.
	perRecord := res.Policy.CanDeleteRecord != nil || res.Policy.CanViewRecord != nil
	if err := p.loadBulkRecords(r, res, entries, res.SoftDeletes, perRecord); err != nil {
		return web.Fail(err)
	}
	run.hideUnviewableLabels()
	run.refuse(res.Policy.AllowsDeleteRecord)
	if run.stopIfRefused() {
		return run.finish("")
	}
	run.skipTrashed()
	keys := run.pendingKeys()
	if len(keys) == 0 {
		return run.finish("")
	}

	if res.Hooks.BeforeDelete != nil {
		for _, key := range keys {
			if err := res.Hooks.BeforeDelete(r, hookID(key)); err != nil {
				return web.Fail(err)
			}
		}
	}
	summary := func(n int) string { return fmt.Sprintf("Bulk deleted %d %s(s)", n, res.SingularLabel) }
	err = p.deleteRoleUsers(r, res, keys, !res.SoftDeletes, func(ctx context.Context) error {
		tr := r.WithContext(ctx)
		defer p.tenantChoice.Delete(tr)
		if res.Model != nil {
			p.primeActivity(tr)
			scope := p.modelScope(tr, res)
			for start := 0; start < len(keys); start += bulkChunk {
				if _, err := res.Model.bulkDelete(ctx, keys[start:min(start+bulkChunk, len(keys))], scope, res.SoftDeletes, nil); err != nil {
					return err
				}
			}
		} else if err := p.deleteRows(tr, res, keys); err != nil {
			return err
		}
		p.recordActivityKey(ctx, res.Slug, nil, "bulk_deleted", summary(len(keys)), nil)
		return nil
	})
	if err != nil {
		var last *lastSuperAdminUser
		if errors.As(err, &last) {
			for _, e := range entries {
				if e.pending() && fmt.Sprint(e.id()) == fmt.Sprint(last.key) {
					e.set(BulkRejected, "", p.tr(r).T(errLastSuperAdmin.Error()))
				}
			}
			run.stopIfRefused()
			return run.finish("")
		}
		return web.Fail(err)
	}

	run.markPendingDone()
	if res.Hooks.AfterDelete != nil {
		for _, key := range keys {
			_ = res.Hooks.AfterDelete(r, hookID(key))
		}
	}
	return run.finish(p.tr(r).T("flashBulkDeleted", "count", len(keys), "label", p.tr(r).L(res.SingularLabel)))
}

// deleteRows deletes (or soft deletes) the rows of a Resource without a Model,
// bulkChunk at a time in one transaction.
func (p *Panel) deleteRows(r *web.Request, res *Resource, keys []any) error {
	now := time.Now()
	return db.Transaction(r, func(ctx context.Context) error {
		for start := 0; start < len(keys); start += bulkChunk {
			chunk := keys[start:min(start+bulkChunk, len(keys))]
			ph := make([]string, len(chunk))
			args := make([]any, len(chunk))
			for i, key := range chunk {
				ph[i] = fmt.Sprintf("$%d", i+1)
				args[i] = sqlKey(key)
			}
			whereParts := []string{fmt.Sprintf(`"id" IN (%s)`, strings.Join(ph, ", "))}
			whereParts, args, _ = p.appendReadWhere(r, res, "", whereParts, args, len(args)+1)
			var sqlStr string
			if res.SoftDeletes {
				args = append(args, now)
				sqlStr = fmt.Sprintf(`UPDATE %s SET "deleted_at" = $%d, "updated_at" = $%d WHERE %s AND "deleted_at" IS NULL`, quoteIdent(res.Table), len(args), len(args), strings.Join(whereParts, " AND "))
			} else {
				sqlStr = fmt.Sprintf(`DELETE FROM %s WHERE %s`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
			}
			sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
			if _, err := db.From(ctx).ExecContext(ctx, sqlStr, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

// runEach calls a WithEach function for one record and turns what it returns
// into a status. A panic is a failure.
func (p *Panel) runEach(r *web.Request, res *Resource, action *Action, e *bulkEntry, data map[string]any, body bulkBody) error {
	var err error
	func() {
		defer func() {
			if v := recover(); v != nil {
				err = fmt.Errorf("panic: %v", v)
			}
		}()
		if isAPI(r) && body.Versions != nil {
			err = db.Transaction(r, func(ctx context.Context) error {
				tr := r.WithContext(ctx)
				defer p.tenantChoice.Delete(tr)
				// Recheck the version and policy inside the row's savepoint.
				_, response := p.prepareBulkAction(tr, res, action, []*bulkEntry{e}, body)
				if response != nil {
					return response.Cause()
				}
				if !e.pending() {
					return nil
				}
				return action.Each(tr, e.rec, data)
			})
		} else {
			err = action.Each(r, e.rec, data)
		}
	}()
	if isAPI(r) && body.Versions != nil && bulkTxBroken(err) {
		return err
	}
	if err == nil && !e.pending() {
		return nil
	}
	var rej *RejectError
	switch {
	case err == nil:
		e.set(BulkDone, "", "")
	case errors.As(err, &rej):
		if strings.TrimSpace(rej.Reason) == "" {
			e.set(BulkRejected, "refused", reasonRefused)
		} else {
			e.set(BulkRejected, "", rej.Reason)
		}
	default:
		slog.ErrorContext(r, "asaka: a bulk action failed for a record", "resource", res.Slug, "action", action.Name, "id", e.id(), "error", err)
		e.set(BulkFailed, "failed", reasonFailed)
	}
	return nil
}

// prepareBulkAction reads and authorizes rows and checks API versions before
// execution or an MCP confirmation preview. It never runs an action.
func (p *Panel) prepareBulkAction(r *web.Request, res *Resource, action *Action, entries []*bulkEntry, body bulkBody) (*bulkRun, *web.Response) {
	run := &bulkRun{p: p, r: r, res: res, label: action.Label, kind: "action", entries: entries, allOrNothing: action.Each == nil, requestID: body.RequestID}
	_, _, scoped := p.tenantScope(r, res)
	perRecord := res.Policy.CanViewRecord != nil || isAPI(r) || res.Policy.CanUpdateRecord != nil || action.Authorize != nil || action.Each != nil || action.Visible != nil || action.Disabled != nil
	if perRecord || scoped || p.readScopeOf(r, res) != nil {
		if err := p.loadBulkRecords(r, res, entries, false, perRecord); err != nil {
			return run, web.Fail(err)
		}
		// Running an action changes the records, so the user needs the update of each one.
		run.hideUnviewableLabels()
		for _, e := range entries {
			if isAPI(r) && e.rec != nil && e.hideLabel {
				e.set(BulkSkipped, "not_found", reasonNotFound)
				e.rec = nil
			}
		}
		run.refuse(res.Policy.AllowsUpdateRecord)
		for _, e := range entries {
			if e.rec != nil {
				res.stripPolicyColumns(e.rec)
			}
		}
		if action.Authorize != nil {
			run.refuseWith(action.Authorize)
		}
		// The screen hides or disables the button for such a record; a hand-made request must not run it either.
		{
			run.refuseWith(func(r *web.Request, rec map[string]any) bool {
				return (!isAPI(r) || res.Policy.AllowsUpdate(r) && res.Policy.AllowsView(r)) && (action.Visible == nil || action.Visible(rec)) && (action.Disabled == nil || !action.Disabled(rec))
			})
		}
	} else {
		for _, e := range entries {
			if e.key == nil {
				e.set(BulkSkipped, "not_found", reasonNotFound)
			}
		}
	}
	if isAPI(r) && body.Versions != nil {
		for _, e := range entries {
			if e.pending() && e.rec != nil && body.Versions[fmt.Sprint(e.id())] != apiRecord(r, res, e.rec)["_version"] {
				e.set(BulkRejected, "stale", "This record changed. Read it again and reconsider before running the action.")
			}
		}
	}
	if run.stopIfRefused() {
		return run, run.finish("")
	}

	return run, nil
}

// runBulkAction runs a row or bulk action on the selected rows.
func (p *Panel) runBulkAction(r *web.Request, res *Resource, action *Action, entries []*bulkEntry, body bulkBody, formData map[string]any) *web.Response {
	if !isAPI(r) || body.Versions == nil {
		return p.runBulkActionNow(r, res, action, entries, body, formData)
	}
	tc := p.tenantCondOf(r, res)
	// Lock base rows before the API-shaped reread (which can contain outer joins).
	keys := make([]any, 0, len(entries))
	for _, e := range entries {
		if e.key != nil {
			keys = append(keys, e.key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
	var response *web.Response
	err := db.Transaction(r, func(ctx context.Context) error {
		tr := r.WithContext(ctx)
		defer p.tenantChoice.Delete(tr)
		for _, key := range keys {
			if _, err := p.readRecordRow(tr, tc, res, key, true); err != nil {
				return err
			}
		}
		// Each/Run receive the transaction through the same framework request.
		response = p.runBulkActionNow(tr, res, action, entries, body, formData)
		return response.Cause()
	})
	if err != nil {
		if bulkTxBroken(err) {
			slog.ErrorContext(r, "asaka: versioned action transaction failed", "error", err)
			return web.JSON(map[string]any{"message": "Action transaction failed due to a deadlock, serialization conflict, or lock timeout. Read the records again before retrying."}).WithStatus(500)
		}
		return web.Fail(err)
	}
	if state, _ := r.Value(apiRequestKey{}).(*apiRequestState); state != nil && state.dispatchErr != nil {
		return web.Fail(state.dispatchErr)
	}
	return response
}

func (p *Panel) runBulkActionNow(r *web.Request, res *Resource, action *Action, entries []*bulkEntry, body bulkBody, formData map[string]any) *web.Response {
	run, response := p.prepareBulkAction(r, res, action, entries, body)
	if response != nil {
		return response
	}
	if action.queued && len(run.pendingKeys()) > 0 {
		return p.queueAction(run, action, formData)
	}
	var msg, logMsg string
	if action.Each != nil {
		stopped := false
		for _, e := range entries {
			if !e.pending() {
				continue
			}
			if r.Err() != nil {
				// The request ended (the browser left, a deadline): what is left is not run.
				e.set(BulkSkipped, "cancelled", reasonCancelled)
				continue
			}
			if stopped {
				e.set(BulkSkipped, "stopped", reasonStopped)
				continue
			}
			if err := p.runEach(r, res, action, e, formData, body); err != nil {
				return web.Fail(err)
			}
			if e.status == BulkFailed && action.stopOnFailure {
				stopped = true
			}
		}
	} else if keys := run.pendingKeys(); len(keys) > 0 {
		var ids []int64
		if action.RunKeys == nil && action.RunWithFormKeys == nil {
			ids = make([]int64, 0, len(keys))
			for _, key := range keys {
				n, ok := key.(int64)
				if !ok {
					if isAPI(r) {
						return apiErrorResponse(422)
					}
					return p.redirectToIndex(res)
				}
				ids = append(ids, n)
			}
		}
		var err error
		callAction := func(ctx context.Context) (string, error) {
			switch {
			case action.RunWithFormKeys != nil:
				return action.RunWithFormKeys(ctx, keys, formData)
			case action.RunKeys != nil:
				return action.RunKeys(ctx, keys)
			case action.RunWithForm != nil:
				return action.RunWithForm(ctx, ids, formData)
			default:
				return action.Run(ctx, ids)
			}
		}
		invoke := func(ctx context.Context) error {
			tr := r.WithContext(ctx)
			defer p.tenantChoice.Delete(tr)
			var callErr error
			msg, callErr = callAction(tr)
			return callErr
		}
		if isAPI(r) && body.Versions != nil {
			err = db.Transaction(r, invoke)
		} else {
			msg, err = callAction(r)
		}
		if isAPI(r) && body.Versions != nil && bulkTxBroken(err) {
			return web.Fail(err)
		}
		if err != nil {
			if response := actionInputResponse(err); response != nil {
				return response
			}
			if isAPI(r) {
				slog.ErrorContext(r, "asaka: a bulk action failed", "resource", res.Slug, "action", action.Name, "error", err)
				for _, e := range entries {
					if e.pending() {
						e.set(BulkFailed, "failed", reasonFailed)
					}
				}
				return run.finish("")
			}
			return web.Fail(err)
		}
		if strings.TrimSpace(msg) == "" {
			logMsg = fmt.Sprintf("Executed %s on %d %s(s).", action.Label, len(keys), res.SingularLabel)
			msg = p.tr(r).T("flashBulkExecuted", "action", p.tr(r).L(action.Label), "count", len(keys), "label", p.tr(r).L(res.SingularLabel))
		}
		run.markPendingDone()
	}

	var recKey any
	if len(entries) == 1 {
		recKey = entries[0].key
	}
	if logMsg == "" {
		logMsg = msg
	}
	if action.Each != nil || msg == "" {
		msg = run.summary()
		logMsg = run.summaryIn(translator{})
	}
	if done, _, _, _ := run.counts(); done > 0 {
		p.recordActivityKey(r, res.Slug, recKey, "action:"+action.Name, logMsg, nil)
	}
	if action.Each != nil {
		msg = ""
	}
	return run.finish(msg)
}

// bulkTxBroken reports an error after which the surrounding transaction cannot be trusted:
// a deadlock or lock timeout, or a savepoint that could not be rolled back (MySQL drops
// every savepoint when it aborts a transaction, even if the action hid the deadlock).
func bulkTxBroken(err error) bool {
	if f := db.FailureOf(err); f == db.Deadlock || f == db.LockTimeout {
		return true
	}
	var joined interface{ Unwrap() []error }
	return errors.As(err, &joined) && len(joined.Unwrap()) > 1
}

package asaka

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"
)

// WithQueue runs an Each action in the application's queue. It requires Package.
func (a Action) WithQueue() Action { a.queued = true; return a }

func (p *Panel) hasQueuedAPIActions() bool {
	return p.hasQueuedActionsMatching(true)
}

func (p *Panel) hasQueuedActions() bool { return p.hasQueuedActionsMatching(false) }

func (p *Panel) hasQueuedActionsMatching(apiOnly bool) bool {
	for _, res := range p.Resources {
		if res == nil || apiOnly && !res.API {
			continue
		}
		for _, group := range [][]Action{res.RowActions, res.BulkActions, res.HeaderActions} {
			for _, a := range group {
				if a.queued && (!apiOnly || a.API) {
					return true
				}
			}
		}
	}
	return false
}
func (p *Panel) queuedActionError() error {
	check := func(a Action, header bool) error {
		if a.queued && (header || a.Each == nil || a.resume != nil || a.replicate) {
			return fmt.Errorf("asaka: WithQueue action %q requires Each on a row or bulk action; header, ResumeAction and replicate actions cannot be queued", a.Name)
		}
		return nil
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for i, group := range [][]Action{res.RowActions, res.BulkActions, res.HeaderActions} {
			for _, a := range group {
				if err := check(a, i == 2); err != nil {
					return err
				}
			}
		}
	}
	for _, page := range p.Pages {
		if page != nil {
			for _, a := range page.HeaderActions {
				if err := check(a, true); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func actionRunsDDL(d Dialect) []string {
	q, _ := d.RewriteSQLWithArgs(`CREATE TABLE IF NOT EXISTS "asaka_action_runs" (
 "id" VARCHAR(32) PRIMARY KEY, "panel" VARCHAR(191) NOT NULL, "resource" VARCHAR(191) NOT NULL,
 "action" VARCHAR(191) NOT NULL, "owner" TEXT NOT NULL, "recipient" TEXT NOT NULL, "tenant" TEXT NULL, "tenant_kind" VARCHAR(16) NOT NULL,
 "locale" VARCHAR(32) NOT NULL, "status" VARCHAR(16) NOT NULL,
 "total" INTEGER NOT NULL, "done" INTEGER NOT NULL DEFAULT 0, "rejected" INTEGER NOT NULL DEFAULT 0,
 "failed" INTEGER NOT NULL DEFAULT 0, "skipped" INTEGER NOT NULL DEFAULT 0,
 "entries" TEXT NOT NULL, "form_data" TEXT NOT NULL, "cancel_requested" BOOLEAN NOT NULL DEFAULT FALSE,
 "created_at" TIMESTAMPTZ NOT NULL, "started_at" TIMESTAMPTZ NULL, "finished_at" TIMESTAMPTZ NULL)`)
	// MySQL TEXT holds only 64 KiB; selected keys may fill the bulk limit.
	if d.Normalized() == DialectMySQL {
		q = strings.ReplaceAll(q, " TEXT", " LONGTEXT")
	}
	return []string{q}
}

type actionRunEntries struct {
	FailureReason string         `json:"failure_reason,omitempty"`
	ActionLabel   string         `json:"action_label"`
	TenantColumn  string         `json:"tenant_column"`
	SkipTenant    bool           `json:"skip_tenant"`
	Pending       []actionRunKey `json:"pending"`
	Results       []BulkRecord   `json:"results"`
}
type actionRunKey struct {
	Key       string `json:"key"`
	HideLabel bool   `json:"hide_label,omitempty"`
}
type actionRun struct {
	ID              string         `json:"id"`
	Panel           string         `json:"-"`
	Resource        string         `json:"resource"`
	Action          string         `json:"action"`
	ActionLabel     string         `json:"action_label"`
	Owner           string         `json:"-"`
	Recipient       string         `json:"-"`
	Reason          string         `json:"reason,omitempty"`
	Tenant          sql.NullString `json:"-"`
	TenantKind      string         `json:"-"`
	Locale          string         `json:"-"`
	Status          string         `json:"status"`
	Total           int            `json:"total"`
	Done            int            `json:"done"`
	Rejected        int            `json:"rejected"`
	Failed          int            `json:"failed"`
	Skipped         int            `json:"skipped"`
	Entries         []BulkRecord   `json:"entries"`
	CreatedAt       any            `json:"created_at"`
	FinishedAt      any            `json:"finished_at"`
	CancelRequested bool           `json:"cancel_requested"`
	stored          actionRunEntries
	unreadable      bool
	data            map[string]any
}

var actionRunID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (p *Panel) queueAction(b *bulkRun, a *Action, data map[string]any) *web.Response {
	owner, _, hasTenant := p.jobViewer(b.r)
	if owner == "" && p.hasNotificationAccounts() {
		if isAPI(b.r) {
			return apiErrorResponse(http.StatusForbidden)
		}
		msg := p.tr(b.r).T("reasonForbidden")
		Notify(msg).Danger().Send(b.r)
		b.r.Session().Flash("flash", msg)
		return p.redirectToIndex(b.res)
	}
	v := actionRun{ID: randomHex(16), Panel: p.Prefix, Resource: b.res.Slug, Action: a.Name, Owner: owner, Recipient: p.notificationRecipient(b.r), Locale: p.localeOf(b.r), Status: "queued", Total: len(b.entries), data: data}
	if hasTenant {
		_, val, _ := p.tenantScope(b.r, nil)
		text, kind, err := encodeTenant(val)
		if err != nil {
			return web.Fail(err)
		}
		v.Tenant, v.TenantKind = sql.NullString{String: text, Valid: true}, kind
	}
	v.stored.ActionLabel = a.Label
	v.stored.TenantColumn, v.stored.SkipTenant = p.TenantColumn, b.res.SkipTenant
	v.stored.Results = []BulkRecord{}
	v.Done, v.Rejected, v.Failed, v.Skipped = b.counts()
	results := b.result().Records
	for i, e := range b.entries {
		if e.pending() {
			v.stored.Pending = append(v.stored.Pending, actionRunKey{Key: fmt.Sprint(e.id()), HideLabel: e.hideLabel})
		} else if len(v.stored.Results) < bulkListed {
			v.stored.Results = append(v.stored.Results, results[i])
		}
	}
	entries, err := json.Marshal(v.stored)
	if err != nil {
		return web.Fail(err)
	}
	form, err := json.Marshal(data)
	if err != nil {
		return web.Fail(err)
	}
	keys := make([]string, len(v.stored.Pending))
	for i, key := range v.stored.Pending {
		keys[i] = key.Key
	}
	sort.Strings(keys)
	fp := workFingerprint(v.Panel, v.Resource, v.Action, v.Owner, v.Tenant.String, v.TenantKind, keys)
	lockKey := "asaka:action-run:" + fp
	added, lockErr := addWorkLock(b.r, lockKey, 30*time.Second)
	if added {
		defer func() {
			if !db.InTransaction(b.r) {
				forgetWorkLock(b.r, lockKey)
			}
		}()
	}
	var existingID, existingStatus string
	check, checkArgs := p.Dialect.RewriteSQLWithArgs(`SELECT "id", "status" FROM "asaka_action_runs" WHERE "fingerprint"=$1 AND "status" IN ('queued','running') LIMIT 1`, fp)
	checkErr := db.From(b.r).QueryRowContext(b.r, check, checkArgs...).Scan(&existingID, &existingStatus)
	// A competing request may hold the cache lock just before its INSERT.
	// Give that short critical section time to publish the run for the 409 response.
	if !added && lockErr == nil && errors.Is(checkErr, sql.ErrNoRows) {
		for range 20 {
			select {
			case <-b.r.Done():
				return web.Fail(b.r.Err())
			case <-time.After(5 * time.Millisecond):
			}
			checkErr = db.From(b.r).QueryRowContext(b.r, check, checkArgs...).Scan(&existingID, &existingStatus)
			if !errors.Is(checkErr, sql.ErrNoRows) {
				break
			}
		}
	}
	if checkErr != nil && !errors.Is(checkErr, sql.ErrNoRows) {
		return web.Fail(checkErr)
	}
	if checkErr == nil || (!added && lockErr == nil) {
		msg := p.tr(b.r).T("actionAlreadyRunning")
		if isAPI(b.r) {
			body := map[string]any{"error": msg}
			// A competing request that held the lock may have failed before its INSERT.
			if existingID != "" {
				body["run"] = map[string]any{"id": existingID, "status": existingStatus, "status_url": p.actionRunAPIURL(existingID)}
			}
			return web.JSON(body).WithStatus(http.StatusConflict)
		}
		Notify(msg).Danger().Send(b.r)
		b.r.Session().Flash("flash", msg)
		return p.redirectToIndex(b.res)
	}
	q, args := p.Dialect.RewriteSQLWithArgs(`INSERT INTO "asaka_action_runs" ("id","panel","resource","action","owner","tenant","tenant_kind","locale","status","total","done","rejected","failed","skipped","entries","form_data","created_at","recipient","fingerprint") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,CURRENT_TIMESTAMP,$17,$18)`, v.ID, v.Panel, v.Resource, v.Action, v.Owner, v.Tenant, v.TenantKind, v.Locale, v.Status, v.Total, v.Done, v.Rejected, v.Failed, v.Skipped, string(entries), string(form), v.Recipient, fp)
	if _, err := db.From(b.r).ExecContext(b.r, q, args...); err != nil {
		return web.Fail(err)
	}
	if added {
		_ = db.AfterCommit(b.r, func(ctx context.Context) error { forgetWorkLock(ctx, lockKey); return nil })
	}
	// Versioned requests hold row locks until acceptance commits. Dispatch only
	// after that commit, so a worker never sees an uncommitted run.
	// An app-level request transaction commits after this handler returns; a
	// dispatch error then fails the run in this callback (or the sweeper recovers it),
	// but cannot replace the response/flash already produced by the handler.
	if err := db.AfterCommit(b.r, func(ctx context.Context) error {
		if err := dispatchQueued(ctx, RunAction{Run: v.ID}); err != nil {
			v.fail(context.WithoutCancel(ctx), p.Dialect, err)
			if state, _ := b.r.Value(apiRequestKey{}).(*apiRequestState); state != nil {
				state.dispatchErr = err
			}
			return err
		}
		return nil
	}); err != nil {
		if isAPI(b.r) {
			return web.Fail(err)
		}
		msg := p.tr(b.r).T("reasonFailed")
		Notify(msg).Danger().Send(b.r)
		b.r.Session().Flash("flash", msg)
		return p.redirectToIndex(b.res)
	}
	if isAPI(b.r) {
		return web.JSON(map[string]any{"run": map[string]any{"id": v.ID, "status": "queued", "total": v.Total, "status_url": p.actionRunAPIURL(v.ID)}, "entries": v.stored.Results}).WithStatus(http.StatusAccepted)
	}
	msg := p.tr(b.r).T("actionQueued", "action", p.tr(b.r).L(a.Label), "count", len(v.stored.Pending))
	Notify(msg).Info().Send(b.r)
	b.r.Session().Flash("flash", msg)
	return p.redirectToIndex(b.res)
}
func (p *Panel) actionRunAPIURL(id string) string {
	prefix := p.Prefix
	if p.api != nil && p.api.Prefix != "" {
		prefix = p.api.Prefix
	}
	return "/api/" + strings.Trim(prefix, "/") + "/action-runs/" + id
}
func readActionRun(ctx context.Context, d Dialect, id string) (*actionRun, error) {
	if !actionRunID.MatchString(id) {
		return nil, sql.ErrNoRows
	}
	q, args := d.RewriteSQLWithArgs(`SELECT "id","panel","resource","action","owner","tenant","tenant_kind","locale","status","total","done","rejected","failed","skipped","entries","form_data","cancel_requested","created_at","finished_at","recipient" FROM "asaka_action_runs" WHERE "id"=$1`, id)
	var v actionRun
	var entries, form string
	if err := db.From(ctx).QueryRowContext(ctx, q, args...).Scan(&v.ID, &v.Panel, &v.Resource, &v.Action, &v.Owner, &v.Tenant, &v.TenantKind, &v.Locale, &v.Status, &v.Total, &v.Done, &v.Rejected, &v.Failed, &v.Skipped, &entries, &form, &v.CancelRequested, &v.CreatedAt, &v.FinishedAt, &v.Recipient); err != nil {
		return nil, err
	}
	entryDecoder := json.NewDecoder(strings.NewReader(entries))
	entryDecoder.UseNumber()
	if err := entryDecoder.Decode(&v.stored); err != nil {
		return unreadableActionRun(ctx, &v, "entries", entries, err)
	}
	decoder := json.NewDecoder(strings.NewReader(form))
	decoder.UseNumber()
	if err := decoder.Decode(&v.data); err != nil {
		return unreadableActionRun(ctx, &v, "form_data", form, err)
	}
	if b, ok := v.CreatedAt.([]byte); ok {
		v.CreatedAt = string(b)
	}
	if b, ok := v.FinishedAt.([]byte); ok {
		v.FinishedAt = string(b)
	}
	v.Reason = v.stored.FailureReason
	v.ActionLabel = v.stored.ActionLabel
	v.Entries = v.stored.Results
	if v.Entries == nil {
		v.Entries = []BulkRecord{}
	}
	return &v, nil
}
func unreadableActionRun(ctx context.Context, v *actionRun, column, raw string, err error) (*actionRun, error) {
	v.unreadable = true
	if len(raw) > 2048 {
		raw = raw[:2048]
	}
	slog.ErrorContext(ctx, "asaka: unreadable action run JSON", "run", v.ID, "column", column, "raw", raw, "error", err)
	if v.Status == "failed" {
		v.Reason = "asaka: unreadable action run JSON"
		v.Entries = []BulkRecord{}
		return v, nil
	}
	return v, err
}

var errActionRunStopped = errors.New("asaka: action run is no longer running")

func (v *actionRun) persist(ctx context.Context, d Dialect, finished bool) error {
	return v.persistFrom(ctx, d, finished, "running")
}
func (v *actionRun) persistFrom(ctx context.Context, d Dialect, finished bool, status string) error {
	end := "NULL"
	if finished {
		end = "CURRENT_TIMESTAMP"
	}
	set := `"status"=$1,"finished_at"=` + end
	args := []any{v.Status, v.ID, status}
	if !v.unreadable {
		entries, err := json.Marshal(v.stored)
		if err != nil {
			return err
		}
		form, err := json.Marshal(v.data)
		if err != nil {
			return err
		}
		set += `,"done"=$4,"rejected"=$5,"failed"=$6,"skipped"=$7,"entries"=$8,"form_data"=$9`
		args = append(args, v.Done, v.Rejected, v.Failed, v.Skipped, string(entries), string(form))
	}
	q, args := d.RewriteSQLWithArgs(`UPDATE "asaka_action_runs" SET `+set+` WHERE "id"=$2 AND "status"=$3`, args...)
	result, err := db.From(ctx).ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return errActionRunStopped
	}
	return err
}
func (v *actionRun) add(row BulkRecord) {
	switch row.Status {
	case BulkDone:
		v.Done++
	case BulkRejected:
		v.Rejected++
	case BulkFailed:
		v.Failed++
	case BulkSkipped:
		v.Skipped++
	}
	if len(v.stored.Results) < bulkListed {
		v.stored.Results = append(v.stored.Results, row)
	}
}

// RunAction executes accepted keys, never trusting a serialized record or callback.
type RunAction struct{ Run string }

func (RunAction) JobName() string { return "asaka.run_action" }
func (RunAction) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: 30 * time.Minute}
}
func (j RunAction) Handle(ctx context.Context) (err error) {
	if !actionRunID.MatchString(j.Run) {
		return handleFailed(queue.Fail(fmt.Errorf("asaka: invalid action run id")))
	}
	d := dialectOf(db.From(ctx))
	v, err := readActionRun(ctx, d, j.Run)
	if err != nil {
		if v != nil && (v.Status == "queued" || v.Status == "running") {
			v.fail(context.WithoutCancel(ctx), d, fmt.Errorf("asaka: unreadable action run: %w", err))
		}
		return handleFailed(queue.Fail(err))
	}
	if v.Status != "queued" {
		return nil
	} // duplicate deliveries never repeat side effects
	p := queuedPanel(ctx, v.Panel)
	fail := func(why error) error {
		slog.ErrorContext(ctx, "asaka: action run configuration failed", "run", v.ID, "error", why)
		v.fail(context.WithoutCancel(ctx), d, why)
		return handleFailed(queue.Fail(why))
	}
	if p == nil {
		return fail(fmt.Errorf("asaka: action run panel no longer exists"))
	}
	var res *Resource
	for _, r := range p.Resources {
		if r != nil && r.Slug == v.Resource {
			res = r
			break
		}
	}
	if res == nil {
		return fail(fmt.Errorf("asaka: action run resource no longer exists"))
	}
	a, header := findAction(res, v.Action)
	if a == nil || header || !a.queued || a.Each == nil || a.resume != nil || a.replicate {
		return fail(fmt.Errorf("asaka: action is no longer a queued Each action"))
	}
	if p.TenantColumn != v.stored.TenantColumn || res.SkipTenant != v.stored.SkipTenant {
		return fail(fmt.Errorf("asaka: action run tenant configuration changed"))
	}
	if v.Tenant.Valid {
		tenant, e := decodeTenant(v.Tenant.String, v.TenantKind)
		if e != nil {
			return fail(e)
		}
		if p.TenantColumn == "" {
			return fail(fmt.Errorf("asaka: action run tenant is no longer configured"))
		}
		ctx = withQueuedTenant(ctx, p.TenantColumn, tenant)
	} else if p.TenantColumn != "" {
		ctx = context.WithValue(ctx, queuedTenantKey{}, queuedTenant{column: p.TenantColumn, all: true})
	}
	ctx = withLocale(ctx, p.trIn(v.Locale).loc)
	q, args := d.RewriteSQLWithArgs(`UPDATE "asaka_action_runs" SET "status"='running',"started_at"=CURRENT_TIMESTAMP WHERE "id"=$1 AND "status"='queued'`, v.ID)
	claim, e := db.From(ctx).ExecContext(ctx, q, args...)
	if e != nil {
		return fail(e)
	}
	n, e := claim.RowsAffected()
	if e != nil {
		return fail(e)
	}
	if n == 0 {
		return nil
	}
	v.Status = "running"
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("asaka: action run panic: %v", x)
		}
		if err != nil {
			slog.ErrorContext(ctx, "asaka: action run failed", "run", v.ID, "error", err)
			v.Status = "failed"
		}
		if e := v.persist(context.WithoutCancel(ctx), d, true); e != nil {
			if !errors.Is(e, errActionRunStopped) {
				err = handleFailed(e)
			}
			return
		}
		summary := p.trIn(v.Locale).T("actionRunSummary", "action", p.trIn(v.Locale).L(a.Label), "done", v.Done, "rejected", v.Rejected, "failed", v.Failed, "skipped", v.Skipped)
		if v.Done > 0 {
			p.recordActivityKey(ctx, res.Slug, nil, "action:"+a.Name, p.trIn("en").T("actionRunSummary", "action", a.Label, "done", v.Done, "rejected", v.Rejected, "failed", v.Failed, "skipped", v.Skipped), nil)
		}
		// There is no run-status UI page: the JSON endpoint is for polling clients.
		note := Notify(summary).WithAction(p.trIn(v.Locale).L(res.Label), p.Prefix+"/"+res.Slug)
		if v.Status == "failed" || v.Failed > 0 {
			note.Danger()
			if v.Status == "failed" {
				note.WithBody(p.trIn(v.Locale).T("reasonFailed"))
			}
		} else if v.Rejected+v.Skipped > 0 {
			note.Warning()
		} else {
			note.Success()
		}
		if e := sendNotificationWithDB(context.WithoutCancel(ctx), db.From(ctx), note, v.Recipient); e != nil {
			slog.WarnContext(ctx, "asaka: action run notification failed", "error", e)
		}
		if err != nil {
			err = handleFailed(err)
		}
	}()
	// Policies and user-specific scopes were evaluated at acceptance. A job has
	// no logged-in user; only the saved tenant and record-only checks apply here.
	jobRes := *res
	jobRes.Policy = Policy{}
	hr, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.Prefix, nil)
	r := web.NewRequest(hr).WithContext(context.WithValue(ctx, apiRequestKey{}, (*apiRequestState)(nil)))
	defer p.tenantChoice.Delete(r)
	stopped, cancelled, skippedByCancel := false, false, false
	pending := v.stored.Pending
	for i, key := range pending {
		if e := ctx.Err(); e != nil {
			return e
		}
		q, args := d.RewriteSQLWithArgs(`SELECT "cancel_requested","status" FROM "asaka_action_runs" WHERE "id"=$1`, v.ID)
		if e := db.From(ctx).QueryRowContext(ctx, q, args...).Scan(&cancelled, &v.Status); e != nil {
			return e
		}
		if v.Status != "running" {
			return nil
		}
		parsed, ok := res.routeKey(key.Key)
		if !ok {
			return fmt.Errorf("asaka: invalid saved action key")
		}
		e := &bulkEntry{key: parsed, raw: key.Key, hideLabel: key.HideLabel}
		if cancelled {
			skippedByCancel = true
			e.set(BulkSkipped, "cancelled", reasonCancelled)
		} else if stopped {
			e.set(BulkSkipped, "stopped", reasonStopped)
		} else {
			callErr := queuedEach(ctx, func(tx context.Context) error {
				tr := r.WithContext(tx)
				defer p.tenantChoice.Delete(tr)
				// Versions use accepted-at-press semantics and are not rechecked by the job.
				// Lock and reread before record-only checks, inside the same transaction as Each.
				if _, err := p.readRecordRow(tr, p.tenantCondOf(tr, &jobRes), &jobRes, parsed, true); err != nil {
					return err
				}
				if err := p.loadBulkRecords(tr, &jobRes, []*bulkEntry{e}, false, true); err != nil {
					return err
				}
				if e.pending() && (a.Visible != nil && !a.Visible(e.rec) || a.Disabled != nil && a.Disabled(e.rec)) {
					e.set(BulkRejected, "forbidden", reasonForbidden)
				}
				if !e.pending() {
					return nil
				}
				return a.Each(tx, e.rec, v.data)
			})
			if e.pending() {
				var rej *RejectError
				switch {
				case callErr == nil:
					e.set(BulkDone, "", "")
				case errors.As(callErr, &rej):
					if strings.TrimSpace(rej.Reason) == "" {
						e.set(BulkRejected, "refused", reasonRefused)
					} else {
						e.set(BulkRejected, "", rej.Reason)
					}
				default:
					slog.ErrorContext(ctx, "asaka: queued action row failed", "resource", res.Slug, "action", a.Name, "id", key.Key, "error", callErr)
					e.set(BulkFailed, "failed", reasonFailed)
					if a.stopOnFailure {
						stopped = true
					}
				}
			}
		}
		b := bulkRun{p: p, r: r, res: &jobRes, entries: []*bulkEntry{e}}
		v.add(b.result().Records[0])
		v.stored.Pending = pending[i+1:]
		// Progress is saved every 50 rows: a crashed worker can under-report up to
		// 49 rows. A claimed run is never replayed, so rows never run twice.
		if (i+1)%50 == 0 {
			if e := v.persist(ctx, d, false); e != nil {
				if errors.Is(e, errActionRunStopped) {
					return nil
				}
				return e
			}
		}
	}
	v.Status = "done"
	if skippedByCancel {
		v.Status = "cancelled"
	}
	return nil
}
func queuedEach(ctx context.Context, run func(context.Context) error) (err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("panic: %v", x)
		}
	}()
	return db.Transaction(ctx, func(tx context.Context) error {
		// Unlike the synchronous path, Each has no logged-in user in a queue job.
		return run(tx)
	})
}

func (p *Panel) visibleActionRun(r *web.Request) (*actionRun, *web.Response) {
	v, err := readActionRun(r, p.Dialect, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apiErrorResponse(404)
	}
	if err != nil {
		return nil, web.Fail(err)
	}
	owner, tenant, has := p.jobViewer(r)
	if v.Panel != p.Prefix || v.Owner != owner || v.Tenant.Valid != has || has && v.Tenant.String != tenant {
		return nil, apiErrorResponse(404)
	}
	if _, _, mode := p.tenantState(r, nil); mode == tenantUnresolved {
		return nil, apiErrorResponse(404)
	}
	v.ActionLabel = p.tr(r).L(v.stored.ActionLabel)
	if v.ActionLabel == "" {
		v.ActionLabel = v.Action
	}
	return v, nil
}
func (p *Panel) handleActionRunGet(r *web.Request) *web.Response {
	v, resp := p.visibleActionRun(r)
	if resp != nil {
		return resp
	}
	return web.JSON(map[string]any{"run": v})
}
func (p *Panel) handleActionRunCancel(r *web.Request) *web.Response {
	v, resp := p.visibleActionRun(r)
	if resp != nil {
		return resp
	}
	q, args := p.Dialect.RewriteSQLWithArgs(`UPDATE "asaka_action_runs" SET "cancel_requested"=TRUE WHERE "id"=$1 AND "status" IN ('queued','running')`, v.ID)
	if _, err := db.From(r).ExecContext(r, q, args...); err != nil {
		return web.Fail(err)
	}
	return p.handleActionRunGet(r)
}
func (p *Panel) apiRunHandler(cancel bool) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		r = r.WithContext(context.WithValue(r.Context(), apiRequestKey{}, &apiRequestState{}))
		defer p.tenantChoice.Delete(r)
		if cancel {
			return p.handleActionRunCancel(r)
		}
		return p.handleActionRunGet(r)
	}
}

// fail preserves the last durable progress and makes even unreadable runs pollable.
func (v *actionRun) fail(ctx context.Context, d Dialect, why error) {
	status := v.Status
	v.Status = "failed"
	v.stored.FailureReason = why.Error()
	v.Reason = why.Error()
	if err := v.persistFrom(ctx, d, true, status); err != nil {
		if errors.Is(err, errActionRunStopped) {
			return
		}
		slog.ErrorContext(ctx, "asaka: action run failure could not be saved", "run", v.ID, "error", err)
		return
	}
	t := translator{loc: v.Locale}
	link := v.Panel
	if p := queuedPanel(ctx, v.Panel); p != nil {
		t = p.trIn(v.Locale)
		for _, res := range p.Resources {
			if res != nil && res.Slug == v.Resource {
				link = p.Prefix + "/" + res.Slug
				break
			}
		}
	}
	label := v.stored.ActionLabel
	if label == "" {
		label = v.Action
	}
	note := Notify(t.L(label)).Danger().WithBody(t.T("reasonFailed")).WithAction(t.T("actionRunOpen"), link)
	if err := sendNotificationWithDB(ctx, db.From(ctx), note, v.Recipient); err != nil {
		slog.WarnContext(ctx, "asaka: action run notification failed", "error", err)
	}
}

func cleanupActionRuns(ctx context.Context, _ time.Time) error {
	d := dialectOf(db.From(ctx))
	// Match the worker timeout plus a grace period; queued jobs get a full day.
	// CURRENT_TIMESTAMP is portable; interval syntax is dialect-specific.
	runningBefore, queuedBefore := `CURRENT_TIMESTAMP - INTERVAL '35 minutes'`, `CURRENT_TIMESTAMP - INTERVAL '24 hours'`
	switch d.Normalized() {
	case DialectMySQL:
		runningBefore, queuedBefore = `CURRENT_TIMESTAMP - INTERVAL 35 MINUTE`, `CURRENT_TIMESTAMP - INTERVAL 24 HOUR`
	case DialectSQLite:
		runningBefore, queuedBefore = `datetime(CURRENT_TIMESTAMP, '-35 minutes')`, `datetime(CURRENT_TIMESTAMP, '-24 hours')`
	}
	condition := `(("status"='running' AND "started_at" < ` + runningBefore + `) OR ("status"='queued' AND "created_at" < ` + queuedBefore + `))`
	q, args := d.RewriteSQLWithArgs(`SELECT "id" FROM "asaka_action_runs" WHERE ` + condition)
	rows, err := queryRowsAsMaps(ctx, db.From(ctx), q, args...)
	if err != nil {
		return err
	}
	for _, row := range rows {
		id := fmt.Sprint(row["id"])
		if err := db.Transaction(ctx, func(tx context.Context) error {
			// The conditional update claims this expiration once, including concurrent cleanup runs.
			q, args := d.RewriteSQLWithArgs(`UPDATE "asaka_action_runs" SET "status"='failed' WHERE `+condition+` AND "id"=$1`, id)
			result, err := db.From(tx).ExecContext(tx, q, args...)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil || n == 0 {
				return err
			}
			v, err := readActionRun(tx, d, id)
			if v == nil {
				return err
			}
			why := errors.New("asaka: action run exceeded worker timeout plus 5 minutes or remained queued for over 24 hours")
			if err != nil {
				why = fmt.Errorf("asaka: expired action run has unreadable JSON: %w", err)
			}
			v.fail(tx, d, why)
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

package asaka

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

// Approval status constants.
const (
	ApprovalStatusDraft     = "draft"
	ApprovalStatusPending   = "pending"
	ApprovalStatusApproved  = "approved"
	ApprovalStatusRejected  = "rejected"
	ApprovalStatusSentBack  = "sent_back"
	ApprovalStatusCancelled = "cancelled"
)

// ApprovalStep defines a single stage in a multi-stage ApprovalFlow.
type ApprovalStep struct {
	Key                   string                                                                       `json:"key"`
	Label                 string                                                                       `json:"label"`
	When                  *Expression                                                                  `json:"when,omitempty"`
	WhenFunc              func(record map[string]any) bool                                             `json:"-"`
	Approvers             func(ctx context.Context, record map[string]any) []string                    `json:"-"`
	Delegates             func(ctx context.Context, approverID string, record map[string]any) []string `json:"-"`
	RequireReasonOnReject bool                                                                         `json:"require_reason_on_reject,omitempty"`
}

// ApprovalFlow configures declarative multi-stage approvals on a Resource.
type ApprovalFlow struct {
	Steps                 []ApprovalStep
	ResolveActor          func(r *web.Request) (actorID, actorName string)
	RequireReasonOnReject bool
	AllowSendBack         bool
	OnApproved            func(ctx context.Context, recordKey any, record map[string]any) error
	OnRejected            func(ctx context.Context, recordKey any, record map[string]any, reason string) error
	OnCancelled           func(ctx context.Context, recordKey any, record map[string]any) error
}

// ResolvedApprovalStep is the snapshot of a step evaluated for a specific record.
type ResolvedApprovalStep struct {
	Key                   string `json:"key"`
	Label                 string `json:"label"`
	RequireReasonOnReject bool   `json:"require_reason_on_reject,omitempty"`
}

// ApprovalEvent records one transition (submit/approve/reject/send_back/cancel) in the audit trail.
type ApprovalEvent struct {
	ID         int64  `json:"id"`
	StepKey    string `json:"step_key,omitempty"`
	Action     string `json:"action"`
	ActorID    string `json:"actor_id"`
	ActorName  string `json:"actor_name"`
	OnBehalfOf string `json:"on_behalf_of,omitempty"`
	Delegated  bool   `json:"delegated"`
	Reason     string `json:"reason,omitempty"`
	Channel    string `json:"channel"`
	CreatedAt  string `json:"created_at"`
}

// ApprovalState is the JSON representation returned by HTTP API, UI, and MCP tools.
type ApprovalState struct {
	ID               int64                  `json:"id,omitempty"`
	Resource         string                 `json:"resource"`
	RecordID         string                 `json:"record_id"`
	Status           string                 `json:"status"`
	CurrentStepIndex int                    `json:"current_step_index"`
	CurrentStep      *ResolvedApprovalStep  `json:"current_step,omitempty"`
	Steps            []ResolvedApprovalStep `json:"steps"`
	RequesterID      string                 `json:"requester_id,omitempty"`
	RequesterName    string                 `json:"requester_name,omitempty"`
	Events           []ApprovalEvent        `json:"events"`
	CanSubmit        bool                   `json:"can_submit"`
	CanApprove       bool                   `json:"can_approve"`
	CanReject        bool                   `json:"can_reject"`
	CanSendBack      bool                   `json:"can_send_back"`
	CanCancel        bool                   `json:"can_cancel"`
	DelegatedFor     string                 `json:"delegated_for,omitempty"`
	RequireReason    bool                   `json:"require_reason_on_reject"`
}

func approvalsDDL(d Dialect) []string {
	q1 := d.RewriteSQL(`CREATE TABLE IF NOT EXISTS "asaka_approvals" (
		"id" BIGSERIAL PRIMARY KEY,
		"panel" VARCHAR(191) NOT NULL,
		"resource" VARCHAR(191) NOT NULL,
		"record_id" VARCHAR(191) NOT NULL,
		"tenant" TEXT NULL,
		"tenant_kind" VARCHAR(16) NOT NULL,
		"status" VARCHAR(32) NOT NULL,
		"current_step_index" INTEGER NOT NULL,
		"steps_json" TEXT NOT NULL,
		"requester_id" VARCHAR(191) NOT NULL,
		"requester_name" VARCHAR(191) NOT NULL,
		"created_at" TIMESTAMPTZ NOT NULL,
		"updated_at" TIMESTAMPTZ NOT NULL
	)`)
	q2 := d.RewriteSQL(`CREATE TABLE IF NOT EXISTS "asaka_approval_events" (
		"id" BIGSERIAL PRIMARY KEY,
		"approval_id" BIGINT NOT NULL,
		"step_key" VARCHAR(191) NOT NULL,
		"action" VARCHAR(32) NOT NULL,
		"actor_id" VARCHAR(191) NOT NULL,
		"actor_name" VARCHAR(191) NOT NULL,
		"on_behalf_of" VARCHAR(191) NOT NULL,
		"delegated" BOOLEAN NOT NULL,
		"reason" TEXT NOT NULL,
		"channel" VARCHAR(32) NOT NULL,
		"created_at" TIMESTAMPTZ NOT NULL
	)`)
	if d.IsMySQL() {
		q1 = strings.ReplaceAll(q1, " TEXT", " LONGTEXT")
		q2 = strings.ReplaceAll(q2, " TEXT", " LONGTEXT")
	}
	return []string{q1, q2}
}

var approvalsMu sync.Mutex

func ensureApprovals(ctx context.Context) error {
	if ok, err := approvalsExist(ctx); ok || err != nil {
		return err
	}
	approvalsMu.Lock()
	defer approvalsMu.Unlock()
	if ok, err := approvalsExist(ctx); ok || err != nil {
		return err
	}
	for _, q := range approvalsDDL(dialectOf(db.From(ctx))) {
		if _, err := db.From(ctx).ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func approvalsExist(ctx context.Context) (bool, error) {
	conn := db.From(ctx)
	if dialectOf(conn) == DialectPostgres {
		var name sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_approvals')`).Scan(&name)
		return name.Valid, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM asaka_approvals WHERE 1=0`)
	if err != nil {
		return false, nil
	}
	return true, rows.Close()
}

// ResolveSteps evaluates the conditional rules (When Expression / WhenFunc) of
// an ApprovalFlow against record and returns the ordered active steps.
func (f *ApprovalFlow) ResolveSteps(record map[string]any) []ResolvedApprovalStep {
	if f == nil {
		return nil
	}
	out := make([]ResolvedApprovalStep, 0, len(f.Steps))
	for _, step := range f.Steps {
		if step.When != nil && !step.When.EvalBool(record) {
			continue
		}
		if step.WhenFunc != nil && !step.WhenFunc(record) {
			continue
		}
		out = append(out, ResolvedApprovalStep{
			Key:                   step.Key,
			Label:                 step.Label,
			RequireReasonOnReject: step.RequireReasonOnReject || f.RequireReasonOnReject,
		})
	}
	return out
}

func (f *ApprovalFlow) stepByKey(key string) *ApprovalStep {
	for i := range f.Steps {
		if f.Steps[i].Key == key {
			return &f.Steps[i]
		}
	}
	return nil
}

func (p *Panel) approvalActor(r *web.Request, flow *ApprovalFlow) (string, string) {
	if flow != nil && flow.ResolveActor != nil {
		id, name := flow.ResolveActor(r)
		if id != "" || name != "" {
			if name == "" {
				name = id
			}
			return id, name
		}
	}
	if r != nil {
		if u := p.CurrentUser(r); u != nil {
			idStr := strconv.FormatInt(u.ID, 10)
			name := u.Name
			if name == "" {
				name = u.Email
			}
			if name == "" {
				name = idStr
			}
			return idStr, name
		}
	}
	if meta, ok := AuditMetaFrom(r); ok && meta.ActorID != "" {
		name := meta.ActorName
		if name == "" {
			name = meta.ActorID
		}
		return meta.ActorID, name
	}
	return "anonymous", "Anonymous"
}

func (p *Panel) approvalTenant(r *web.Request, res *Resource) (string, string, bool) {
	_, val, mode := p.tenantState(r, res)
	if mode != tenantOn {
		return "", "", false
	}
	encoded, kind, err := encodeTenant(val)
	if err != nil {
		return "", "", false
	}
	return encoded, kind, true
}

// checkStepApprover returns (allowed, delegated, originalApproverID).
func checkStepApprover(ctx context.Context, step *ApprovalStep, actorID, requestedOnBehalfOf string, record map[string]any) (bool, bool, string) {
	if step == nil {
		return false, false, ""
	}
	if step.Approvers == nil {
		// No explicit approver list configured: any authenticated user may approve directly.
		return true, false, ""
	}
	approvers := step.Approvers(ctx, record)
	if requestedOnBehalfOf == "" && slices.Contains(approvers, actorID) {
		return true, false, ""
	}
	if step.Delegates != nil {
		if requestedOnBehalfOf != "" {
			if slices.Contains(approvers, requestedOnBehalfOf) {
				delegates := step.Delegates(ctx, requestedOnBehalfOf, record)
				if slices.Contains(delegates, actorID) {
					return true, true, requestedOnBehalfOf
				}
			}
			return false, false, ""
		}
		for _, appr := range approvers {
			delegates := step.Delegates(ctx, appr, record)
			if slices.Contains(delegates, actorID) {
				return true, true, appr
			}
		}
	}
	return false, false, ""
}

func (p *Panel) loadApprovalState(r *web.Request, res *Resource, recordKey any, record map[string]any) (*ApprovalState, error) {
	if err := ensureApprovals(r); err != nil {
		return nil, err
	}
	recID := fmt.Sprint(recordKey)
	tenantVal, tenantKind, hasTenant := p.approvalTenant(r, res)

	where := `"panel"=$1 AND "resource"=$2 AND "record_id"=$3`
	args := []any{p.Prefix, res.Slug, recID}
	if hasTenant {
		where += ` AND "tenant"=$4 AND "tenant_kind"=$5`
		args = append(args, tenantVal, tenantKind)
	} else {
		where += ` AND "tenant" IS NULL AND "tenant_kind"=''`
	}

	q := `SELECT "id", "status", "current_step_index", "steps_json", "requester_id", "requester_name" FROM "asaka_approvals" WHERE ` + where + ` ORDER BY "id" DESC LIMIT 1`
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)

	state := &ApprovalState{
		Resource: res.Slug,
		RecordID: recID,
		Status:   ApprovalStatusDraft,
		Steps:    res.Approval.ResolveSteps(record),
		Events:   []ApprovalEvent{},
	}

	var id int64
	var status, stepsJSON, reqID, reqName string
	var stepIdx int
	err := db.From(r).QueryRowContext(r, q, args...).Scan(&id, &status, &stepIdx, &stepsJSON, &reqID, &reqName)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == nil {
		state.ID = id
		state.Status = status
		state.CurrentStepIndex = stepIdx
		state.RequesterID = reqID
		state.RequesterName = reqName
		var savedSteps []ResolvedApprovalStep
		if json.Unmarshal([]byte(stepsJSON), &savedSteps) == nil && len(savedSteps) > 0 {
			state.Steps = savedSteps
		}
		evQ, evArgs := p.Dialect.RewriteSQLWithArgs(
			`SELECT "id", "step_key", "action", "actor_id", "actor_name", "on_behalf_of", "delegated", "reason", "channel", "created_at" FROM "asaka_approval_events" WHERE "approval_id"=$1 ORDER BY "id" ASC`,
			id,
		)
		rows, qErr := db.From(r).QueryContext(r, evQ, evArgs...)
		if qErr != nil {
			return nil, qErr
		}
		defer rows.Close()
		for rows.Next() {
			var ev ApprovalEvent
			var ts any
			if scanErr := rows.Scan(&ev.ID, &ev.StepKey, &ev.Action, &ev.ActorID, &ev.ActorName, &ev.OnBehalfOf, &ev.Delegated, &ev.Reason, &ev.Channel, &ts); scanErr != nil {
				return nil, scanErr
			}
			ev.CreatedAt = historyTime(ts)
			state.Events = append(state.Events, ev)
		}
	}

	actorID, _ := p.approvalActor(r, res.Approval)
	canUpdate := res.Policy.AllowsUpdateRecord(r, record)
	switch state.Status {
	case ApprovalStatusDraft, ApprovalStatusRejected, ApprovalStatusSentBack, ApprovalStatusCancelled:
		state.CanSubmit = canUpdate && len(res.Approval.ResolveSteps(record)) > 0
	case ApprovalStatusPending:
		if state.CurrentStepIndex >= 0 && state.CurrentStepIndex < len(state.Steps) {
			cur := state.Steps[state.CurrentStepIndex]
			state.CurrentStep = &cur
			state.RequireReason = cur.RequireReasonOnReject || res.Approval.RequireReasonOnReject
			stepDef := res.Approval.stepByKey(cur.Key)
			allowed, delegated, orig := checkStepApprover(r, stepDef, actorID, "", record)
			if allowed {
				state.CanApprove = true
				state.CanReject = true
				state.CanSendBack = res.Approval.AllowSendBack
				if delegated {
					state.DelegatedFor = orig
				}
			}
		}
		state.CanCancel = actorID == state.RequesterID || canUpdate
	}
	return state, nil
}

// ExecuteApprovalAction runs a single approval state transition ("submit", "approve",
// "reject", "send_back", "cancel") with shared authorization, delegation auditing,
// and callbacks across UI, HTTP API, and MCP.
func (p *Panel) ExecuteApprovalAction(
	r *web.Request,
	res *Resource,
	recordKey any,
	op string,
	reason string,
	onBehalfOf string,
) (*ApprovalState, int, map[string]string, error) {
	if res == nil || res.Approval == nil {
		return nil, http.StatusNotFound, nil, nil
	}
	if !res.Policy.AllowsView(r) {
		return nil, http.StatusForbidden, nil, nil
	}
	if p.tenantUnknown(r, res) {
		return nil, http.StatusForbidden, nil, nil
	}
	record, err := p.fetchRecordByID(r, res, recordKey, res.SoftDeletes)
	if err != nil {
		return nil, http.StatusInternalServerError, nil, err
	}
	if record == nil {
		return nil, http.StatusNotFound, nil, nil
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		return nil, http.StatusForbidden, nil, nil
	}

	state, err := p.loadApprovalState(r, res, recordKey, record)
	if err != nil {
		return nil, http.StatusInternalServerError, nil, err
	}

	actorID, actorName := p.approvalActor(r, res.Approval)
	reason = strings.TrimSpace(reason)
	onBehalfOf = strings.TrimSpace(onBehalfOf)
	meta := p.resolveAuditMeta(r)
	channel := meta.Channel
	if channel == "" {
		channel = AuditChannelApproval
	}

	now := time.Now()
	tenantVal, tenantKind, hasTenant := p.approvalTenant(r, res)
	var tenantParam any
	if hasTenant {
		tenantParam = tenantVal
	}

	var (
		newStatus      string
		newStepIdx     int
		newSteps       []ResolvedApprovalStep
		eventStepKey   string
		delegated      bool
		origApprover   string
		auditSummary   string
		sourceDetail   string
		runOnApproved  bool
		runOnRejected  bool
		runOnCancelled bool
	)

	switch op {
	case "submit":
		if state.Status == ApprovalStatusPending || state.Status == ApprovalStatusApproved {
			return nil, http.StatusUnprocessableEntity, map[string]string{"_form": "Approval is already pending or approved."}, nil
		}
		if !res.Policy.AllowsUpdateRecord(r, record) {
			return nil, http.StatusForbidden, nil, nil
		}
		newSteps = res.Approval.ResolveSteps(record)
		if len(newSteps) == 0 {
			return nil, http.StatusUnprocessableEntity, map[string]string{"_form": "No approval steps match this record."}, nil
		}
		newStatus = ApprovalStatusPending
		newStepIdx = 0
		eventStepKey = newSteps[0].Key
		auditSummary = fmt.Sprintf("Submitted %s #%v for approval (%d step(s))", res.SingularLabel, recordKey, len(newSteps))
		sourceDetail = "approval:submit:" + eventStepKey

	case "approve", "reject", "send_back":
		if state.Status != ApprovalStatusPending || state.CurrentStep == nil {
			return nil, http.StatusUnprocessableEntity, map[string]string{"_form": "No pending approval step to act on."}, nil
		}
		if op == "send_back" && !res.Approval.AllowSendBack {
			return nil, http.StatusUnprocessableEntity, map[string]string{"_form": "Sending back is not enabled for this approval flow."}, nil
		}
		stepDef := res.Approval.stepByKey(state.CurrentStep.Key)
		allowed, isDel, orig := checkStepApprover(r, stepDef, actorID, onBehalfOf, record)
		if !allowed {
			return nil, http.StatusForbidden, nil, nil
		}
		if (op == "reject" || op == "send_back") && state.RequireReason && reason == "" {
			return nil, http.StatusUnprocessableEntity, map[string]string{"reason": "A reason is required."}, nil
		}
		delegated = isDel
		origApprover = orig
		eventStepKey = state.CurrentStep.Key
		newSteps = state.Steps

		switch op {
		case "approve":
			if state.CurrentStepIndex+1 < len(state.Steps) {
				newStatus = ApprovalStatusPending
				newStepIdx = state.CurrentStepIndex + 1
			} else {
				newStatus = ApprovalStatusApproved
				newStepIdx = state.CurrentStepIndex
				runOnApproved = true
			}
			if delegated {
				auditSummary = fmt.Sprintf("Delegated approval on step %s by %s on behalf of %s", eventStepKey, actorName, origApprover)
				sourceDetail = fmt.Sprintf("approval:delegate:%s->%s", origApprover, actorID)
			} else {
				auditSummary = fmt.Sprintf("Approved step %s by %s", eventStepKey, actorName)
				sourceDetail = "approval:approve:" + eventStepKey
			}
		case "reject":
			newStatus = ApprovalStatusRejected
			newStepIdx = state.CurrentStepIndex
			runOnRejected = true
			auditSummary = fmt.Sprintf("Rejected step %s by %s", eventStepKey, actorName)
			sourceDetail = "approval:reject:" + eventStepKey
		case "send_back":
			newStatus = ApprovalStatusSentBack
			newStepIdx = 0
			auditSummary = fmt.Sprintf("Sent back step %s by %s", eventStepKey, actorName)
			sourceDetail = "approval:send_back:" + eventStepKey
		}

	case "cancel":
		if state.Status != ApprovalStatusPending {
			return nil, http.StatusUnprocessableEntity, map[string]string{"_form": "Only pending approvals can be cancelled."}, nil
		}
		if actorID != state.RequesterID && !res.Policy.AllowsUpdateRecord(r, record) {
			return nil, http.StatusForbidden, nil, nil
		}
		newStatus = ApprovalStatusCancelled
		newStepIdx = state.CurrentStepIndex
		newSteps = state.Steps
		if state.CurrentStep != nil {
			eventStepKey = state.CurrentStep.Key
		}
		runOnCancelled = true
		auditSummary = fmt.Sprintf("Cancelled approval for %s #%v", res.SingularLabel, recordKey)
		sourceDetail = "approval:cancel"

	default:
		return nil, http.StatusNotFound, nil, nil
	}

	stepsBytes, _ := json.Marshal(newSteps)
	var approvalID int64
	if state.ID == 0 || op == "submit" && state.ID == 0 {
		insQ := `INSERT INTO "asaka_approvals" ("panel", "resource", "record_id", "tenant", "tenant_kind", "status", "current_step_index", "steps_json", "requester_id", "requester_name", "created_at", "updated_at") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`
		id, err := insertReturningID(r, db.From(r), p.Dialect, insQ, p.Prefix, res.Slug, fmt.Sprint(recordKey), tenantParam, tenantKind, newStatus, newStepIdx, string(stepsBytes), actorID, actorName, now, now)
		if err != nil {
			return nil, http.StatusInternalServerError, nil, err
		}
		approvalID = id
	} else {
		approvalID = state.ID
		reqID := state.RequesterID
		reqName := state.RequesterName
		if op == "submit" {
			reqID = actorID
			reqName = actorName
		}
		updQ, updArgs := p.Dialect.RewriteSQLWithArgs(
			`UPDATE "asaka_approvals" SET "status"=$1, "current_step_index"=$2, "steps_json"=$3, "requester_id"=$4, "requester_name"=$5, "updated_at"=$6 WHERE "id"=$7`,
			newStatus, newStepIdx, string(stepsBytes), reqID, reqName, now, approvalID,
		)
		if _, err := db.From(r).ExecContext(r, updQ, updArgs...); err != nil {
			return nil, http.StatusInternalServerError, nil, err
		}
	}

	evQ, evArgs := p.Dialect.RewriteSQLWithArgs(
		`INSERT INTO "asaka_approval_events" ("approval_id", "step_key", "action", "actor_id", "actor_name", "on_behalf_of", "delegated", "reason", "channel", "created_at") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		approvalID, eventStepKey, op, actorID, actorName, origApprover, delegated, reason, channel, now,
	)
	if _, err := db.From(r).ExecContext(r, evQ, evArgs...); err != nil {
		return nil, http.StatusInternalServerError, nil, err
	}

	auditCtx := WithAuditMeta(r, AuditMeta{
		Channel:      AuditChannelApproval,
		SourceDetail: sourceDetail,
		RequestID:    meta.RequestID,
		ActorID:      actorID,
		ActorName:    actorName,
	})
	var intKey any = recordKey
	if s, ok := recordKey.(string); ok {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			intKey = n
		}
	}
	p.recordActivityKey(auditCtx, res.Slug, intKey, "approval:"+op, auditSummary, nil)
	tone := "info"
	switch op {
	case "approve":
		tone = "success"
	case "reject":
		tone = "danger"
	case "send_back", "cancel":
		tone = "warning"
	}
	_ = p.DispatchExternalNotification(r, ExternalMessage{
		Title:   fmt.Sprintf("[%s] %s #%v (%s)", p.Title, res.SingularLabel, recordKey, op),
		Body:    auditSummary,
		Tone:    tone,
		URL:     fmt.Sprintf("%s/%s/%v", p.Prefix, res.Slug, recordKey),
		Channel: "approval",
		Fields: map[string]string{
			"Resource": res.Slug,
			"Action":   op,
			"Actor":    actorName,
		},
	})

	if runOnApproved && res.Approval.OnApproved != nil {
		if err := res.Approval.OnApproved(r, recordKey, record); err != nil {
			return nil, http.StatusInternalServerError, nil, err
		}
	}
	if runOnRejected && res.Approval.OnRejected != nil {
		if err := res.Approval.OnRejected(r, recordKey, record, reason); err != nil {
			return nil, http.StatusInternalServerError, nil, err
		}
	}
	if runOnCancelled && res.Approval.OnCancelled != nil {
		if err := res.Approval.OnCancelled(r, recordKey, record); err != nil {
			return nil, http.StatusInternalServerError, nil, err
		}
	}

	updated, err := p.loadApprovalState(r, res, recordKey, record)
	if err != nil {
		return nil, http.StatusInternalServerError, nil, err
	}
	return updated, http.StatusOK, nil, nil
}

func (p *Panel) handleApprovalShow(r *web.Request, res *Resource) *web.Response {
	if res.Approval == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	key, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	record, err := p.fetchRecordByID(r, res, key, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		return web.Abort(http.StatusForbidden)
	}
	state, err := p.loadApprovalState(r, res, key, record)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(state)
}

func (p *Panel) handleApprovalAction(r *web.Request, res *Resource) *web.Response {
	if res.Approval == nil {
		return web.Abort(http.StatusNotFound)
	}
	key, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	op := r.PathValue("op")
	payload, _ := readJSONBody(r)
	reason, _ := payload["reason"].(string)
	onBehalfOf, _ := payload["on_behalf_of"].(string)

	state, status, fieldErrs, err := p.ExecuteApprovalAction(r, res, key, op, reason, onBehalfOf)
	if err != nil {
		return web.Fail(err)
	}
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(status)
	}
	if status != http.StatusOK {
		return web.Abort(status)
	}
	return web.JSON(state)
}

func (m *mcpRequest) addApprovalTools(res *Resource) {
	openWorld := false
	approvalOutput := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status":  map[string]any{"type": "string"},
			"history": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
		},
	}
	statusName := res.Slug + "_approval_status"
	statusTitle := fmt.Sprintf("Approval Status (%s)", res.SingularLabel)
	statusSchema := objectSchema(map[string]any{
		"id": map[string]any{"type": []string{"integer", "string"}},
	}, "id")
	statusHandler := func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return mcpFailure("Invalid arguments."), nil
		}
		r := m.r.WithContext(WithAuditMeta(ctx, AuditMeta{Channel: AuditChannelMCP, SourceDetail: statusName}))
		r.SetPathValue("id", rawBulkID(args.ID))
		return mcpResponse(m.p.handleApprovalShow(r, res)), nil
	}
	m.addCatalogTool(&mcp.Tool{
		Name:         statusName,
		Title:        statusTitle,
		Description:  fmt.Sprintf("Read the current approval flow status and history for a %s record.", res.SingularLabel),
		InputSchema:  statusSchema,
		OutputSchema: approvalOutput,
		Annotations:  &mcp.ToolAnnotations{Title: statusTitle, ReadOnlyHint: true, OpenWorldHint: &openWorld},
	}, statusHandler, res, "approval", "status")

	actionName := res.Slug + "_approval_action"
	actionTitle := fmt.Sprintf("Approval Action (%s)", res.SingularLabel)
	actionSchema := objectSchema(map[string]any{
		"id":           map[string]any{"type": []string{"integer", "string"}},
		"op":           map[string]any{"type": "string", "enum": []string{"submit", "approve", "reject", "send_back", "cancel"}},
		"reason":       scalarSchema("string"),
		"on_behalf_of": scalarSchema("string"),
	}, "id", "op")
	actionHandler := func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			ID         json.RawMessage `json:"id"`
			Op         string          `json:"op"`
			Reason     string          `json:"reason"`
			OnBehalfOf string          `json:"on_behalf_of"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return mcpFailure("Invalid arguments."), nil
		}
		key, ok := res.routeKey(rawBulkID(args.ID))
		if !ok {
			return mcpFailure("Invalid record ID."), nil
		}
		r := m.r.WithContext(WithAuditMeta(ctx, AuditMeta{Channel: AuditChannelMCP, SourceDetail: actionName}))
		state, status, fieldErrs, err := m.p.ExecuteApprovalAction(r, res, key, args.Op, args.Reason, args.OnBehalfOf)
		if err != nil {
			return mcpFailure(err.Error()), nil
		}
		if len(fieldErrs) > 0 {
			return mcpResponse(web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(status)), nil
		}
		if status != http.StatusOK {
			return mcpFailure(http.StatusText(status)), nil
		}
		return mcpResponse(web.JSON(state)), nil
	}
	destructive := false
	m.addCatalogTool(&mcp.Tool{
		Name:         actionName,
		Title:        actionTitle,
		Description:  fmt.Sprintf("Run an approval transition (submit, approve, reject, send_back, cancel) on a %s record.", res.SingularLabel),
		InputSchema:  actionSchema,
		OutputSchema: approvalOutput,
		Annotations:  &mcp.ToolAnnotations{Title: actionTitle, DestructiveHint: &destructive, OpenWorldHint: &openWorld},
	}, actionHandler, res, "approval", "submit", "approve", "reject", "send_back", "cancel")
}

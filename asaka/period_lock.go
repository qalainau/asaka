package asaka

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"go.laravel.com/web"
)

// PeriodLock prevents creating, editing, deleting, or modifying child records
// of a Resource whose DateField falls on or before the active closing date
// (monthly/fiscal period closing).
type PeriodLock struct {
	// DateField is the record column holding the accounting/document date (e.g. "order_date", "issued_at").
	DateField string
	// ClosedUntil returns the inclusive cutoff date. Any record dated on or
	// before this date (compared by calendar day YYYY-MM-DD) is locked.
	// Returning a zero time.Time means no period is closed.
	ClosedUntil func(ctx context.Context) (time.Time, error)
	// CanBypass optionally allows privileged users (e.g. accounting admins) to
	// edit/delete locked records. Bypassed writes are recorded in activity_logs.
	CanBypass func(r *web.Request) bool
	// Message overrides the default error message shown when a write is blocked.
	Message string
}

func (pl *PeriodLock) isDateLocked(cutoff, recordDate time.Time) bool {
	if cutoff.IsZero() || recordDate.IsZero() {
		return false
	}
	cy, cm, cd := cutoff.Date()
	ry, rm, rd := recordDate.Date()
	cutoffDay := time.Date(cy, cm, cd, 0, 0, 0, 0, time.UTC)
	recDay := time.Date(ry, rm, rd, 0, 0, 0, 0, time.UTC)
	return !recDay.After(cutoffDay)
}

func (pl *PeriodLock) messageFor(cutoff time.Time) string {
	if pl.Message != "" {
		return pl.Message
	}
	return fmt.Sprintf("This record falls in a closed period (closed through %s) and cannot be modified.", cutoff.Format("2006-01-02"))
}

// isRecordPeriodLocked reports whether record is locked by res.PeriodLock and
// returns the user-facing message. When CanBypass(r) is true, locked is still
// reported as true while bypassed is also true so callers can display badges
// or allow admin overrides.
func (p *Panel) isRecordPeriodLocked(r *web.Request, res *Resource, record map[string]any) (locked bool, bypassed bool, cutoff time.Time, msg string, err error) {
	if res == nil || res.PeriodLock == nil || res.PeriodLock.DateField == "" || res.PeriodLock.ClosedUntil == nil {
		return false, false, time.Time{}, "", nil
	}
	cutoff, err = res.PeriodLock.ClosedUntil(r)
	if err != nil || cutoff.IsZero() {
		return false, false, time.Time{}, "", err
	}
	recDate, ok := parseFlexibleDate(record[res.PeriodLock.DateField])
	if !ok {
		return false, false, cutoff, "", nil
	}
	if !res.PeriodLock.isDateLocked(cutoff, recDate) {
		return false, false, cutoff, "", nil
	}
	if res.PeriodLock.CanBypass != nil && r != nil && res.PeriodLock.CanBypass(r) {
		return true, true, cutoff, res.PeriodLock.messageFor(cutoff), nil
	}
	return true, false, cutoff, res.PeriodLock.messageFor(cutoff), nil
}

// checkPeriodLockForCreate enforces PeriodLock on a new record payload.
func (p *Panel) checkPeriodLockForCreate(r *web.Request, res *Resource, payload map[string]any) *web.Response {
	if res == nil || res.PeriodLock == nil || res.PeriodLock.DateField == "" || res.PeriodLock.ClosedUntil == nil {
		return nil
	}
	locked, bypassed, cutoff, msg, err := p.isRecordPeriodLocked(r, res, payload)
	if err != nil {
		return web.Fail(err)
	}
	if !locked {
		return nil
	}
	if bypassed {
		p.recordActivityKey(r, res.Slug, nil, "period_lock_bypassed", fmt.Sprintf("Bypassed period lock (<= %s) on create %s", cutoff.Format("2006-01-02"), res.SingularLabel), nil)
		return nil
	}
	p.recordActivityKey(r, res.Slug, nil, "period_lock_blocked", fmt.Sprintf("Blocked create %s in closed period (<= %s)", res.SingularLabel, cutoff.Format("2006-01-02")), nil)
	return periodLockResponse(res.PeriodLock.DateField, msg, cutoff)
}

// checkPeriodLockForRecord enforces PeriodLock on an existing record (and, on
// update, also checks the incoming DateField value so a record cannot be moved
// into a closed period).
func (p *Panel) checkPeriodLockForRecord(r *web.Request, res *Resource, key any, existing map[string]any, incoming map[string]any, op string) *web.Response {
	if res == nil || res.PeriodLock == nil || res.PeriodLock.DateField == "" || res.PeriodLock.ClosedUntil == nil {
		return nil
	}
	if existing == nil {
		var err error
		existing, err = p.fetchRecordByID(r, res, key, res.SoftDeletes)
		if err != nil {
			return web.Fail(err)
		}
		if existing == nil {
			return nil
		}
	}
	locked, bypassed, cutoff, msg, err := p.isRecordPeriodLocked(r, res, existing)
	if err != nil {
		return web.Fail(err)
	}
	if !locked && incoming != nil {
		if _, hasDate := incoming[res.PeriodLock.DateField]; hasDate {
			locked, bypassed, cutoff, msg, err = p.isRecordPeriodLocked(r, res, incoming)
			if err != nil {
				return web.Fail(err)
			}
		}
	}
	if !locked {
		return nil
	}
	if bypassed {
		p.recordActivityKey(r, res.Slug, key, "period_lock_bypassed", fmt.Sprintf("Bypassed period lock (<= %s) on %s %s #%v", cutoff.Format("2006-01-02"), op, res.SingularLabel, key), nil)
		return nil
	}
	p.recordActivityKey(r, res.Slug, key, "period_lock_blocked", fmt.Sprintf("Blocked %s %s #%v in closed period (<= %s)", op, res.SingularLabel, key, cutoff.Format("2006-01-02")), nil)
	return periodLockResponse(res.PeriodLock.DateField, msg, cutoff)
}

func periodLockResponse(dateField, msg string, cutoff time.Time) *web.Response {
	return web.JSON(map[string]any{
		"code":         "period_locked",
		"closed_until": cutoff.Format("2006-01-02"),
		"error":        msg,
		"errors": map[string]string{
			"_form":   msg,
			dateField: msg,
		},
	}).WithStatus(http.StatusUnprocessableEntity)
}

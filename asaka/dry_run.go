package asaka

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// errDryRunRollback is returned at the end of a dry-run transaction so the database
// always rolls back every write while still executing full validation, authorization,
// hooks, constraints, and SQL statements.
var errDryRunRollback = errors.New("asaka: dry-run transaction rollback")

// DryRunRowDiff summarizes a single record affected by a dry-run operation.
type DryRunRowDiff struct {
	Row    int            `json:"row,omitempty"`
	ID     string         `json:"id,omitempty"`
	Op     string         `json:"op"` // "create" | "update" | "delete" | "action"
	Values map[string]any `json:"values,omitempty"`
}

// DryRunRowError reports a validation error or policy refusal for a single row during dry-run.
type DryRunRowError struct {
	Row     int    `json:"row,omitempty"`
	ID      string `json:"id,omitempty"`
	Status  string `json:"status"` // "error" | "refused" | "skipped"
	Message string `json:"message"`
}

// DryRunReport is the structured preview returned when dry_run=true is supplied
// to Actions, Bulk Actions, CSV Import, or MCP write tools.
type DryRunReport struct {
	DryRun       bool             `json:"dry_run"`
	Operation    string           `json:"operation"`
	Resource     string           `json:"resource"`
	Action       string           `json:"action,omitempty"`
	TargetCount  int              `json:"target_count"`
	WillCreate   int              `json:"will_create"`
	WillUpdate   int              `json:"will_update"`
	WillDelete   int              `json:"will_delete"`
	RefusedCount int              `json:"refused_count"`
	ErrorCount   int              `json:"error_count"`
	Message      string           `json:"message,omitempty"`
	Diffs        []DryRunRowDiff  `json:"diffs"`
	Errors       []DryRunRowError `json:"errors"`
}

func isDryRunQuery(r *web.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("dry_run")))
	return v == "true" || v == "1"
}

// runDryRunTx executes fn inside a real DB transaction and always rolls it back.
func runDryRunTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if runErr := fn(txCtx); runErr != nil {
			return runErr
		}
		return errDryRunRollback
	})
	if errors.Is(err, errDryRunRollback) {
		return nil
	}
	return err
}

func (p *Panel) dryRunHeaderAction(r *web.Request, res *Resource, action *Action, formData map[string]any, operation string) (*DryRunReport, *web.Response) {
	if operation == "" {
		operation = "action"
	}
	report := &DryRunReport{
		DryRun:      true,
		Operation:   operation,
		Resource:    res.Slug,
		Action:      action.Name,
		TargetCount: 1,
		Diffs:       []DryRunRowDiff{},
		Errors:      []DryRunRowError{},
	}
	txBase := p.withRequestTenant(r, r)
	var msg string
	err := runDryRunTx(txBase, func(txCtx context.Context) error {
		tr := r.WithContext(txCtx)
		defer p.tenantChoice.Delete(tr)
		var callErr error
		switch {
		case action.RunWithFormKeys != nil:
			msg, callErr = action.RunWithFormKeys(tr, nil, formData)
		case action.RunKeys != nil:
			msg, callErr = action.RunKeys(tr, nil)
		case action.RunWithForm != nil:
			msg, callErr = action.RunWithForm(tr, nil, formData)
		case action.Run != nil:
			msg, callErr = action.Run(tr, nil)
		}
		return callErr
	})
	if err != nil {
		if resp := actionInputResponse(err); resp != nil {
			return nil, resp
		}
		report.ErrorCount = 1
		report.Errors = append(report.Errors, DryRunRowError{Status: "error", Message: err.Error()})
		return report, nil
	}
	report.WillUpdate = 1
	report.Message = msg
	report.Diffs = append(report.Diffs, DryRunRowDiff{Op: "action", Values: formData})
	return report, nil
}

func (p *Panel) dryRunBulkAction(r *web.Request, res *Resource, action *Action, entries []*bulkEntry, formData map[string]any, operation string) (*DryRunReport, *web.Response) {
	if operation == "" {
		operation = "bulk_action"
	}
	report := &DryRunReport{
		DryRun:      true,
		Operation:   operation,
		Resource:    res.Slug,
		Action:      action.Name,
		TargetCount: len(entries),
		Diffs:       []DryRunRowDiff{},
		Errors:      []DryRunRowError{},
	}

	if err := p.loadBulkRecords(r, res, entries, false, true); err != nil {
		report.ErrorCount = len(entries)
		report.Errors = append(report.Errors, DryRunRowError{Status: "error", Message: err.Error()})
		return report, nil
	}

	var eligible []*bulkEntry
	for _, e := range entries {
		idStr := e.raw
		if idStr == "" && e.key != nil {
			idStr = fmt.Sprint(e.key)
		}
		if e.rec == nil {
			report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "skipped", Message: "Record not found."})
			continue
		}
		if res.Policy.CanUpdateRecord != nil && !res.Policy.AllowsUpdateRecord(r, e.rec) {
			report.RefusedCount++
			report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "refused", Message: "Forbidden by record policy."})
			continue
		}
		if action.Authorize != nil && !action.Authorize(r, e.rec) {
			report.RefusedCount++
			report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "refused", Message: "Forbidden by action policy."})
			continue
		}
		if action.Visible != nil && !action.Visible(e.rec) {
			report.RefusedCount++
			report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "refused", Message: "Action not visible for record."})
			continue
		}
		if action.Disabled != nil && action.Disabled(e.rec) {
			report.RefusedCount++
			report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "refused", Message: "Action is disabled for record."})
			continue
		}
		eligible = append(eligible, e)
	}

	if len(eligible) == 0 {
		return report, nil
	}

	txBase := p.withRequestTenant(r, r)
	var validationResp *web.Response
	err := runDryRunTx(txBase, func(txCtx context.Context) error {
		tr := r.WithContext(txCtx)
		defer p.tenantChoice.Delete(tr)

		if action.Each != nil {
			for _, e := range eligible {
				idStr := e.raw
				if idStr == "" && e.key != nil {
					idStr = fmt.Sprint(e.key)
				}
				rec := res.withoutPolicyColumns(e.rec)
				callErr := action.Each(tr, rec, formData)
				if callErr != nil {
					var rej *RejectError
					if errors.As(callErr, &rej) {
						report.RefusedCount++
						report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "refused", Message: rej.Reason})
					} else {
						report.ErrorCount++
						report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "error", Message: callErr.Error()})
					}
					if action.stopOnFailure && !errors.As(callErr, &rej) {
						break
					}
					continue
				}
				report.WillUpdate++
				report.Diffs = append(report.Diffs, DryRunRowDiff{ID: idStr, Op: "update", Values: formData})
			}
			return nil
		}

		// All-or-nothing Run / RunWithForm: if any row was refused, block the batch.
		if report.RefusedCount > 0 {
			for _, e := range eligible {
				idStr := e.raw
				if idStr == "" && e.key != nil {
					idStr = fmt.Sprint(e.key)
				}
				report.Errors = append(report.Errors, DryRunRowError{ID: idStr, Status: "skipped", Message: "Blocked because another selected row was refused."})
			}
			return nil
		}

		keys := make([]any, 0, len(eligible))
		ids := make([]int64, 0, len(eligible))
		for _, e := range eligible {
			keys = append(keys, e.key)
			if n, ok := e.key.(int64); ok {
				ids = append(ids, n)
			}
		}
		var msg string
		var callErr error
		switch {
		case action.RunWithFormKeys != nil:
			msg, callErr = action.RunWithFormKeys(tr, keys, formData)
		case action.RunKeys != nil:
			msg, callErr = action.RunKeys(tr, keys)
		case action.RunWithForm != nil:
			msg, callErr = action.RunWithForm(tr, ids, formData)
		case action.Run != nil:
			msg, callErr = action.Run(tr, ids)
		}
		if callErr != nil {
			if resp := actionInputResponse(callErr); resp != nil {
				validationResp = resp
				return nil
			}
			report.ErrorCount = len(eligible)
			report.Errors = append(report.Errors, DryRunRowError{Status: "error", Message: callErr.Error()})
			return nil
		}
		report.Message = msg
		report.WillUpdate = len(eligible)
		for _, e := range eligible {
			idStr := e.raw
			if idStr == "" && e.key != nil {
				idStr = fmt.Sprint(e.key)
			}
			report.Diffs = append(report.Diffs, DryRunRowDiff{ID: idStr, Op: "update", Values: formData})
		}
		return nil
	})
	if validationResp != nil {
		return nil, validationResp
	}
	if err != nil {
		report.ErrorCount++
		report.Errors = append(report.Errors, DryRunRowError{Status: "error", Message: err.Error()})
	}
	return report, nil
}

func (p *Panel) dryRunImportCSV(r *web.Request, res *Resource, reader io.Reader) (*DryRunReport, error) {
	report := &DryRunReport{
		DryRun:    true,
		Operation: "csv_import",
		Resource:  res.Slug,
		Diffs:     []DryRunRowDiff{},
		Errors:    []DryRunRowError{},
	}

	csvReader := csv.NewReader(reader)
	headers, err := csvReader.Read()
	if err != nil {
		return nil, err
	}
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\xef\xbb\xbf")
	}
	for i := range headers {
		headers[i] = strings.TrimSpace(headers[i])
	}

	rows, err := csvReader.ReadAll()
	if err != nil {
		return nil, err
	}
	report.TargetCount = len(rows)

	txBase := p.withRequestTenant(r, r)
	if err := runDryRunTx(txBase, func(txCtx context.Context) error {
		conn := db.From(txCtx)
		for rowIdx, record := range rows {
			rowNum := rowIdx + 2 // 1-indexed including header row
			payload := make(map[string]any, len(headers))
			for i, h := range headers {
				if h != "" && i < len(record) {
					payload[h] = record[i]
				}
			}
			if res.Hooks.BeforeCreate != nil {
				var hookErr error
				payload, hookErr = res.Hooks.BeforeCreate(txCtx, payload)
				if hookErr != nil {
					report.ErrorCount++
					report.Errors = append(report.Errors, DryRunRowError{Row: rowNum, Status: "error", Message: hookErr.Error()})
					continue
				}
			}
			cols, placeholders, vals, fieldErrs := extractFieldValuesIn(p.tr(r), res, payload, "create")
			if len(fieldErrs) > 0 {
				var parts []string
				for k, v := range fieldErrs {
					parts = append(parts, fmt.Sprintf("%s: %s", k, v))
				}
				report.ErrorCount++
				report.Errors = append(report.Errors, DryRunRowError{Row: rowNum, Status: "error", Message: strings.Join(parts, "; ")})
				continue
			}
			if uniqueErrs, uErr := p.checkUniqueFields(txCtx, conn, res, cols, vals, 0); uErr != nil {
				report.ErrorCount++
				report.Errors = append(report.Errors, DryRunRowError{Row: rowNum, Status: "error", Message: uErr.Error()})
				continue
			} else if len(uniqueErrs) > 0 {
				var parts []string
				for k, v := range uniqueErrs {
					parts = append(parts, fmt.Sprintf("%s: %s", k, v))
				}
				report.ErrorCount++
				report.Errors = append(report.Errors, DryRunRowError{Row: rowNum, Status: "error", Message: strings.Join(parts, "; ")})
				continue
			}

			cols, placeholders, vals = p.pinTenantColumn(txCtx, res, cols, placeholders, vals)
			now := time.Now()
			cols = append(cols, `"created_at"`, `"updated_at"`)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)+1), fmt.Sprintf("$%d", len(vals)+2))
			vals = append(vals, now, now)

			sqlStr := fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, res.Table, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
			sqlStr, vals = p.Dialect.RewriteSQLWithArgs(sqlStr, vals...)
			// Use a nested savepoint so a DB constraint error on one row never aborts the outer dry-run tx.
			insertErr := db.Transaction(txCtx, func(spCtx context.Context) error {
				_, execErr := db.From(spCtx).ExecContext(spCtx, sqlStr, vals...)
				return execErr
			})
			if insertErr != nil {
				report.ErrorCount++
				report.Errors = append(report.Errors, DryRunRowError{Row: rowNum, Status: "error", Message: insertErr.Error()})
				continue
			}
			report.WillCreate++
			report.Diffs = append(report.Diffs, DryRunRowDiff{Row: rowNum, Op: "create", Values: payload})
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return report, nil
}

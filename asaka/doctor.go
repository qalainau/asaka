package asaka

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
)

// DoctorIssue describes a single schema mismatch between an Asaka Panel definition
// and the live PostgreSQL database schema.
type DoctorIssue struct {
	Severity string `json:"severity"` // "error" or "warning"
	Resource string `json:"resource"`
	Location string `json:"location"` // e.g. "table", "column:order_number", "field:customer_id", "filter:status", "relation:orders"
	Message  string `json:"message"`
}

// Doctor introspects the active PostgreSQL schema via information_schema.columns
// and validates every registered resource, column, field, filter, relation,
// soft-delete, reorder, and tenancy configuration against it.
func (p *Panel) Doctor(ctx context.Context) ([]DoctorIssue, error) {
	qctx, cancel := p.queryCtx(ctx)
	defer cancel()

	rows, err := db.From(ctx).QueryContext(
		qctx,
		`SELECT table_name, column_name FROM information_schema.columns WHERE table_schema = current_schema()`,
	)
	if err != nil {
		return nil, fmt.Errorf("asaka doctor: query information_schema.columns: %w", err)
	}
	defer rows.Close()

	tables := make(map[string]map[string]bool)
	for rows.Next() {
		var tableName, colName string
		if err := rows.Scan(&tableName, &colName); err != nil {
			return nil, fmt.Errorf("asaka doctor: scan column metadata: %w", err)
		}
		if tables[tableName] == nil {
			tables[tableName] = make(map[string]bool)
		}
		tables[tableName][colName] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("asaka doctor: iterate column metadata: %w", err)
	}

	return validatePanelAgainstSchema(p, tables), nil
}

func validatePanelAgainstSchema(p *Panel, tables map[string]map[string]bool) []DoctorIssue {
	if p == nil {
		return nil
	}

	var issues []DoctorIssue
	for _, res := range p.Resources {
		if res == nil {
			continue
		}

		resName := res.Slug
		if resName == "" {
			resName = res.Table
		}

		cols, tableExists := tables[res.Table]
		if res.Table == "" || !tableExists {
			issues = append(issues, DoctorIssue{
				Severity: "error",
				Resource: resName,
				Location: "table",
				Message:  fmt.Sprintf("table %q does not exist in PostgreSQL schema", res.Table),
			})
			continue
		}

		for _, c := range res.Columns {
			loc := "column:" + c.Name
			if !cols[c.Name] {
				issues = append(issues, DoctorIssue{
					Severity: "error",
					Resource: resName,
					Location: loc,
					Message:  fmt.Sprintf("column %q does not exist on table %q", c.Name, res.Table),
				})
			}
			if c.RelationTable != "" {
				relCols, ok := tables[c.RelationTable]
				if !ok {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: loc,
						Message:  fmt.Sprintf("relation table %q does not exist in PostgreSQL schema", c.RelationTable),
					})
				} else if c.RelationLabelCol != "" && !relCols[c.RelationLabelCol] {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: loc,
						Message:  fmt.Sprintf("relation label column %q does not exist on table %q", c.RelationLabelCol, c.RelationTable),
					})
				}
			}
		}

		for _, f := range res.EffectiveFields() {
			if f.SkipSave {
				continue
			}
			loc := "field:" + f.Name
			if !cols[f.Name] {
				issues = append(issues, DoctorIssue{
					Severity: "error",
					Resource: resName,
					Location: loc,
					Message:  fmt.Sprintf("column %q does not exist on table %q", f.Name, res.Table),
				})
			}
			if f.RelationTable != "" {
				relCols, ok := tables[f.RelationTable]
				if !ok {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: loc,
						Message:  fmt.Sprintf("relation table %q does not exist in PostgreSQL schema", f.RelationTable),
					})
				} else if f.RelationLabelCol != "" && !relCols[f.RelationLabelCol] {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: loc,
						Message:  fmt.Sprintf("relation label column %q does not exist on table %q", f.RelationLabelCol, f.RelationTable),
					})
				}
			}
		}

		for _, f := range res.Filters {
			switch f.Type {
			case "", "select", "date_range", "number_range", "ternary":
				if !cols[f.Name] {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: "filter:" + f.Name,
						Message:  fmt.Sprintf("filter column %q does not exist on table %q", f.Name, res.Table),
					})
				}
			case "query_builder":
				for _, c := range f.Constraints {
					if !cols[c.Name] {
						issues = append(issues, DoctorIssue{
							Severity: "error",
							Resource: resName,
							Location: "filter:" + f.Name + "." + c.Name,
							Message:  fmt.Sprintf("query builder constraint column %q does not exist on table %q", c.Name, res.Table),
						})
					}
				}
			}
		}

		if res.SoftDeletes && !cols["deleted_at"] {
			issues = append(issues, DoctorIssue{
				Severity: "error",
				Resource: resName,
				Location: "soft_deletes",
				Message:  fmt.Sprintf("SoftDeletes is enabled, but column \"deleted_at\" does not exist on table %q", res.Table),
			})
		}

		if res.ReorderColumn != "" && !cols[res.ReorderColumn] {
			issues = append(issues, DoctorIssue{
				Severity: "error",
				Resource: resName,
				Location: "reorder_column",
				Message:  fmt.Sprintf("reorder column %q does not exist on table %q", res.ReorderColumn, res.Table),
			})
		}

		if p.TenantColumn != "" && !res.SkipTenant && !cols[p.TenantColumn] {
			issues = append(issues, DoctorIssue{
				Severity: "error",
				Resource: resName,
				Location: "tenant_column",
				Message:  fmt.Sprintf("tenant column %q does not exist on table %q", p.TenantColumn, res.Table),
			})
		}

		for _, rel := range res.Relations {
			relLoc := "relation:" + rel.Slug
			relCols, relTableExists := tables[rel.Table]
			if rel.Table == "" || !relTableExists {
				issues = append(issues, DoctorIssue{
					Severity: "error",
					Resource: resName,
					Location: relLoc,
					Message:  fmt.Sprintf("relation table %q does not exist in PostgreSQL schema", rel.Table),
				})
			}

			if rel.isHasMany() {
				for _, child := range p.resourcesForTable(rel.Table, res.Slug) {
					if gap := tabGap(child, &rel); len(gap) > 0 && (rel.Resource == "" || rel.Resource == child.Slug) {
						issues = append(issues, DoctorIssue{
							Severity: "warning",
							Resource: resName,
							Location: relLoc,
							Message:  fmt.Sprintf("the tab writes by SQL, not through Resource %q, because %v are no column of its Model", child.Slug, gap),
						})
						break
					}
				}
			}

			if rel.Type == "belongs_to_many" {
				pivotCols, pivotExists := tables[rel.PivotTable]
				if rel.PivotTable == "" || !pivotExists {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: relLoc,
						Message:  fmt.Sprintf("pivot table %q does not exist in PostgreSQL schema", rel.PivotTable),
					})
				} else {
					if rel.ParentPivotKey == "" || !pivotCols[rel.ParentPivotKey] {
						issues = append(issues, DoctorIssue{
							Severity: "error",
							Resource: resName,
							Location: relLoc,
							Message:  fmt.Sprintf("parent pivot key %q does not exist on pivot table %q", rel.ParentPivotKey, rel.PivotTable),
						})
					}
					if rel.RelatedPivotKey == "" || !pivotCols[rel.RelatedPivotKey] {
						issues = append(issues, DoctorIssue{
							Severity: "error",
							Resource: resName,
							Location: relLoc,
							Message:  fmt.Sprintf("related pivot key %q does not exist on pivot table %q", rel.RelatedPivotKey, rel.PivotTable),
						})
					}
				}
			} else if relTableExists {
				if rel.ForeignKey == "" || !relCols[rel.ForeignKey] {
					issues = append(issues, DoctorIssue{
						Severity: "error",
						Resource: resName,
						Location: relLoc,
						Message:  fmt.Sprintf("foreign key %q does not exist on relation table %q", rel.ForeignKey, rel.Table),
					})
				}
			}

			if relTableExists {
				for _, c := range rel.Columns {
					if !relCols[c.Name] {
						issues = append(issues, DoctorIssue{
							Severity: "error",
							Resource: resName,
							Location: relLoc + ".column:" + c.Name,
							Message:  fmt.Sprintf("column %q does not exist on relation table %q", c.Name, rel.Table),
						})
					}
				}
				for _, f := range rel.EffectiveFields() {
					if f.SkipSave {
						continue
					}
					if !relCols[f.Name] {
						issues = append(issues, DoctorIssue{
							Severity: "error",
							Resource: resName,
							Location: relLoc + ".field:" + f.Name,
							Message:  fmt.Sprintf("column %q does not exist on relation table %q", f.Name, rel.Table),
						})
					}
				}
			}
		}
	}

	return issues
}

// FormatDoctorReport formats a list of DoctorIssues into a crisp human-readable report.
func FormatDoctorReport(issues []DoctorIssue) string {
	if len(issues) == 0 {
		return "✓ All Asaka resources match the PostgreSQL schema."
	}

	var b strings.Builder
	for i, issue := range issues {
		if i > 0 {
			b.WriteByte('\n')
		}
		tag := "ERROR"
		if strings.EqualFold(issue.Severity, "warning") {
			tag = "WARN"
		}
		fmt.Fprintf(&b, "- [%s] %s (%s): %s", tag, issue.Resource, issue.Location, issue.Message)
	}
	return b.String()
}

// DoctorNotes returns plain-language notes that are not schema errors: the
// resources whose edits skip the app's model hooks and events (no Model), and
// an activity_logs table that cannot record changes. It does not affect Doctor.
func (p *Panel) DoctorNotes(ctx context.Context) []string {
	logs, changes := false, false
	if p.EnableActivityLog || p.recordHistory {
		func() {
			defer func() { _ = recover() }()
			conn := db.From(ctx)
			if conn == nil {
				return
			}
			for _, probe := range []struct {
				q   string
				set *bool
			}{{`SELECT 1 FROM "activity_logs" WHERE 1=0`, &logs}, {`SELECT "changes" FROM "activity_logs" WHERE 1=0`, &changes}} {
				q, _ := p.Dialect.RewriteSQLWithArgs(probe.q)
				rows, err := conn.QueryContext(ctx, q)
				if err != nil {
					return
				}
				_ = rows.Close()
				*probe.set = true
			}
		}()
	}
	notes := modelNotes(p, logs, changes)
	if p.recordHistory && !changes {
		notes = append(notes, `WithRecordHistory is enabled but activity_logs has no "changes" column; record history is unavailable`)
	}
	if p.NotificationRecipient == nil && !p.hasNotificationAccounts() {
		notes = append(notes, "panel has no NotificationRecipient (WithNotificationRecipient), so its bell shows only notifications for everyone; asaka.Bell messages sent to a user will not show there")
	}
	return notes
}

func modelNotes(p *Panel, activityLogs, hasChanges bool) []string {
	var notes []string
	bound := false
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		if res.Model != nil {
			bound = true
			continue
		}
		name := res.Slug
		if name == "" {
			name = res.Table
		}
		notes = append(notes, fmt.Sprintf("resource %q: editing this resource does not run the app's model hooks and events; set Resource.Model to bind it to a model", name))
	}
	if bound && activityLogs && !hasChanges {
		notes = append(notes, `activity_logs has no "changes" column, so edits of model resources are logged without their old and new values; add a nullable text or json column named changes`)
	}
	return notes
}

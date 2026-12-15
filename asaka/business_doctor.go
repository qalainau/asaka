package asaka

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// BusinessRule declares a business-domain anomaly check (e.g. "overdue unpaid invoices",
// "negative inventory", "approvals pending > 7 days") evaluated on demand, via scheduled
// tasks, on the Dashboard, or via the `asaka:doctor` CLI.
type BusinessRule struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Severity    string `json:"severity,omitempty"` // "error" | "warning" (default) | "info"
	Resource    string `json:"resource,omitempty"` // Resource slug; auto-filled when defined on Resource.BusinessRules
	SampleLimit int    `json:"-"`                  // Max sample record links returned (default 10)
	// WhereSQL is a SQL condition on the Resource's table (e.g. `"stock" < 0`).
	// Tenant scoping and SoftDeletes are applied automatically.
	WhereSQL  string `json:"-"`
	WhereArgs []any  `json:"-"`
	// Evaluate runs custom Go logic for cross-table or workflow checks.
	Evaluate func(ctx context.Context, p *Panel) ([]BusinessAnomalyRecord, error) `json:"-"`
	// Notify sends a panel/SSE notification whenever Count > 0.
	Notify bool `json:"-"`
}

// BusinessAnomalyRecord identifies a single anomalous record with a direct link to its admin page.
type BusinessAnomalyRecord struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	URL   string `json:"url"`
}

// BusinessRuleResult is the evaluation output of one BusinessRule.
type BusinessRuleResult struct {
	Key         string                  `json:"key"`
	Label       string                  `json:"label"`
	Description string                  `json:"description,omitempty"`
	Severity    string                  `json:"severity"`
	Resource    string                  `json:"resource,omitempty"`
	Count       int                     `json:"count"`
	Records     []BusinessAnomalyRecord `json:"records"`
	ListURL     string                  `json:"list_url,omitempty"`
}

// WithBusinessRules registers panel-wide declarative Business Doctor rules.
func (p *Panel) WithBusinessRules(rules ...BusinessRule) *Panel {
	p.BusinessRules = append(p.BusinessRules, rules...)
	return p
}

func (p *Panel) allBusinessRules() []BusinessRule {
	var out []BusinessRule
	out = append(out, p.BusinessRules...)
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for _, rule := range res.BusinessRules {
			if rule.Resource == "" {
				rule.Resource = res.Slug
			}
			out = append(out, rule)
		}
	}
	return out
}

func (p *Panel) resourceBySlug(slug string) *Resource {
	for _, res := range p.Resources {
		if res != nil && res.Slug == slug {
			return res
		}
	}
	return nil
}

// RunBusinessDoctor evaluates every declared BusinessRule (respecting tenant scope
// and soft deletes) and returns structured findings with record links.
func (p *Panel) RunBusinessDoctor(ctx context.Context) ([]BusinessRuleResult, error) {
	rules := p.allBusinessRules()
	results := make([]BusinessRuleResult, 0, len(rules))
	for _, rule := range rules {
		sev := rule.Severity
		if sev == "" {
			sev = "warning"
		}
		limit := rule.SampleLimit
		if limit <= 0 {
			limit = 10
		}
		resResult := BusinessRuleResult{
			Key:         rule.Key,
			Label:       rule.Label,
			Description: rule.Description,
			Severity:    sev,
			Resource:    rule.Resource,
			Records:     []BusinessAnomalyRecord{},
		}
		if rule.Resource != "" {
			resResult.ListURL = fmt.Sprintf("%s/%s", p.Prefix, rule.Resource)
		}

		if rule.Evaluate != nil {
			recs, err := rule.Evaluate(ctx, p)
			if err != nil {
				return nil, fmt.Errorf("asaka business doctor rule %q: %w", rule.Key, err)
			}
			resResult.Count = len(recs)
			if len(recs) > limit {
				resResult.Records = recs[:limit]
			} else if recs != nil {
				resResult.Records = recs
			}
		} else if rule.WhereSQL != "" && rule.Resource != "" {
			res := p.resourceBySlug(rule.Resource)
			if res == nil || res.Table == "" {
				continue
			}
			count, recs, err := p.evalSQLBusinessRule(ctx, res, rule, limit)
			if err != nil {
				return nil, fmt.Errorf("asaka business doctor rule %q: %w", rule.Key, err)
			}
			resResult.Count = count
			resResult.Records = recs
		}

		if rule.Notify && resResult.Count > 0 {
			title := fmt.Sprintf("%s (%d)", rule.Label, resResult.Count)
			note := Notify(title)
			tone := "warning"
			if sev == "error" {
				note = note.Danger()
				tone = "danger"
			} else {
				note = note.Warning()
			}
			if resResult.ListURL != "" {
				note = note.WithAction("Inspect", resResult.ListURL)
			}
			_ = note.SendToDatabase(ctx, "")
			_ = p.DispatchExternalNotification(ctx, ExternalMessage{
				Title:   title,
				Body:    rule.Description,
				Tone:    tone,
				URL:     resResult.ListURL,
				Channel: "business_doctor",
				Fields: map[string]string{
					"Rule":     rule.Key,
					"Severity": sev,
					"Count":    fmt.Sprintf("%d", resResult.Count),
				},
			})
		}

		results = append(results, resResult)
	}
	return results, nil
}

func (p *Panel) evalSQLBusinessRule(ctx context.Context, res *Resource, rule BusinessRule, limit int) (int, []BusinessAnomalyRecord, error) {
	conn := db.From(ctx)
	if conn == nil {
		return 0, nil, fmt.Errorf("no active database connection in context")
	}
	whereParts := []string{"(" + rule.WhereSQL + ")"}
	args := append([]any{}, rule.WhereArgs...)
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendTenantWhere(ctx, res, "", whereParts, args, len(args)+1)
	whereSQL := strings.Join(whereParts, " AND ")

	countSQL := fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE %s`, res.Table, whereSQL)
	countSQL, countArgs := p.Dialect.RewriteSQLWithArgs(countSQL, args...)
	var count int
	if err := conn.QueryRowContext(ctx, countSQL, countArgs...).Scan(&count); err != nil {
		return 0, nil, err
	}
	if count == 0 {
		return 0, []BusinessAnomalyRecord{}, nil
	}

	sampleSQL := fmt.Sprintf(`SELECT "id" FROM "%s" WHERE %s ORDER BY "id" DESC LIMIT %d`, res.Table, whereSQL, limit)
	sampleSQL, sampleArgs := p.Dialect.RewriteSQLWithArgs(sampleSQL, args...)
	rows, err := conn.QueryContext(ctx, sampleSQL, sampleArgs...)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()

	records := make([]BusinessAnomalyRecord, 0, min(count, limit))
	for rows.Next() {
		var id any
		if err := rows.Scan(&id); err != nil {
			return 0, nil, err
		}
		idStr := fmt.Sprint(id)
		records = append(records, BusinessAnomalyRecord{
			ID:    idStr,
			Label: fmt.Sprintf("%s #%s", res.SingularLabel, idStr),
			URL:   fmt.Sprintf("%s/%s/%s", p.Prefix, res.Slug, idStr),
		})
	}
	return count, records, rows.Err()
}

func (p *Panel) handleBusinessDoctor(r *web.Request) *web.Response {
	results, err := p.RunBusinessDoctor(r)
	if err != nil {
		return web.Fail(err)
	}
	totalAnomalies := 0
	for _, res := range results {
		totalAnomalies += res.Count
	}
	return web.JSON(map[string]any{
		"total_anomalies": totalAnomalies,
		"rules":           results,
	})
}

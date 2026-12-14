package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/web"
)

// StructuredViewQuery is a typed, allowlist-validated list query generated from
// natural language without ever producing raw SQL.
type StructuredViewQuery struct {
	Search        string            `json:"search,omitempty"`
	Filters       map[string]string `json:"filters,omitempty"`
	Sort          string            `json:"sort,omitempty"`
	Dir           string            `json:"dir,omitempty"`
	Group         string            `json:"group,omitempty"`
	Tab           string            `json:"tab,omitempty"`
	Summary       []string          `json:"summary,omitempty"`
	QueryParams   map[string]string `json:"query_params"`
	URL           string            `json:"url"`
	SuggestedName string            `json:"suggested_name"`
	Rejected      []string          `json:"rejected,omitempty"`
}

// SanitizeStructuredViewQuery strictly filters raw against the permitted columns,
// filters, option values, groups, tabs, and summaries of res (already filtered by
// VisibleFor via requestResource). Unknown or unauthorized references are dropped
// and recorded in Rejected.
func SanitizeStructuredViewQuery(prefix string, res *Resource, raw StructuredViewQuery) StructuredViewQuery {
	out := StructuredViewQuery{
		Filters:       map[string]string{},
		QueryParams:   map[string]string{},
		SuggestedName: strings.TrimSpace(raw.SuggestedName),
	}

	if s := strings.TrimSpace(raw.Search); s != "" {
		out.Search = s
		out.QueryParams["search"] = s
	}

	allowedFilters := map[string]Filter{}
	for _, f := range res.EffectiveFilters() {
		key := "filter_" + f.Name
		switch f.Type {
		case "date_range":
			allowedFilters[key+"_from"] = f
			allowedFilters[key+"_to"] = f
		case "number_range":
			allowedFilters[key+"_min"] = f
			allowedFilters[key+"_max"] = f
		default:
			allowedFilters[key] = f
		}
	}

	for k, v := range raw.Filters {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		key := k
		if !strings.HasPrefix(key, "filter_") {
			key = "filter_" + key
		}
		f, ok := allowedFilters[key]
		if !ok {
			out.Rejected = append(out.Rejected, "filter:"+k)
			continue
		}
		if (f.Type == "" || f.Type == "select") && len(f.Options) > 0 {
			matched := false
			for _, opt := range f.Options {
				if opt.Value == v {
					matched = true
					break
				}
			}
			if !matched {
				out.Rejected = append(out.Rejected, fmt.Sprintf("filter:%s=%s", k, v))
				continue
			}
		}
		out.Filters[key] = v
		out.QueryParams[key] = v
	}
	if len(out.Filters) == 0 {
		out.Filters = nil
	}

	if sortCol := strings.TrimSpace(raw.Sort); sortCol != "" {
		sortable := false
		for _, c := range res.Columns {
			if c.Sortable && c.Name == sortCol {
				sortable = true
				break
			}
		}
		if sortable {
			out.Sort = sortCol
			out.QueryParams["sort"] = sortCol
			dir := strings.ToLower(strings.TrimSpace(raw.Dir))
			if dir != "asc" && dir != "desc" {
				dir = "desc"
			}
			out.Dir = dir
			out.QueryParams["dir"] = dir
		} else {
			out.Rejected = append(out.Rejected, "sort:"+sortCol)
		}
	}

	if grp := strings.TrimSpace(raw.Group); grp != "" {
		ok := false
		for _, g := range res.Groups {
			if g.Column == grp {
				ok = true
				break
			}
		}
		if ok {
			out.Group = grp
			out.QueryParams["group"] = grp
		} else {
			out.Rejected = append(out.Rejected, "group:"+grp)
		}
	}

	if tab := strings.TrimSpace(raw.Tab); tab != "" {
		ok := false
		for _, t := range res.Tabs {
			if t.Key == tab {
				ok = true
				break
			}
		}
		if ok {
			out.Tab = tab
			out.QueryParams["tab"] = tab
		} else {
			out.Rejected = append(out.Rejected, "tab:"+tab)
		}
	}

	if len(raw.Summary) > 0 {
		for _, col := range raw.Summary {
			ok := false
			for _, c := range res.Columns {
				if c.Name == col && c.Summarize != "" {
					ok = true
					break
				}
			}
			if ok {
				out.Summary = append(out.Summary, col)
			} else {
				out.Rejected = append(out.Rejected, "summary:"+col)
			}
		}
	}

	out.QueryParams, _ = sanitizeSavedView(res, out.QueryParams, nil)
	out.URL = buildStructuredViewURL(prefix, res.Slug, out.QueryParams)
	if out.SuggestedName == "" {
		out.SuggestedName = res.Label + " View"
	}
	if len(out.Rejected) > 0 {
		slices.Sort(out.Rejected)
	}
	return out
}

var (
	reNumMin = regexp.MustCompile(`(?i)(?:>=|over|above|min\s*|以上)\s*([0-9]+(?:\.[0-9]+)?)|([0-9]+(?:\.[0-9]+)?)\s*(?:以上|円以上)`)
	reNumMax = regexp.MustCompile(`(?i)(?:<=|under|below|max\s*|未満|以下)\s*([0-9]+(?:\.[0-9]+)?)|([0-9]+(?:\.[0-9]+)?)\s*(?:未満|以下|円未満|円以下)`)
)

// parseNaturalLanguageViewQuery deterministically extracts structured filters,
// date ranges, numeric ranges, sort, group, and tab from EN/JA prompts using only
// the Resource's declared metadata.
func parseNaturalLanguageViewQuery(res *Resource, prompt string, now time.Time) StructuredViewQuery {
	lower := strings.ToLower(prompt)
	q := StructuredViewQuery{
		Filters:       map[string]string{},
		SuggestedName: truncateViewName(prompt, 48),
	}

	// 1. Match declared tabs.
	for _, tab := range res.Tabs {
		if strings.Contains(lower, strings.ToLower(tab.Key)) || (tab.Label != "" && strings.Contains(lower, strings.ToLower(tab.Label))) {
			q.Tab = tab.Key
			break
		}
	}

	// 2. Match declared filters.
	for _, f := range res.EffectiveFilters() {
		key := "filter_" + f.Name
		switch f.Type {
		case "", "select":
			for _, opt := range f.Options {
				valL := strings.ToLower(opt.Value)
				lblL := strings.ToLower(opt.Label)
				if (valL != "" && strings.Contains(lower, valL)) || (lblL != "" && strings.Contains(lower, lblL)) {
					q.Filters[key] = opt.Value
					break
				}
			}
		case "date_range":
			if strings.Contains(prompt, "先月") || strings.Contains(lower, "last month") {
				firstOfThisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
				firstOfLastMonth := firstOfThisMonth.AddDate(0, -1, 0)
				lastOfLastMonth := firstOfThisMonth.AddDate(0, 0, -1)
				q.Filters[key+"_from"] = firstOfLastMonth.Format("2006-01-02")
				q.Filters[key+"_to"] = lastOfLastMonth.Format("2006-01-02")
			} else if strings.Contains(prompt, "今月") || strings.Contains(lower, "this month") {
				firstOfThisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
				q.Filters[key+"_from"] = firstOfThisMonth.Format("2006-01-02")
				q.Filters[key+"_to"] = now.Format("2006-01-02")
			}
		case "number_range":
			if m := reNumMin.FindStringSubmatch(prompt); len(m) > 0 {
				num := m[1]
				if num == "" {
					num = m[2]
				}
				if num != "" {
					q.Filters[key+"_min"] = num
				}
			}
			if m := reNumMax.FindStringSubmatch(prompt); len(m) > 0 {
				num := m[1]
				if num == "" {
					num = m[2]
				}
				if num != "" {
					q.Filters[key+"_max"] = num
				}
			}
		case "ternary":
			if strings.Contains(lower, strings.ToLower(f.TrueLabel)) {
				q.Filters[key] = "true"
			} else if strings.Contains(lower, strings.ToLower(f.FalseLabel)) {
				q.Filters[key] = "false"
			}
		}
	}

	// 3. Match sortable column + direction.
	for _, c := range res.Columns {
		if !c.Sortable {
			continue
		}
		nameL := strings.ToLower(c.Name)
		labelL := strings.ToLower(c.Label)
		matched := strings.Contains(lower, nameL) || (labelL != "" && strings.Contains(lower, labelL))
		if !matched && (nameL == "amount" || nameL == "total" || nameL == "price") && strings.Contains(prompt, "金額") {
			matched = true
		}
		if matched && (strings.Contains(prompt, "順") || strings.Contains(lower, "sort") || strings.Contains(lower, "order") || strings.Contains(lower, "desc") || strings.Contains(lower, "asc")) {
			q.Sort = c.Name
			q.Dir = "desc"
			if strings.Contains(lower, "asc") || strings.Contains(prompt, "昇順") || strings.Contains(prompt, "安い順") || strings.Contains(prompt, "古い順") {
				q.Dir = "asc"
			}
			break
		}
	}

	// 4. Match declared groups.
	for _, g := range res.Groups {
		if (strings.Contains(lower, "group") || strings.Contains(prompt, "ごと") || strings.Contains(prompt, "別")) &&
			(strings.Contains(lower, strings.ToLower(g.Column)) || strings.Contains(lower, strings.ToLower(g.Label))) {
			q.Group = g.Column
			break
		}
	}

	// 5. Collect summaries if requested.
	if strings.Contains(lower, "sum") || strings.Contains(lower, "total") || strings.Contains(prompt, "合計") || strings.Contains(prompt, "集計") {
		for _, c := range res.Columns {
			if c.Summarize != "" {
				q.Summary = append(q.Summary, c.Name)
			}
		}
	}

	return q
}

func truncateViewName(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// BuildSafeViewQueryFromPrompt converts a natural language prompt into a
// SanitizeStructuredViewQuery. When an AssistantModel is configured, it uses the
// model with an allowlisted schema description and falls back to the deterministic
// parser; in all cases output passes through SanitizeStructuredViewQuery.
func BuildSafeViewQueryFromPrompt(ctx context.Context, p *Panel, res *Resource, prompt string) StructuredViewQuery {
	if p != nil && p.assistant != nil && p.assistant.Model != nil {
		if raw, ok := tryLLMViewQuery(ctx, p.assistant.Model, res, prompt); ok {
			return SanitizeStructuredViewQuery(p.Prefix, res, raw)
		}
	}
	prefix := ""
	if p != nil {
		prefix = p.Prefix
	}
	raw := parseNaturalLanguageViewQuery(res, prompt, time.Now())
	return SanitizeStructuredViewQuery(prefix, res, raw)
}

func tryLLMViewQuery(ctx context.Context, model AssistantModel, res *Resource, prompt string) (StructuredViewQuery, bool) {
	var zero StructuredViewQuery
	schemaDesc, _ := json.Marshal(map[string]any{
		"resource": res.Slug,
		"filters":  res.EffectiveFilters(),
		"sortable": sortableColumnNames(res),
		"groups":   res.Groups,
		"tabs":     res.Tabs,
	})
	sys := "Convert the user's natural language request into a JSON object matching " +
		`{"search":"","filters":{},"sort":"","dir":"asc|desc","group":"","tab":"","summary":[],"suggested_name":""}. ` +
		"NEVER write SQL. Use ONLY the allowed filters, sortable columns, groups, and tabs from: " + string(schemaDesc)
	reply, err := model.Respond(ctx, AssistantRequest{
		System:   sys,
		Messages: []AssistantMessage{{Role: "user", Text: prompt}},
	})
	if err != nil || strings.TrimSpace(reply.Text) == "" {
		return zero, false
	}
	text := strings.TrimSpace(reply.Text)
	if start := strings.IndexByte(text, '{'); start >= 0 {
		if end := strings.LastIndexByte(text, '}'); end > start {
			text = text[start : end+1]
		}
	}
	var parsed StructuredViewQuery
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return zero, false
	}
	return parsed, true
}

func sortableColumnNames(res *Resource) []string {
	var out []string
	for _, c := range res.Columns {
		if c.Sortable {
			out = append(out, c.Name)
		}
	}
	return out
}

func (p *Panel) handleAISavedView(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	if p.tenantUnknown(r, res) {
		return web.Abort(http.StatusForbidden)
	}
	var body struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Prompt) == "" {
		return web.JSON(map[string]any{"errors": map[string]string{"prompt": "Prompt is required."}}).WithStatus(http.StatusUnprocessableEntity)
	}
	result := BuildSafeViewQueryFromPrompt(r, p, res, body.Prompt)
	return web.JSON(result)
}

func buildStructuredViewURL(prefix, slug string, query map[string]string) string {
	base := fmt.Sprintf("%s/%s", prefix, slug)
	if len(query) == 0 {
		return base
	}
	vals := url.Values{}
	for k, v := range query {
		vals.Set(k, v)
	}
	return base + "?" + vals.Encode()
}

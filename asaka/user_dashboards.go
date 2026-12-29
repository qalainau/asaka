package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

const (
	maxUserDashboardsPerUser = 50
	maxUserDashboardWidgets  = 24
	maxUserDashboardGroups   = 12
)

// WithUserDashboards enables self-service dashboards that users build from
// resources they can view and optionally share with others in the same tenant.
func (p *Panel) WithUserDashboards(enabled bool) *Panel {
	p.userDashboards = enabled
	return p
}

// UserDashboard represents a user-created dashboard definition.
type UserDashboard struct {
	ID        int64                 `json:"id"`
	PanelID   string                `json:"panel_id,omitempty"`
	TenantKey string                `json:"tenant_key,omitempty"`
	OwnerID   string                `json:"owner_id"`
	Name      string                `json:"name"`
	Shared    bool                  `json:"shared"`
	Mine      bool                  `json:"mine"`
	Widgets   []UserDashboardWidget `json:"widgets"`
	CreatedAt string                `json:"created_at,omitempty"`
	UpdatedAt string                `json:"updated_at,omitempty"`
}

// UserDashboardWidget configures a single user-built widget on a UserDashboard.
type UserDashboardWidget struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Type       string `json:"type"`                  // stat, line, bar, table
	Resource   string `json:"resource"`              // resource slug
	Metric     string `json:"metric"`                // count, sum, avg, min, max
	Column     string `json:"column,omitempty"`      // required for sum/avg/min/max
	DateColumn string `json:"date_column,omitempty"` // required for line or days window
	Interval   string `json:"interval,omitempty"`    // day, week, month
	Days       int    `json:"days,omitempty"`        // rolling window in days (0 = all time)
	GroupBy    string `json:"group_by,omitempty"`    // column for bar/table breakdown (top 12)
	Tab        string `json:"tab,omitempty"`         // optional resource TableTab key
	Width      string `json:"width,omitempty"`       // half, full
}

// UserDashboardWidgetResult is the evaluated output of one UserDashboardWidget.
type UserDashboardWidgetResult struct {
	ID       string           `json:"id"`
	Label    string           `json:"label"`
	Type     string           `json:"type"`
	Width    string           `json:"width"`
	Currency string           `json:"currency,omitempty"`
	Hidden   bool             `json:"hidden,omitempty"`
	Error    string           `json:"error,omitempty"`
	Value    *float64         `json:"value,omitempty"`
	Previous *float64         `json:"previous,omitempty"`
	Series   []map[string]any `json:"series,omitempty"`
}

func userDashboardsDDL(d Dialect) []string {
	switch d.Normalized() {
	case DialectMySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_user_dashboards (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				panel_id VARCHAR(120) NOT NULL,
				tenant_key VARCHAR(120) NOT NULL DEFAULT '',
				owner_id VARCHAR(120) NOT NULL,
				name VARCHAR(160) NOT NULL,
				shared TINYINT(1) NOT NULL DEFAULT 0,
				widgets_json LONGTEXT NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				INDEX idx_asaka_ud_scope (panel_id, tenant_key, owner_id)
			)`,
		}
	case DialectSQLite:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_user_dashboards (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				panel_id TEXT NOT NULL,
				tenant_key TEXT NOT NULL DEFAULT '',
				owner_id TEXT NOT NULL,
				name TEXT NOT NULL,
				shared INTEGER NOT NULL DEFAULT 0,
				widgets_json TEXT NOT NULL,
				created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
			)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_ud_scope ON asaka_user_dashboards (panel_id, tenant_key, owner_id)`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_user_dashboards (
				id BIGSERIAL PRIMARY KEY,
				panel_id TEXT NOT NULL,
				tenant_key TEXT NOT NULL DEFAULT '',
				owner_id TEXT NOT NULL,
				name TEXT NOT NULL,
				shared BOOLEAN NOT NULL DEFAULT FALSE,
				widgets_json TEXT NOT NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_ud_scope ON asaka_user_dashboards (panel_id, tenant_key, owner_id)`,
		}
	}
}

func ensureUserDashboardsTable(ctx context.Context, conn *db.DB, d Dialect) error {
	if conn == nil {
		return nil
	}
	for _, stmt := range userDashboardsDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func validateUserDashboardSpec(name string, widgets []UserDashboardWidget) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("dashboard name is required")
	}
	if len(name) > 160 {
		return errors.New("dashboard name is too long (max 160 characters)")
	}
	if len(widgets) > maxUserDashboardWidgets {
		return fmt.Errorf("a dashboard may hold at most %d widgets", maxUserDashboardWidgets)
	}
	for i, w := range widgets {
		switch w.Type {
		case "stat", "line", "bar", "table":
		default:
			return fmt.Errorf("widget %d: unknown type %q (want stat, line, bar, or table)", i+1, w.Type)
		}
		switch w.Metric {
		case "", "count", "sum", "avg", "min", "max":
		default:
			return fmt.Errorf("widget %d: unknown metric %q", i+1, w.Metric)
		}
		if strings.TrimSpace(w.Resource) == "" {
			return fmt.Errorf("widget %d: resource is required", i+1)
		}
	}
	return nil
}

// CreateUserDashboard programmatically creates a dashboard (e.g., from a seeder).
func CreateUserDashboard(ctx context.Context, panelID, tenantKey, ownerID string, dash UserDashboard) (int64, error) {
	conn := db.From(ctx)
	if conn == nil {
		return 0, errors.New("asaka: no database connection in context")
	}
	if err := validateUserDashboardSpec(dash.Name, dash.Widgets); err != nil {
		return 0, err
	}
	d := dialectOf(conn)
	if err := ensureUserDashboardsTable(ctx, conn, d); err != nil {
		return 0, err
	}
	raw, err := json.Marshal(dash.Widgets)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	ins := `INSERT INTO asaka_user_dashboards ("panel_id", "tenant_key", "owner_id", "name", "shared", "widgets_json", "created_at", "updated_at") VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	return insertReturningID(ctx, conn, d, ins, panelID, tenantKey, ownerID, strings.TrimSpace(dash.Name), dash.Shared, string(raw), now, now)
}

func (p *Panel) userDashboardOwner(r *web.Request) string {
	if r == nil {
		return ""
	}
	if id := auth.ID(r); id != "" {
		return id
	}
	if p.NotificationRecipient != nil {
		if id := strings.TrimSpace(p.NotificationRecipient(r)); id != "" {
			return id
		}
	}
	return "default"
}

func (p *Panel) userDashboardTenant(r *web.Request) string {
	if p.Tenancy != nil {
		if id, ok := p.currentTenantID(r); ok && id != "" {
			return id
		}
	}
	return ""
}

func (p *Panel) listUserDashboards(r *web.Request) ([]UserDashboard, error) {
	conn := db.From(r)
	if conn == nil {
		return nil, nil
	}
	if err := ensureUserDashboardsTable(r, conn, p.Dialect); err != nil {
		return nil, err
	}
	owner := p.userDashboardOwner(r)
	tKey := p.userDashboardTenant(r)
	q, args := p.Dialect.RewriteSQLWithArgs(
		`SELECT "id", "owner_id", "name", "shared", "widgets_json" FROM asaka_user_dashboards WHERE "panel_id" = $1 AND "tenant_key" = $2 AND ("owner_id" = $3 OR "shared" = TRUE) ORDER BY "id" ASC`,
		p.idKey(), tKey, owner,
	)
	rows, err := conn.QueryContext(r, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []UserDashboard
	for rows.Next() {
		var d UserDashboard
		var raw string
		if err := rows.Scan(&d.ID, &d.OwnerID, &d.Name, &d.Shared, &raw); err != nil {
			return nil, err
		}
		d.PanelID = p.idKey()
		d.TenantKey = tKey
		d.Mine = d.OwnerID == owner
		_ = json.Unmarshal([]byte(raw), &d.Widgets)
		if d.Widgets == nil {
			d.Widgets = []UserDashboardWidget{}
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (p *Panel) userDashboardCatalog(r *web.Request) []map[string]any {
	var catalog []map[string]any
	for _, base := range p.Resources {
		if base == nil {
			continue
		}
		res := p.requestResource(r, base)
		if !res.Policy.AllowsView(r) {
			continue
		}
		var numCols, dateCols, groupCols []map[string]any
		for _, c := range res.Columns {
			entry := map[string]any{"name": c.Name, "label": p.tr(r).L(c.Label), "type": c.Type, "currency": c.Currency}
			switch c.Type {
			case "money":
				numCols = append(numCols, entry)
			case "date":
				dateCols = append(dateCols, entry)
			case "text", "badge", "belongs_to", "boolean":
				groupCols = append(groupCols, entry)
			}
		}
		for _, f := range res.EffectiveFields() {
			if f.Type == "number" {
				// Include numeric columns that appear on the table.
				for _, c := range res.Columns {
					if c.Name == f.Name && c.Type != "money" {
						numCols = append(numCols, map[string]any{"name": c.Name, "label": p.tr(r).L(c.Label), "type": "number"})
						break
					}
				}
			}
		}
		var tabs []map[string]string
		for _, t := range res.Tabs {
			tabs = append(tabs, map[string]string{"key": t.Key, "label": p.tr(r).L(t.Label)})
		}
		catalog = append(catalog, map[string]any{
			"slug":         res.Slug,
			"label":        p.tr(r).L(res.Label),
			"numeric_cols": numCols,
			"date_cols":    dateCols,
			"group_cols":   groupCols,
			"tabs":         tabs,
		})
	}
	return catalog
}

// evaluateUserWidget executes one widget using the viewer's own rights, tenant,
// soft-delete rule, tab filter, and VisibleFor column list.
func (p *Panel) evaluateUserWidget(r *web.Request, w UserDashboardWidget) UserDashboardWidgetResult {
	width := w.Width
	if width != "full" {
		width = "half"
	}
	out := UserDashboardWidgetResult{
		ID:    w.ID,
		Label: w.Label,
		Type:  w.Type,
		Width: width,
	}
	base := p.findResource(w.Resource)
	if base == nil {
		out.Hidden = true
		return out
	}
	res := p.requestResource(r, base)
	if !res.Policy.AllowsView(r) {
		out.Hidden = true
		return out
	}

	colByName := map[string]Column{}
	for _, c := range res.Columns {
		colByName[c.Name] = c
	}

	metric := w.Metric
	if metric == "" {
		metric = "count"
	}
	aggExpr := "COUNT(*)"
	if metric != "count" {
		col, ok := colByName[w.Column]
		if !ok {
			out.Hidden = true
			return out
		}
		out.Currency = col.Currency
		fn := strings.ToUpper(metric)
		aggExpr = fmt.Sprintf(`COALESCE(%s(base.%s), 0)`, fn, quoteIdent(col.Name))
	}

	whereParts := []string{"1=1"}
	var args []any
	argIdx := 1
	if res.SoftDeletes {
		whereParts = append(whereParts, `base."deleted_at" IS NULL`)
	}
	whereParts, args, argIdx = p.appendReadWhere(r, res, "base", whereParts, args, argIdx)

	if w.Tab != "" {
		for _, tab := range res.Tabs {
			if tab.Key == w.Tab && strings.TrimSpace(tab.WhereSQL) != "" {
				rebased := rebaseSQLFor(p.Dialect, tab.WhereSQL, argIdx)
				whereParts = append(whereParts, "("+rebased+")")
				args = append(args, tab.WhereArgs...)
				argIdx += len(tab.WhereArgs)
				break
			}
		}
	}

	conn := db.From(r)
	if conn == nil {
		out.Error = "No database connection"
		return out
	}

	if w.Type == "stat" {
		curWhere := append([]string(nil), whereParts...)
		curArgs := append([]any(nil), args...)
		curIdx := argIdx
		var dateCol string
		if w.Days > 0 {
			if _, ok := colByName[w.DateColumn]; ok {
				dateCol = w.DateColumn
			}
		}
		if dateCol != "" {
			since := time.Now().AddDate(0, 0, -w.Days)
			curWhere = append(curWhere, fmt.Sprintf(`base.%s >= $%d`, quoteIdent(dateCol), curIdx))
			curArgs = append(curArgs, since)
		}
		q, rargs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(`SELECT %s FROM %s AS base WHERE %s`, aggExpr, quoteIdent(res.Table), strings.Join(curWhere, " AND ")),
			curArgs...,
		)
		var val float64
		if err := conn.QueryRowContext(r, q, rargs...).Scan(&val); err != nil {
			out.Error = "Could not load widget"
			return out
		}
		out.Value = &val

		if dateCol != "" {
			prevStart := time.Now().AddDate(0, 0, -2*w.Days)
			prevEnd := time.Now().AddDate(0, 0, -w.Days)
			prevWhere := append([]string(nil), whereParts...)
			prevArgs := append([]any(nil), args...)
			prevWhere = append(prevWhere, fmt.Sprintf(`base.%s >= $%d AND base.%s < $%d`, quoteIdent(dateCol), argIdx, quoteIdent(dateCol), argIdx+1))
			prevArgs = append(prevArgs, prevStart, prevEnd)
			pq, pargs := p.Dialect.RewriteSQLWithArgs(
				fmt.Sprintf(`SELECT %s FROM %s AS base WHERE %s`, aggExpr, quoteIdent(res.Table), strings.Join(prevWhere, " AND ")),
				prevArgs...,
			)
			var prev float64
			if err := conn.QueryRowContext(r, pq, pargs...).Scan(&prev); err == nil {
				out.Previous = &prev
			}
		}
		return out
	}

	if w.Type == "line" {
		col, ok := colByName[w.DateColumn]
		if !ok {
			out.Hidden = true
			return out
		}
		curWhere := append([]string(nil), whereParts...)
		curArgs := append([]any(nil), args...)
		if w.Days > 0 {
			curWhere = append(curWhere, fmt.Sprintf(`base.%s >= $%d`, quoteIdent(col.Name), argIdx))
			curArgs = append(curArgs, time.Now().AddDate(0, 0, -w.Days))
		}
		bucketExpr := dateBucketSQL(p.Dialect, "base."+quoteIdent(col.Name), w.Interval)
		q, rargs := p.Dialect.RewriteSQLWithArgs(
			fmt.Sprintf(`SELECT %s AS bucket, %s AS val FROM %s AS base WHERE %s AND base.%s IS NOT NULL GROUP BY bucket ORDER BY bucket ASC`,
				bucketExpr, aggExpr, quoteIdent(res.Table), strings.Join(curWhere, " AND "), quoteIdent(col.Name)),
			curArgs...,
		)
		rows, err := conn.QueryContext(r, q, rargs...)
		if err != nil {
			out.Error = "Could not load widget"
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var bucket string
			var val float64
			if err := rows.Scan(&bucket, &val); err == nil {
				out.Series = append(out.Series, map[string]any{"label": bucket, "value": val})
			}
		}
		return out
	}

	// bar or table: group by a visible column (top 12)
	groupCol, ok := colByName[w.GroupBy]
	if !ok {
		out.Hidden = true
		return out
	}
	curWhere := append([]string(nil), whereParts...)
	curArgs := append([]any(nil), args...)
	if w.Days > 0 {
		if _, ok := colByName[w.DateColumn]; ok {
			curWhere = append(curWhere, fmt.Sprintf(`base.%s >= $%d`, quoteIdent(w.DateColumn), argIdx))
			curArgs = append(curArgs, time.Now().AddDate(0, 0, -w.Days))
		}
	}
	q, rargs := p.Dialect.RewriteSQLWithArgs(
		fmt.Sprintf(`SELECT base.%s AS grp, %s AS val FROM %s AS base WHERE %s GROUP BY base.%s ORDER BY val DESC LIMIT %d`,
			quoteIdent(groupCol.Name), aggExpr, quoteIdent(res.Table), strings.Join(curWhere, " AND "), quoteIdent(groupCol.Name), maxUserDashboardGroups),
		curArgs...,
	)
	rows, err := conn.QueryContext(r, q, rargs...)
	if err != nil {
		out.Error = "Could not load widget"
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var grp any
		var val float64
		if err := rows.Scan(&grp, &val); err == nil {
			label := "(empty)"
			if grp != nil {
				if b, ok := grp.([]byte); ok {
					label = string(b)
				} else {
					label = fmt.Sprint(grp)
				}
			}
			out.Series = append(out.Series, map[string]any{"label": label, "value": val})
		}
	}
	return out
}

func dateBucketSQL(d Dialect, colExpr, interval string) string {
	switch d.Normalized() {
	case DialectSQLite:
		switch interval {
		case "month":
			return fmt.Sprintf(`strftime('%%Y-%%m', %s)`, colExpr)
		case "week":
			return fmt.Sprintf(`strftime('%%Y-W%%W', %s)`, colExpr)
		default:
			return fmt.Sprintf(`strftime('%%Y-%%m-%%d', %s)`, colExpr)
		}
	case DialectMySQL:
		switch interval {
		case "month":
			return fmt.Sprintf(`DATE_FORMAT(%s, '%%Y-%%m')`, colExpr)
		case "week":
			return fmt.Sprintf(`DATE_FORMAT(%s, '%%x-W%%v')`, colExpr)
		default:
			return fmt.Sprintf(`DATE_FORMAT(%s, '%%Y-%%m-%%d')`, colExpr)
		}
	default:
		switch interval {
		case "month":
			return fmt.Sprintf(`TO_CHAR(%s, 'YYYY-MM')`, colExpr)
		case "week":
			return fmt.Sprintf(`TO_CHAR(%s, 'IYYY-"W"IW')`, colExpr)
		default:
			return fmt.Sprintf(`TO_CHAR(%s, 'YYYY-MM-DD')`, colExpr)
		}
	}
}

func (p *Panel) handleUserDashboardsIndex(r *web.Request) *web.Response {
	dashboards, err := p.listUserDashboards(r)
	if err != nil {
		return web.Fail(err)
	}
	var active *UserDashboard
	if reqID, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64); err == nil && reqID > 0 {
		for i := range dashboards {
			if dashboards[i].ID == reqID {
				active = &dashboards[i]
				break
			}
		}
	}
	if active == nil && len(dashboards) > 0 {
		active = &dashboards[0]
	}
	var results []UserDashboardWidgetResult
	if active != nil {
		results = make([]UserDashboardWidgetResult, len(active.Widgets))
		for i, w := range active.Widgets {
			results[i] = p.evaluateUserWidget(r, w)
		}
	}
	payload := map[string]any{
		"dashboards": dashboards,
		"active":     active,
		"results":    results,
		"catalog":    p.userDashboardCatalog(r),
	}
	if r.ExpectsJSON() || r.URL.Query().Get("format") == "json" {
		return web.JSON(payload)
	}
	props := p.sharedPageProps(r)
	for k, v := range payload {
		props[k] = v
	}
	return inertia.Render("Admin/UserDashboards", inertia.Props(props))
}

func (p *Panel) handleUserDashboardsStore(r *web.Request) *web.Response {
	var in struct {
		Name    string                `json:"name"`
		Shared  bool                  `json:"shared"`
		Widgets []UserDashboardWidget `json:"widgets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return web.JSON(map[string]any{"message": "Invalid JSON body"}).WithStatus(http.StatusBadRequest)
	}
	if err := validateUserDashboardSpec(in.Name, in.Widgets); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(http.StatusUnprocessableEntity)
	}
	conn := db.From(r)
	if conn == nil {
		return web.Fail(errors.New("asaka: no database connection"))
	}
	if err := ensureUserDashboardsTable(r, conn, p.Dialect); err != nil {
		return web.Fail(err)
	}
	owner := p.userDashboardOwner(r)
	tKey := p.userDashboardTenant(r)
	cntQ, cntA := p.Dialect.RewriteSQLWithArgs(
		`SELECT COUNT(*) FROM asaka_user_dashboards WHERE "panel_id" = $1 AND "tenant_key" = $2 AND "owner_id" = $3`,
		p.idKey(), tKey, owner,
	)
	var cnt int
	if err := conn.QueryRowContext(r, cntQ, cntA...).Scan(&cnt); err == nil && cnt >= maxUserDashboardsPerUser {
		return web.JSON(map[string]any{"message": fmt.Sprintf("You may create at most %d dashboards.", maxUserDashboardsPerUser)}).WithStatus(http.StatusUnprocessableEntity)
	}
	id, err := CreateUserDashboard(r, p.idKey(), tKey, owner, UserDashboard{
		Name:    in.Name,
		Shared:  in.Shared,
		Widgets: in.Widgets,
	})
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"id": id}).WithStatus(http.StatusCreated)
}

func (p *Panel) handleUserDashboardsUpdate(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	var in struct {
		Name    string                `json:"name"`
		Shared  bool                  `json:"shared"`
		Widgets []UserDashboardWidget `json:"widgets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return web.JSON(map[string]any{"message": "Invalid JSON body"}).WithStatus(http.StatusBadRequest)
	}
	if err := validateUserDashboardSpec(in.Name, in.Widgets); err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(http.StatusUnprocessableEntity)
	}
	conn := db.From(r)
	if conn == nil {
		return web.Fail(errors.New("asaka: no database connection"))
	}
	if err := ensureUserDashboardsTable(r, conn, p.Dialect); err != nil {
		return web.Fail(err)
	}
	owner := p.userDashboardOwner(r)
	tKey := p.userDashboardTenant(r)
	raw, err := json.Marshal(in.Widgets)
	if err != nil {
		return web.Fail(err)
	}
	q, args := p.Dialect.RewriteSQLWithArgs(
		`UPDATE asaka_user_dashboards SET "name" = $1, "shared" = $2, "widgets_json" = $3, "updated_at" = $4 WHERE "id" = $5 AND "panel_id" = $6 AND "tenant_key" = $7 AND "owner_id" = $8`,
		strings.TrimSpace(in.Name), in.Shared, string(raw), time.Now(), id, p.idKey(), tKey, owner,
	)
	res, err := conn.ExecContext(r, q, args...)
	if err != nil {
		return web.Fail(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return web.Abort(http.StatusForbidden)
	}
	return web.JSON(map[string]any{"id": id, "updated": true})
}

func (p *Panel) handleUserDashboardsDestroy(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	conn := db.From(r)
	if conn == nil {
		return web.Fail(errors.New("asaka: no database connection"))
	}
	if err := ensureUserDashboardsTable(r, conn, p.Dialect); err != nil {
		return web.Fail(err)
	}
	owner := p.userDashboardOwner(r)
	tKey := p.userDashboardTenant(r)
	q, args := p.Dialect.RewriteSQLWithArgs(
		`DELETE FROM asaka_user_dashboards WHERE "id" = $1 AND "panel_id" = $2 AND "tenant_key" = $3 AND "owner_id" = $4`,
		id, p.idKey(), tKey, owner,
	)
	res, err := conn.ExecContext(r, q, args...)
	if err != nil {
		return web.Fail(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return web.Abort(http.StatusForbidden)
	}
	return web.JSON(map[string]any{"deleted": true})
}

func (p *Panel) handleUserDashboardsData(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	dashboards, err := p.listUserDashboards(r)
	if err != nil {
		return web.Fail(err)
	}
	for _, d := range dashboards {
		if d.ID == id {
			results := make([]UserDashboardWidgetResult, len(d.Widgets))
			for i, w := range d.Widgets {
				results[i] = p.evaluateUserWidget(r, w)
			}
			return web.JSON(map[string]any{"dashboard": d, "results": results})
		}
	}
	return web.Abort(http.StatusNotFound)
}

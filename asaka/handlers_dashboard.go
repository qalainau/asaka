package asaka

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

type SearchItem struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	URL      string `json:"url"`
}

type SearchGroup struct {
	Slug  string       `json:"slug"`
	Label string       `json:"label"`
	Icon  string       `json:"icon"`
	Items []SearchItem `json:"items"`
}

type StatusBreakdownItem struct {
	Status string `json:"status"`
	Label  string `json:"label"`
	Color  string `json:"color"`
	Count  int64  `json:"count"`
	Amount int64  `json:"amount"`
}

type TopCustomerItem struct {
	ID          int64  `json:"id"`
	CompanyName string `json:"company_name"`
	OrderCount  int64  `json:"order_count"`
	Revenue     int64  `json:"revenue"`
}

type RecentOrderItem struct {
	ID           int64  `json:"id"`
	OrderNumber  string `json:"order_number"`
	CustomerName string `json:"customer_name"`
	ItemSummary  string `json:"item_summary"`
	Status       string `json:"status"`
	Amount       int64  `json:"amount"`
	DueDate      string `json:"due_date"`
}

// engineIndexesHiddenText reports whether the engine of res indexes as text a
// field that VisibleFor hides from the user of r: a search for its words would
// find the row, which tells whether the hidden field holds them.
func (p *Panel) engineIndexesHiddenText(r *web.Request, res *Resource) bool {
	if res.Model == nil {
		return false
	}
	for _, name := range p.hiddenNames(r, res.Slug) {
		if res.Model.searchText(name) {
			return true
		}
	}
	return false
}

func (p *Panel) handleGlobalSearch(r *web.Request) *web.Response {
	started := time.Now()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	groups := make([]SearchGroup, 0)

	if q != "" {
		conn := db.From(r)
		qctx, cancel := p.queryCtx(r)
		defer cancel()
		pattern := "%" + escapeLike(q) + "%"

		for _, res := range p.Resources {
			if !res.Policy.AllowsView(r) {
				continue
			}
			res = p.requestResource(r, res)

			joins, joinMap := res.relationJoins()
			joinSQL, joinArgs := p.joinSQLFor(r, res, joins)

			selectCols := res.selectColumnsForPolicy(joins)
			var rows []map[string]any
			engineAnswered := false
			if res.GlobalSearch == SearchEngine && !p.engineIndexesHiddenText(r, res) {
				found, err := p.searchWithEngine(qctx, r, conn, res, q, joinSQL, joinArgs, selectCols)
				if err != nil {
					p.logEngineFailure(r, res, err)
				} else {
					rows, engineAnswered = found, true
				}
			}
			if !engineAnswered {
				var searchCols []string
				patternIdx := len(joinArgs) + 1
				for _, c := range res.Columns {
					if c.Searchable {
						if rj, ok := joinMap[c.Name]; ok {
							searchCols = append(searchCols, p.Dialect.ILIKE(fmt.Sprintf(`%s.%s`, rj.alias, quoteIdent(rj.labelCol)), fmt.Sprintf("$%d", patternIdx)))
						} else {
							searchCols = append(searchCols, p.Dialect.ILIKE("base."+quoteIdent(c.Name), fmt.Sprintf("$%d", patternIdx)))
						}
					}
				}
				if len(searchCols) == 0 {
					continue
				}

				whereParts := []string{"(" + strings.Join(searchCols, " OR ") + ")"}
				args := append(append([]any{}, joinArgs...), pattern)
				if res.SoftDeletes {
					whereParts = append(whereParts, `base."deleted_at" IS NULL`)
				}
				whereParts, args, _ = p.appendReadWhere(r, res, "base", whereParts, args, len(args)+1)

				querySQL, args := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(
					`SELECT %s FROM "%s" AS base%s WHERE %s ORDER BY base."id" DESC LIMIT 5`,
					strings.Join(selectCols, ", "), res.Table, joinSQL, strings.Join(whereParts, " AND "),
				), args...)
				var err error
				rows, err = queryRowsAsMaps(qctx, conn, querySQL, args...)
				if err != nil {
					continue
				}
			}
			if res.Policy.CanViewRecord != nil {
				visible := rows[:0]
				for _, row := range rows {
					if res.Policy.AllowsViewRecord(r, row) {
						visible = append(visible, row)
					}
				}
				rows = visible
			}
			if len(rows) == 0 {
				continue
			}

			items := make([]SearchItem, 0, len(rows))
			for _, row := range rows {
				id, _ := parseNumericValue(row["id"])
				title := ""
				if len(res.Columns) > 0 {
					title = formatSearchColValue(res.Columns[0], row)
				}
				if title == "" {
					title = fmt.Sprintf("#%d", id)
				}

				subParts := make([]string, 0, 2)
				for i := 1; i < len(res.Columns) && len(subParts) < 2; i++ {
					v := formatSearchColValue(res.Columns[i], row)
					if v != "" {
						subParts = append(subParts, v)
					}
				}

				items = append(items, SearchItem{
					ID:       id,
					Title:    title,
					Subtitle: strings.Join(subParts, " · "),
					URL:      fmt.Sprintf("%s/%s?search=%s", p.Prefix, res.Slug, url.QueryEscape(title)),
				})
			}

			if len(items) > 0 {
				groups = append(groups, SearchGroup{
					Slug:  res.Slug,
					Label: res.Label,
					Icon:  res.Icon,
					Items: items,
				})
			}
		}
	}

	ms := float64(time.Since(started).Microseconds()) / 1000.0
	return web.JSON(map[string]any{
		"query":     q,
		"server_ms": ms,
		"groups":    groups,
	})
}

func formatSearchColValue(c Column, row map[string]any) string {
	var raw any
	if c.RelationTable != "" {
		raw = row[c.Name+"__label"]
	} else {
		raw = row[c.Name]
	}
	if raw == nil {
		return ""
	}
	switch c.Type {
	case "money":
		if n, ok := parseNumericValue(raw); ok {
			return formatUSD(n)
		}
	case "badge":
		key := strings.TrimSpace(fmt.Sprint(raw))
		if lbl, ok := c.Labels[key]; ok && lbl != "" {
			return lbl
		}
		return key
	}
	return strings.TrimSpace(fmt.Sprint(raw))
}

func (p *Panel) handleDashboard(r *web.Request) *web.Response {
	started := time.Now()
	conn := db.From(r)
	nav := p.navigation(r)
	qctx, cancel := p.queryCtx(r)
	defer cancel()

	ordersRes := p.resourceForTable("orders", "")
	customersRes := p.resourceForTable("customers", "")

	var hasDemoTables bool
	if conn != nil && ordersRes != nil && customersRes != nil &&
		ordersRes.Policy.AllowsView(r) && customersRes.Policy.AllowsView(r) &&
		ordersRes.Policy.CanViewRecord == nil && customersRes.Policy.CanViewRecord == nil &&
		!demoDashboardFieldsHidden(ordersRes.forRequest(r), customersRes.forRequest(r)) {
		if p.Dialect.SupportsToRegclass() {
			_ = conn.QueryRowContext(qctx, `SELECT to_regclass('public.orders') IS NOT NULL AND to_regclass('public.customers') IS NOT NULL`).Scan(&hasDemoTables)
		} else {
			var n int
			q := `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('orders', 'customers')`
			if p.Dialect.IsMySQL() {
				q = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name IN ('orders', 'customers')`
			}
			if err := conn.QueryRowContext(qctx, q).Scan(&n); err == nil {
				hasDemoTables = n == 2
			}
		}
	}

	var kpis []StatCard
	statusBreakdown := make([]StatusBreakdownItem, 0)
	topCustomers := make([]TopCustomerItem, 0)
	recentOrders := make([]RecentOrderItem, 0)

	if hasDemoTables {
		// 1. KPI aggregates (scoped by tenant / ReadScope / SoftDeletes on orders and customers)
		var activeOrders, totalPipeline, enterpriseCustomers int64
		orderWhere, orderArgs, _ := p.appendReadWhere(r, ordersRes, "", []string{`"status" != 'cancelled'`}, nil, 1)
		q1, a1 := p.Dialect.RewriteSQLWithArgs(`SELECT COUNT(*), COALESCE(SUM("amount"), 0) FROM "orders" WHERE `+strings.Join(orderWhere, " AND "), orderArgs...)
		_ = conn.QueryRowContext(qctx, q1, a1...).Scan(&activeOrders, &totalPipeline)

		custWhere, custArgs, _ := p.appendReadWhere(r, customersRes, "", []string{`"rank" = 'vip'`}, nil, 1)
		q2, a2 := p.Dialect.RewriteSQLWithArgs(`SELECT COUNT(*) FROM "customers" WHERE `+strings.Join(custWhere, " AND "), custArgs...)
		_ = conn.QueryRowContext(qctx, q2, a2...).Scan(&enterpriseCustomers)

		var avgOrderValue int64
		if activeOrders > 0 {
			avgOrderValue = totalPipeline / activeOrders
		}

		kpis = []StatCard{
			{
				Label:       "Total Pipeline Value",
				Value:       formatUSD(totalPipeline),
				Description: "Excluding cancelled",
				Tone:        "emerald",
			},
			{
				Label:       "Active Orders",
				Value:       formatCommas(activeOrders),
				Description: "Live PostgreSQL aggregate",
				Tone:        "default",
			},
			{
				Label:       "Enterprise Customers",
				Value:       formatCommas(enterpriseCustomers),
				Description: "Priority SLA tier",
				Tone:        "sky",
			},
			{
				Label:       "Avg Order Value",
				Value:       formatUSD(avgOrderValue),
				Description: "Across active orders",
				Tone:        "amber",
			},
		}

		// 2. Order status breakdown
		statusMeta := map[string]struct {
			Label string
			Color string
		}{
			"pending":    {Label: "Pending", Color: "amber"},
			"processing": {Label: "Processing", Color: "sky"},
			"shipped":    {Label: "Shipped", Color: "indigo"},
			"completed":  {Label: "Completed", Color: "emerald"},
			"cancelled":  {Label: "Cancelled", Color: "rose"},
		}
		statusOrder := []string{"pending", "processing", "shipped", "completed", "cancelled"}
		statusCounts := make(map[string]StatusBreakdownItem)

		sbWhere, sbArgs, _ := p.appendReadWhere(r, ordersRes, "", nil, nil, 1)
		sbSQL := `SELECT "status", COUNT(*), COALESCE(SUM("amount"), 0) FROM "orders"`
		if len(sbWhere) > 0 {
			sbSQL += ` WHERE ` + strings.Join(sbWhere, " AND ")
		}
		sbSQL += ` GROUP BY "status"`
		sbSQL, sbArgs = p.Dialect.RewriteSQLWithArgs(sbSQL, sbArgs...)
		if sbRows, err := conn.QueryContext(qctx, sbSQL, sbArgs...); err == nil {
			for sbRows.Next() {
				var st string
				var cnt, amt int64
				if err := sbRows.Scan(&st, &cnt, &amt); err == nil {
					meta, ok := statusMeta[st]
					lbl := st
					col := "default"
					if ok {
						lbl = meta.Label
						col = meta.Color
					}
					statusCounts[st] = StatusBreakdownItem{
						Status: st,
						Label:  lbl,
						Color:  col,
						Count:  cnt,
						Amount: amt,
					}
				}
			}
			_ = sbRows.Close()
		}

		statusBreakdown = make([]StatusBreakdownItem, 0, len(statusOrder))
		seenStatus := make(map[string]bool)
		for _, st := range statusOrder {
			seenStatus[st] = true
			if item, ok := statusCounts[st]; ok {
				statusBreakdown = append(statusBreakdown, item)
			} else {
				meta := statusMeta[st]
				statusBreakdown = append(statusBreakdown, StatusBreakdownItem{
					Status: st,
					Label:  meta.Label,
					Color:  meta.Color,
					Count:  0,
					Amount: 0,
				})
			}
		}
		for st, item := range statusCounts {
			if !seenStatus[st] {
				statusBreakdown = append(statusBreakdown, item)
			}
		}

		// 3. Top 6 customers by order revenue
		topCustomers = make([]TopCustomerItem, 0, 6)
		joinOn, topArgs, nextIdx := p.appendReadWhere(r, ordersRes, "o", []string{`o."customer_id" = c."id"`, `o."status" != 'cancelled'`}, nil, 1)
		topWhere, topArgs, _ := p.appendReadWhere(r, customersRes, "c", nil, topArgs, nextIdx)
		topWhereClause := ""
		if len(topWhere) > 0 {
			topWhereClause = "\n\t\t\tWHERE " + strings.Join(topWhere, " AND ")
		}
		topSQL := fmt.Sprintf(`
			SELECT c."id", c."company_name", COUNT(o."id") AS order_count, COALESCE(SUM(o."amount"), 0) AS revenue
			FROM "customers" c
			LEFT JOIN "orders" o ON %s%s
			GROUP BY c."id", c."company_name"
			ORDER BY revenue DESC, c."id" ASC
			LIMIT 6
		`, strings.Join(joinOn, " AND "), topWhereClause)
		topSQL, topArgs = p.Dialect.RewriteSQLWithArgs(topSQL, topArgs...)
		if tcRows, err := conn.QueryContext(qctx, topSQL, topArgs...); err == nil {
			for tcRows.Next() {
				var item TopCustomerItem
				if err := tcRows.Scan(&item.ID, &item.CompanyName, &item.OrderCount, &item.Revenue); err == nil {
					topCustomers = append(topCustomers, item)
				}
			}
			_ = tcRows.Close()
		}

		// 4. Recent 8 orders joined with customers.company_name
		recentOrders = make([]RecentOrderItem, 0, 8)
		recentJoin, recentArgs, nextIdx := p.appendReadWhere(r, customersRes, "c", []string{`o."customer_id" = c."id"`}, nil, 1)
		recentWhere, recentArgs, _ := p.appendReadWhere(r, ordersRes, "o", nil, recentArgs, nextIdx)
		recentWhereClause := ""
		if len(recentWhere) > 0 {
			recentWhereClause = "\n\t\t\tWHERE " + strings.Join(recentWhere, " AND ")
		}
		recentSQL := fmt.Sprintf(`
			SELECT o."id", o."order_number", COALESCE(c."company_name", o."customer_name", '') AS customer_name,
			       o."item_summary", o."status", o."amount", o."due_date"
			FROM "orders" o
			LEFT JOIN "customers" c ON %s%s
			ORDER BY o."id" DESC
			LIMIT 8
		`, strings.Join(recentJoin, " AND "), recentWhereClause)
		recentSQL, recentArgs = p.Dialect.RewriteSQLWithArgs(recentSQL, recentArgs...)
		if roRows, err := conn.QueryContext(qctx, recentSQL, recentArgs...); err == nil {
			for roRows.Next() {
				var item RecentOrderItem
				if err := roRows.Scan(&item.ID, &item.OrderNumber, &item.CustomerName, &item.ItemSummary, &item.Status, &item.Amount, &item.DueDate); err == nil {
					recentOrders = append(recentOrders, item)
				}
			}
			_ = roRows.Close()
		}
	} else {
		tones := []string{"emerald", "default", "sky", "amber"}
		navCounts := make(map[string]int64, len(nav))
		for _, item := range nav {
			if item.Kind == "" || item.Kind == "resource" {
				navCounts[item.Slug] = item.Count
			}
		}
		kpis = make([]StatCard, 0, 4)
		for _, res := range p.Resources {
			if !res.Policy.AllowsView(r) {
				continue
			}
			desc := res.Group
			if desc == "" {
				desc = "Total records"
			}
			kpis = append(kpis, StatCard{
				Label:       res.Label,
				Value:       formatCommas(navCounts[res.Slug]),
				Description: desc,
				Tone:        tones[len(kpis)%len(tones)],
			})
			if len(kpis) == 4 {
				break
			}
		}
	}

	serverMs := float64(time.Since(started).Microseconds()) / 1000.0

	dashFilters := make(map[string]string)
	for _, f := range p.DashboardFilters {
		if v := strings.TrimSpace(r.URL.Query().Get("filter_" + f.Name)); v != "" {
			dashFilters[f.Name] = v
		}
	}

	return inertia.Render("Admin/Dashboard", inertia.Props{
		"panel_title":       p.Title,
		"prefix":            p.Prefix,
		"panel":             p.panelMeta(r),
		"navigation":        nav,
		"server_ms":         serverMs,
		"kpis":              kpis,
		"status_breakdown":  statusBreakdown,
		"top_customers":     topCustomers,
		"recent_orders":     recentOrders,
		"widgets":           resolveWidgets(r, p.Widgets, dashFilters),
		"dashboard_filters": p.DashboardFilters,
		"active_filters":    dashFilters,
		"poll_interval_sec": p.DashboardPollSec,
		"flash":             r.Session().Get("flash"),
		"notifications":     p.popSessionNotifications(r),
	}, p.assistantPageProps(r))
}

func demoDashboardFieldsHidden(ordersRes, customersRes *Resource) bool {
	if ordersRes != nil {
		for _, col := range []string{"amount", "status", "order_number", "customer_name", "item_summary", "due_date", "customer_id"} {
			if ordersRes.hiddenFields[col] {
				return true
			}
		}
	}
	if customersRes != nil {
		for _, col := range []string{"company_name", "rank"} {
			if customersRes.hiddenFields[col] {
				return true
			}
		}
	}
	return false
}

func formatUSD(n int64) string {
	return "$" + formatCommas(n)
}

func formatCommas(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

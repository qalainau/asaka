package asaka_test

import (
	"fmt"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
)

// v0.27 B: the count and the totals of a group cover every filtered row, not
// the page, and a range reaches the screen as numbers.

func v27AggResource(slug string, withModel bool) *asaka.Resource {
	res := &asaka.Resource{
		Slug: slug, Label: "Docs", SingularLabel: "Doc", PerPage: 2,
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title").MakeSearchable().SummarizeCount(),
			asaka.TextColumn("amount", "Amount").VisibleFor(v27Hide).SummarizeSum(),
			asaka.TextColumn("sort_order", "Order").SummarizeAvg(),
			asaka.TextColumn("owner_id", "Owner").SummarizeRange(),
			asaka.TextColumn("group_id", "Group"),
		},
		Fields: []asaka.Field{asaka.TextInput("title", "Title")},
		Groups: []asaka.TableGroup{
			{Column: "owner_id", Label: "Owner"},
			{Column: "group_id", Label: "Group"},
			{Column: "amount", Label: "Amount"},
		},
	}
	if withModel {
		res.Model = asaka.Model[RsDoc]()
		res.Policy = asaka.ModelPolicy(asaka.Abilities[RsDoc, RsUser]{Scope: rsOwned})
	} else {
		res.Table = "rs_docs"
	}
	return res
}

// v27AggSeed: tenant 1 holds five rows (owner 1: alpha-x, beta, gamma-x; owner 2: delta, eps-x), tenant 2 one.
func v27AggSeed(t *testing.T, e *rsEnv) {
	t.Helper()
	g := e.seedGroup(t, RsGroup{Name: "g", OwnerID: 1})
	for _, d := range []RsDoc{
		{Title: "alpha-x", OwnerID: 1, Amount: 10, SortOrder: 1, TenantID: 1},
		{Title: "beta", OwnerID: 1, Amount: 20, SortOrder: 3, TenantID: 1, GroupID: &g.ID},
		{Title: "gamma-x", OwnerID: 1, Amount: 30, SortOrder: 5, TenantID: 1},
		{Title: "delta", OwnerID: 2, Amount: 100, SortOrder: 2, TenantID: 1},
		{Title: "eps-x", OwnerID: 2, Amount: 200, SortOrder: 4, TenantID: 1},
		{Title: "zeta-x", OwnerID: 1, Amount: 1000, SortOrder: 9, TenantID: 2},
	} {
		e.seed(t, d)
	}
}

type v27Group struct {
	Count  float64
	Values map[string]float64
	Ranges map[string]map[string]float64
}

func v27Groups(t *testing.T, props rsProps) map[string]v27Group {
	t.Helper()
	out := map[string]v27Group{}
	raw, _ := props["group_summaries"].(map[string]any)
	for key, v := range raw {
		m := v.(map[string]any)
		g := v27Group{Count: m["count"].(float64), Values: map[string]float64{}, Ranges: map[string]map[string]float64{}}
		vals, _ := m["values"].(map[string]any)
		for c, n := range vals {
			g.Values[c] = n.(float64)
		}
		ranges, _ := m["ranges"].(map[string]any)
		for c, r := range ranges {
			g.Ranges[c] = map[string]float64{}
			for k, n := range r.(map[string]any) {
				g.Ranges[c][k] = n.(float64)
			}
		}
		out[key] = g
	}
	return out
}

func v27WantGroup(t *testing.T, groups map[string]v27Group, key string, count float64, values map[string]float64) {
	t.Helper()
	g, ok := groups[key]
	if !ok {
		t.Errorf("group %q is missing from %v", key, groups)
		return
	}
	if g.Count != count {
		t.Errorf("group %q: count %v, want %v", key, g.Count, count)
	}
	for col, want := range values {
		if got, ok := g.Values[col]; !ok || got != want {
			t.Errorf("group %q: %s = %v (present %v), want %v", key, col, got, ok, want)
		}
	}
}

// 1: counts and totals come from every filtered row, for the groups on the page only, on the same rows as the list.
func TestGroupSummariesCoverAllFilteredRows(t *testing.T) {
	e, _ := v27Setup(t, v27AggResource("agg-raw", false), v27AggResource("agg-model", true))
	v27AggSeed(t, e)
	for _, slug := range []string{"agg-raw", "agg-model"} {
		t.Run(slug, func(t *testing.T) {
			model := slug == "agg-model"
			get := func(query string, hide bool) rsProps {
				return rsPage(t, v27As(e, hide).Get("/admin/"+slug+"?"+query).AssertOK())
			}

			// Page 1 shows two rows of owner 1; its group has three rows in all.
			page1 := get("group=owner_id", false)
			groups := v27Groups(t, page1)
			v27WantGroup(t, groups, "1", 3, map[string]float64{"amount": 60, "sort_order": 3, "title": 3})
			if g := groups["1"]; g.Ranges["owner_id"]["min"] != 1 || g.Ranges["owner_id"]["max"] != 1 {
				t.Errorf("range of the group = %v", g.Ranges)
			}
			if _, ok := groups["2"]; ok {
				t.Error("a group that is not on the page has a summary")
			}

			// Page 2 holds the last row of owner 1 and the first of owner 2 (absent under a Scope).
			groups = v27Groups(t, get("group=owner_id&page=2", false))
			v27WantGroup(t, groups, "1", 3, map[string]float64{"amount": 60})
			if model {
				if _, ok := groups["2"]; ok {
					t.Error("a row outside the Scope is counted")
				}
			} else {
				v27WantGroup(t, groups, "2", 2, map[string]float64{"amount": 300, "sort_order": 3, "title": 2})
			}

			// The search narrows the groups as it narrows the list.
			groups = v27Groups(t, get("group=owner_id&search=x", false))
			v27WantGroup(t, groups, "1", 2, map[string]float64{"amount": 40, "sort_order": 3})

			// A group with no value is one group, keyed as the page keys it.
			props := get("group=group_id", false)
			groups = v27Groups(t, props)
			wantEmpty := 4.0
			if model {
				wantEmpty = 2.0
			}
			v27WantGroup(t, groups, "__empty__", wantEmpty, nil)

			// Nothing is grouped, nothing is summed.
			if g := v27Groups(t, get("", false)); len(g) != 0 {
				t.Errorf("an ungrouped list has group summaries %v", g)
			}

			// A column that the user may not see is in no summary, and cannot be grouped on.
			hidden := get("group=owner_id", true)
			for key, g := range v27Groups(t, hidden) {
				if _, ok := g.Values["amount"]; ok {
					t.Errorf("group %q sums a hidden column", key)
				}
			}
			if sums, _ := hidden["summaries"].(map[string]any); sums["amount"] != nil {
				t.Errorf("summaries show a hidden column: %v", sums)
			}
			if g := v27Groups(t, get("group=amount", true)); len(g) != 0 {
				t.Errorf("a hidden column was grouped on: %v", g)
			}
		})
	}
}

// 2: the range of a column is also given as numbers; the old text stays.
func TestSummaryDetailsGiveTheRangeAsNumbers(t *testing.T) {
	e, _ := v27Setup(t, v27AggResource("agg-raw", false))
	v27AggSeed(t, e)
	props := rsPage(t, v27As(e, false).Get("/admin/agg-raw").AssertOK())
	sums, _ := props["summaries"].(map[string]any)
	if sums["owner_id"] != "1 – 2" {
		t.Errorf("summaries.owner_id = %v, want the text kept", sums["owner_id"])
	}
	if sums["amount"] != float64(360) {
		t.Errorf("summaries.amount = %v, want the sum of tenant 1", sums["amount"])
	}
	details, _ := props["summary_details"].(map[string]any)
	r, _ := details["owner_id"].(map[string]any)
	if r["min"] != float64(1) || r["max"] != float64(2) {
		t.Errorf("summary_details = %v, want owner_id {1, 2}", details)
	}
	if _, ok := details["amount"]; ok {
		t.Errorf("summary_details has a column that is not a range: %v", details)
	}
	hidden := rsPage(t, v27As(e, true).Get("/admin/agg-raw").AssertOK())
	if d, _ := hidden["summary_details"].(map[string]any); d["amount"] != nil {
		t.Errorf("hidden: %v", d)
	}
}

// aggTable holds rows whose group column is NULL or "" (4 rows, one group), a
// datetime and a date column.
func aggTable(t *testing.T, e *rsEnv) {
	t.Helper()
	conn := db.From(e.ctx)
	idc, ts := "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	switch e.driver {
	case "postgres":
		idc, ts = "BIGSERIAL PRIMARY KEY", "TIMESTAMP"
	case "mysql":
		idc = "BIGINT AUTO_INCREMENT PRIMARY KEY"
	}
	for _, s := range []string{
		`DROP TABLE IF EXISTS agg_items`,
		fmt.Sprintf(`CREATE TABLE agg_items (id %s, cat VARCHAR(50) NULL, at %s NULL, day DATE NULL, amount BIGINT NOT NULL DEFAULT 0, lo BIGINT NULL, tenant_id BIGINT NOT NULL DEFAULT 1, created_at %s NULL, updated_at %s NULL)`, idc, ts, ts, ts),
		`INSERT INTO agg_items (cat, at, day, amount, lo, tenant_id) VALUES ('', '2026-12-01 00:00:00', '2026-12-01', 1, 5, 1), ('', '2026-12-01 00:00:00', '2026-12-02', 2, 7, 1), (NULL, '2026-12-01 00:00:00', '2026-12-03', 4, NULL, 1), (NULL, '2026-12-01 00:00:00', '2026-12-04', 8, NULL, 1)`,
	} {
		if _, err := conn.ExecContext(e.ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = conn.ExecContext(e.ctx, `DROP TABLE IF EXISTS agg_items`) })
}

func aggItems() *asaka.Resource {
	return &asaka.Resource{
		Slug: "agg-items", Label: "Items", SingularLabel: "Item", Table: "agg_items", PerPage: 2,
		Columns: []asaka.Column{
			asaka.TextColumn("cat", "Cat"),
			asaka.TextColumn("at", "At"),
			asaka.TextColumn("day", "Day").SummarizeRange(),
			asaka.TextColumn("amount", "Amount").SummarizeSum(),
			asaka.TextColumn("lo", "Lo").SummarizeRange(),
		},
		Fields: []asaka.Field{asaka.TextInput("cat", "Cat")},
		Groups: []asaka.TableGroup{{Column: "cat", Label: "Cat"}, {Column: "at", Label: "At"}},
	}
}

// 3: NULL and "" are one group, counted whichever of them the page holds; a
// range skips the NULLs of the other side; a date column has no range in a group.
func TestGroupSummariesMergeNullAndEmptyStringGroups(t *testing.T) {
	e, _ := v27Setup(t, aggItems())
	aggTable(t, e)
	for _, page := range []string{"1", "2"} {
		t.Run("page"+page, func(t *testing.T) {
			props := rsPage(t, v27As(e, false).Get("/admin/agg-items?group=cat&page="+page).AssertOK())
			groups := v27Groups(t, props)
			v27WantGroup(t, groups, "__empty__", 4, map[string]float64{"amount": 15})
			if r := groups["__empty__"].Ranges["lo"]; r["min"] != 5 || r["max"] != 7 {
				t.Errorf("range of lo = %v, want 5 - 7 (the NULLs are skipped)", r)
			}
			if r, ok := groups["__empty__"].Ranges["day"]; ok {
				t.Errorf("a date column has a group range %v", r)
			}
		})
	}
}

// 5: a datetime column groups on every driver.
func TestGroupSummariesGroupByADatetime(t *testing.T) {
	e, _ := v27Setup(t, aggItems())
	aggTable(t, e)
	props := rsPage(t, v27As(e, false).Get("/admin/agg-items?group=at").AssertOK())
	groups := v27Groups(t, props)
	v27WantGroup(t, groups, "2026-12-01", 4, map[string]float64{"amount": 15})
}

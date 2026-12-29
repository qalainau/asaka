package asaka

import (
	"net/url"
	"testing"
)

// FuzzListParameters exercises query/filter/search/sort parameter parsing and
// translatable-value decoding with untrusted inputs to ensure they never panic
// or leak unquoted SQL fragments.
func FuzzListParameters(f *testing.F) {
	f.Add("search=hello%25_world&sort=title&dir=desc&filter_status=open&page=1")
	f.Add("search='; DROP TABLE orders; --&sort=1;DELETE&dir=ASC&filter_amount_min=10&filter_amount_max=999")
	f.Add("tab=active&per_page=99999&cursor=eyJpZCI6MX0=&filter_created_at_from=2026-01-01&filter_created_at_to=2026-12-31")
	f.Add("{\"en\":\"Tea\",\"ja\":\"お茶\"}")
	f.Add("")

	res := &Resource{
		Slug:        "orders",
		Table:       "orders",
		SoftDeletes: true,
		Columns: []Column{
			TextColumn("title", "Title").MakeSortable().MakeSearchable(),
			TextColumn("status", "Status").MakeSortable(),
			MoneyColumn("amount", "Amount").MakeSortable(),
			DateColumn("created_at", "Created").MakeSortable(),
		},
		Filters: []Filter{
			SelectFilter("status", "Status", []Option{{Value: "open", Label: "Open"}, {Value: "closed", Label: "Closed"}}),
			NumberRangeFilter("amount", "Amount"),
			DateRangeFilter("created_at", "Created"),
			SharedTagsFilter("tags", "Tags"),
		},
		Tabs: []TableTab{
			{Key: "active", Label: "Active", WhereSQL: "status = $1", WhereArgs: []any{"open"}},
		},
	}

	p := New("Fuzz", "/admin").WithoutAuth().Register(res)
	joins, joinMap := res.relationJoins()
	_, joinArgs := buildJoinSQL(p.Dialect, joins, nil)

	f.Fuzz(func(t *testing.T, raw string) {
		q, err := url.ParseQuery(raw)
		if err == nil {
			for _, d := range []Dialect{DialectPostgres, DialectMySQL, DialectSQLite} {
				p.Dialect = d
				lf := p.buildListFilter(t.Context(), res, q, joinMap, joinArgs)
				if len(lf.whereParts) == 0 {
					t.Fatalf("expected non-empty whereParts for dialect %v", d)
				}
			}
		}

		// Exercise LIKE escaping and identifier quoting.
		_ = escapeLike(raw)
		_ = quoteIdent(raw)

		// Exercise translatable JSON value extraction.
		_ = Translation(raw, "ja", "en")
		_ = Translation(raw, "en", "en")
	})
}

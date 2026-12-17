package asaka_test

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
)

// Runs on SQLite by default and on each real database in CI.
func TestRealDBLiteralSearch(t *testing.T) {
	if os.Getenv("ASAKA_TEST_DRIVER") == "" {
		t.Setenv("ASAKA_TEST_DRIVER", "sqlite")
	}
	e := realDBSetup(t, func(p *asaka.Panel) {
		r := p.Resources[0]
		r.Filters = []asaka.Filter{asaka.QueryBuilderFilter("rules", "Rules", asaka.TextConstraint("name", "Name"))}
		r.FormSchema = nil
		r.Fields = []asaka.Field{asaka.TextInput("name", "Name"), asaka.BelongsToSelect("gadget_id", "Gadget", "asaka_ci_gadgets", "name")}
	})
	if _, err := e.conn.ExecContext(e.ctx, "ALTER TABLE asaka_ci_widgets ADD COLUMN gadget_id BIGINT NULL"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"100% cotton", "1000 units", "a_b", "axb", `a\b`, "ab"} {
		// Constants, not user input; all target databases accept these literals.
		for _, table := range []string{"asaka_ci_widgets", "asaka_ci_gadgets"} {
			// Parameters are rewritten by the panel in handlers; use the driver's
			// placeholder here because this setup operates on the raw connection.
			placeholder := "$1"
			if os.Getenv("ASAKA_TEST_DRIVER") == "mysql" {
				placeholder = "?"
			}
			if _, err := e.conn.ExecContext(e.ctx, "INSERT INTO "+table+" (name) VALUES ("+placeholder+")", name); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct{ query, want string }{{"100%", "100% cotton"}, {"a_b", "a_b"}, {`a\b`, `a\b`}} {
		t.Run(tc.query, func(t *testing.T) {
			got := e.names(t, "/admin/widgets?search="+url.QueryEscape(tc.query))
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("table search = %v, want %q", got, tc.want)
			}
			raw, _ := json.Marshal(map[string]any{"combinator": "and", "rules": []map[string]string{{"field": "name", "op": "contains", "value": tc.query}}})
			got = e.names(t, "/admin/widgets?filter_rules="+url.QueryEscape(string(raw)))
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("contains = %v, want %q", got, tc.want)
			}
			out := realDBJSON(t, e.do("GET", "/admin/search?q="+url.QueryEscape(tc.query), nil))
			b, _ := json.Marshal(out)
			if strings.Count(string(b), `"title":`) != 2 || strings.Count(string(b), `"title":`+jsonString(tc.want)) != 2 {
				t.Fatalf("global search = %s", b)
			}
			out = realDBJSON(t, e.do("GET", "/admin/widgets/_api/options/gadget_id?q="+url.QueryEscape(tc.query), nil))
			options := out["options"].([]any)
			if len(options) != 1 || options[0].(map[string]any)["label"] != tc.want {
				t.Fatalf("relation options = %v", out)
			}
		})
	}
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

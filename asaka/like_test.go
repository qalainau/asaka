package asaka

import "testing"

func TestEscapeLike(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""}, {"100%", `100\%`}, {"a_b", `a\_b`},
		{`a\b`, `a\\b`}, {`\%_`, `\\\%\_`},
	} {
		if got := escapeLike(tc.in); got != tc.want {
			t.Errorf("escapeLike(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMySQLLikeEscape(t *testing.T) {
	got := DialectMySQL.ILIKE("name", "$1")
	want := `LOWER(CAST(name AS CHAR)) LIKE LOWER($1) ESCAPE '\\'`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	sql, args := DialectMySQL.RewriteSQLWithArgs(got, `%100\%%`)
	if sql != `LOWER(CAST(name AS CHAR)) LIKE LOWER(?) ESCAPE '\\'` || len(args) != 1 || args[0] != `%100\%%` {
		t.Fatalf("rewritten SQL = %q, args = %v", sql, args)
	}
}

package asaka

import "testing"

// S9: the SQL of a Scope is turned into Asaka's $n form, by the rules of its dialect.
func TestPgSQLRebasesPlaceholdersByDialect(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    Dialect
		in   string
		want string
	}{
		{"postgres rebases $n", DialectPostgres, `a = $1 AND b = $2`, `a = $3 AND b = $4`},
		{"postgres never touches ?", DialectPostgres, `data ? 'key' AND a = $1`, `data ? 'key' AND a = $3`},
		{"postgres jsonb ?| and ?&", DialectPostgres, `data ?| array['a'] OR data ?& array['b']`, `data ?| array['a'] OR data ?& array['b']`},
		{"mysql ? becomes $n", DialectMySQL, "`a` = ? AND `b` = ?", `"a" = $3 AND "b" = $4`},
		{"sqlite ? becomes $n", DialectSQLite, `a = ? AND b = ?`, `a = $3 AND b = $4`},
		{"a ? in a string stays", DialectSQLite, `a = 'what?' AND b = ?`, `a = 'what?' AND b = $3`},
		{"a ? in a line comment stays", DialectMySQL, "a = ? -- really?\nAND b = ?", "a = $3 -- really?\nAND b = $4"},
		{"a ? in a block comment stays", DialectSQLite, `a = ? /* why? */ AND b = ?`, `a = $3 /* why? */ AND b = $4`},
		{"mysql backslash escapes the quote", DialectMySQL, `a = 'it\'s ?' AND b = ?`, `a = 'it\'s ?' AND b = $3`},
		{"sqlite backslash is just a character", DialectSQLite, `a = 'C:\' AND b = ?`, `a = 'C:\' AND b = $3`},
		{"doubled quote stays in the string", DialectSQLite, `a = 'it''s ?' AND b = ?`, `a = 'it''s ?' AND b = $3`},
		{"mysql double quoted string with backslash", DialectMySQL, `a = "x\"?" AND b = ?`, `a = "x\"?" AND b = $3`},
	} {
		if got := pgSQL(tc.d, tc.in, 2); got != tc.want {
			t.Errorf("%s: pgSQL(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

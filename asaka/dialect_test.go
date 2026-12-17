package asaka

import "testing"

func TestDialectNormalizationAndCapabilities(t *testing.T) {
	tests := []struct {
		name               string
		dialect            Dialect
		wantNormalized     Dialect
		wantIsSQLite       bool
		wantSupportsUnnest bool
		wantSupportsRegcls bool
	}{
		{
			name:               "empty defaults to postgres",
			dialect:            "",
			wantNormalized:     DialectPostgres,
			wantIsSQLite:       false,
			wantSupportsUnnest: true,
			wantSupportsRegcls: true,
		},
		{
			name:               "postgres explicit",
			dialect:            DialectPostgres,
			wantNormalized:     DialectPostgres,
			wantIsSQLite:       false,
			wantSupportsUnnest: true,
			wantSupportsRegcls: true,
		},
		{
			name:               "unknown defaults to postgres",
			dialect:            Dialect("oracle"),
			wantNormalized:     DialectPostgres,
			wantIsSQLite:       false,
			wantSupportsUnnest: true,
			wantSupportsRegcls: true,
		},
		{
			name:               "sqlite explicit",
			dialect:            DialectSQLite,
			wantNormalized:     DialectSQLite,
			wantIsSQLite:       true,
			wantSupportsUnnest: false,
			wantSupportsRegcls: false,
		},
		{
			name:               "sqlite uppercase with spaces",
			dialect:            Dialect("  SQLITE "),
			wantNormalized:     DialectSQLite,
			wantIsSQLite:       true,
			wantSupportsUnnest: false,
			wantSupportsRegcls: false,
		},
		{
			name:               "sqlite3 alias",
			dialect:            Dialect("sqlite3"),
			wantNormalized:     DialectSQLite,
			wantIsSQLite:       true,
			wantSupportsUnnest: false,
			wantSupportsRegcls: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.dialect.Normalized(); got != tc.wantNormalized {
				t.Errorf("Normalized() = %q, want %q", got, tc.wantNormalized)
			}
			if got := tc.dialect.IsSQLite(); got != tc.wantIsSQLite {
				t.Errorf("IsSQLite() = %v, want %v", got, tc.wantIsSQLite)
			}
			if got := tc.dialect.SupportsUnnest(); got != tc.wantSupportsUnnest {
				t.Errorf("SupportsUnnest() = %v, want %v", got, tc.wantSupportsUnnest)
			}
			if got := tc.dialect.SupportsToRegclass(); got != tc.wantSupportsRegcls {
				t.Errorf("SupportsToRegclass() = %v, want %v", got, tc.wantSupportsRegcls)
			}
		})
	}
}

func TestDialectExpressionHelpers(t *testing.T) {
	t.Run("postgres", func(t *testing.T) {
		d := DialectPostgres
		if got, want := d.ILIKE(`base."name"`, "$1"), `CAST(base."name" AS TEXT) ILIKE $1 ESCAPE '\'`; got != want {
			t.Errorf("ILIKE() = %q, want %q", got, want)
		}
		if got, want := d.CastFloat(`COALESCE(SUM(base."amount"), 0)`), `(COALESCE(SUM(base."amount"), 0))::float8`; got != want {
			t.Errorf("CastFloat() = %q, want %q", got, want)
		}
		if got, want := d.CastText(`"actions_json"`), `("actions_json")::text`; got != want {
			t.Errorf("CastText() = %q, want %q", got, want)
		}
		if got, want := d.NowExpr(), "NOW()"; got != want {
			t.Errorf("NowExpr() = %q, want %q", got, want)
		}
	})

	t.Run("default zero value behaves like postgres", func(t *testing.T) {
		var d Dialect
		if got, want := d.ILIKE(`base."name"`, "$1"), `CAST(base."name" AS TEXT) ILIKE $1 ESCAPE '\'`; got != want {
			t.Errorf("ILIKE() = %q, want %q", got, want)
		}
		if got, want := d.CastFloat(`base."amount"`), `(base."amount")::float8`; got != want {
			t.Errorf("CastFloat() = %q, want %q", got, want)
		}
		if got, want := d.CastText(`base."id"`), `(base."id")::text`; got != want {
			t.Errorf("CastText() = %q, want %q", got, want)
		}
		if got, want := d.NowExpr(), "NOW()"; got != want {
			t.Errorf("NowExpr() = %q, want %q", got, want)
		}
	})

	t.Run("sqlite", func(t *testing.T) {
		d := DialectSQLite
		if got, want := d.ILIKE(`base."name"`, "$1"), `LOWER(CAST(base."name" AS TEXT)) LIKE LOWER($1) ESCAPE '\'`; got != want {
			t.Errorf("ILIKE() = %q, want %q", got, want)
		}
		if got, want := d.CastFloat(`COALESCE(SUM(base."amount"), 0)`), `CAST(COALESCE(SUM(base."amount"), 0) AS REAL)`; got != want {
			t.Errorf("CastFloat() = %q, want %q", got, want)
		}
		if got, want := d.CastText(`"actions_json"`), `CAST("actions_json" AS TEXT)`; got != want {
			t.Errorf("CastText() = %q, want %q", got, want)
		}
		if got, want := d.NowExpr(), "CURRENT_TIMESTAMP"; got != want {
			t.Errorf("NowExpr() = %q, want %q", got, want)
		}
	})
}

func TestDialectRewriteSQLPostgresNoOp(t *testing.T) {
	pgDDL := `CREATE TABLE IF NOT EXISTS "asaka_notifications" (
	"id" BIGSERIAL PRIMARY KEY,
	"actions_json" JSONB NOT NULL DEFAULT '[]'::jsonb,
	"read_at" TIMESTAMPTZ NULL,
	"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`
	if got := DialectPostgres.RewriteSQL(pgDDL); got != pgDDL {
		t.Errorf("DialectPostgres.RewriteSQL() mutated SQL:\ngot:  %s\nwant: %s", got, pgDDL)
	}
	var zero Dialect
	if got := zero.RewriteSQL(pgDDL); got != pgDDL {
		t.Errorf("zero Dialect.RewriteSQL() mutated SQL:\ngot:  %s\nwant: %s", got, pgDDL)
	}
}

func TestDialectRewriteSQLSQLite(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "notifications DDL",
			in: `CREATE TABLE IF NOT EXISTS "asaka_notifications" (
	"id" BIGSERIAL PRIMARY KEY,
	"title" TEXT NOT NULL,
	"actions_json" JSONB NOT NULL DEFAULT '[]'::jsonb,
	"read_at" TIMESTAMPTZ NULL,
	"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`,
			want: `CREATE TABLE IF NOT EXISTS "asaka_notifications" (
	"id" INTEGER PRIMARY KEY AUTOINCREMENT,
	"title" TEXT NOT NULL,
	"actions_json" TEXT NOT NULL DEFAULT '[]',
	"read_at" DATETIME NULL,
	"created_at" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
)`,
		},
		{
			name: "SELECT with ::text cast",
			in:   `SELECT "id", "title", "actions_json"::text, "read_at" FROM "asaka_notifications" WHERE "recipient_id" = $1`,
			want: `SELECT "id", "title", CAST("actions_json" AS TEXT), "read_at" FROM "asaka_notifications" WHERE "recipient_id" = $1`,
		},
		{
			name: "SELECT with aggregate ::float8 casts",
			in:   `SELECT COALESCE(SUM(base."amount"), 0)::float8, COUNT(base."id")::float8 FROM "orders" AS base`,
			want: `SELECT CAST(COALESCE(SUM(base."amount"), 0) AS REAL), CAST(COUNT(base."id") AS REAL) FROM "orders" AS base`,
		},
		{
			name: "SELECT with ILIKE and NOT ILIKE",
			in:   `SELECT * FROM "orders" AS base WHERE CAST(base."order_number" AS TEXT) ILIKE $1 AND CAST(base."notes" AS TEXT) NOT ILIKE $2`,
			want: `SELECT * FROM "orders" AS base WHERE CAST(base."order_number" AS TEXT) LIKE $1 AND CAST(base."notes" AS TEXT) NOT LIKE $2`,
		},
		{
			name: "UPDATE with NOW()",
			in:   `UPDATE "asaka_notifications" SET "read_at" = NOW() WHERE "id" = $1`,
			want: `UPDATE "asaka_notifications" SET "read_at" = CURRENT_TIMESTAMP WHERE "id" = $1`,
		},
		{
			name: "qualified column and placeholder casts",
			in:   `SELECT base."code"::text, $1::float8, $2::jsonb FROM "items" AS base`,
			want: `SELECT CAST(base."code" AS TEXT), CAST($1 AS REAL), $2 FROM "items" AS base`,
		},
		{
			name: "case insensitive keywords and casts",
			in:   `CREATE TABLE t (id bigserial primary key, data jsonb default '{}'::JSONB, ts timestamptz default now()); SELECT x::TEXT, y::FLOAT8 FROM t WHERE x ilike $1`,
			want: `CREATE TABLE t (id INTEGER PRIMARY KEY AUTOINCREMENT, data TEXT default '{}', ts DATETIME default CURRENT_TIMESTAMP); SELECT CAST(x AS TEXT), CAST(y AS REAL) FROM t WHERE x LIKE $1`,
		},
		{
			name: "preserves string literals and quoted identifiers",
			in:   `SELECT "jsonb", "timestamptz", 'NOW() ILIKE JSONB TIMESTAMPTZ ::text ::float8' FROM "orders" WHERE "title" ILIKE $1`,
			want: `SELECT "jsonb", "timestamptz", 'NOW() ILIKE JSONB TIMESTAMPTZ ::text ::float8' FROM "orders" WHERE "title" LIKE $1`,
		},
		{
			name: "string literal with escaped quotes followed by cast",
			in:   `SELECT 'it''s ok'::text, '[]'::jsonb`,
			want: `SELECT CAST('it''s ok' AS TEXT), '[]'`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DialectSQLite.RewriteSQL(tc.in); got != tc.want {
				t.Errorf("DialectSQLite.RewriteSQL():\ngot:  %s\nwant: %s", got, tc.want)
			}
		})
	}
}

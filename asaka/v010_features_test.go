package asaka

import (
	"reflect"
	"strings"
	"testing"
)

func TestDialectMySQLHelpersAndRewrite(t *testing.T) {
	if got := Dialect("mysql").Normalized(); got != DialectMySQL {
		t.Fatalf("expected mysql, got %q", got)
	}
	if got := Dialect("MariaDB").Normalized(); got != DialectMySQL {
		t.Fatalf("expected mariadb -> mysql, got %q", got)
	}
	if !DialectMySQL.IsMySQL() || DialectMySQL.IsSQLite() {
		t.Fatalf("IsMySQL/IsSQLite mismatch")
	}
	if DialectMySQL.SupportsUnnest() || DialectMySQL.SupportsToRegclass() || DialectMySQL.SupportsReturning() {
		t.Fatalf("expected MySQL feature flags to be false")
	}
	if got := DialectMySQL.QuoteIdent("orders"); got != "`orders`" {
		t.Fatalf("QuoteIdent = %q", got)
	}
	if got := DialectPostgres.QuoteIdent("orders"); got != `"orders"` {
		t.Fatalf("QuoteIdent postgres = %q", got)
	}
	if got := DialectMySQL.Placeholder(3); got != "?" {
		t.Fatalf("Placeholder mysql = %q", got)
	}
	if got := DialectMySQL.ILIKE("base.`name`", "?"); !strings.Contains(got, "AS CHAR") {
		t.Fatalf("ILIKE mysql = %q", got)
	}
	if got := DialectMySQL.CastFloat("amount"); got != "CAST(amount AS DOUBLE)" {
		t.Fatalf("CastFloat mysql = %q", got)
	}
	if got := DialectMySQL.CastText("status"); got != "CAST(status AS CHAR)" {
		t.Fatalf("CastText mysql = %q", got)
	}

	// DDL rewrite
	ddl := `CREATE TABLE IF NOT EXISTS "asaka_notifications" (id BIGSERIAL PRIMARY KEY, data JSONB DEFAULT '[]'::jsonb, created_at TIMESTAMPTZ DEFAULT NOW())`
	gotDDL := DialectMySQL.RewriteSQL(ddl)
	for _, want := range []string{"`asaka_notifications`", "BIGINT AUTO_INCREMENT PRIMARY KEY", "JSON", "DATETIME(6)", "NOW()"} {
		if !strings.Contains(gotDDL, want) {
			t.Errorf("MySQL DDL missing %q in:\n%s", want, gotDDL)
		}
	}
	if strings.Contains(gotDDL, "::jsonb") {
		t.Errorf("MySQL DDL still contains ::jsonb:\n%s", gotDDL)
	}

	// Query rewrite with duplicated $1 placeholder + NULLS LAST + string literal preservation
	pgQuery := `SELECT base."id", COALESCE(SUM(base."amount"), 0)::float8 FROM "orders" AS base WHERE (CAST(base."order_number" AS TEXT) ILIKE $1 OR CAST(base."notes" AS TEXT) ILIKE $1) AND base."status" = $2 AND base."tag" != '$1 "keep"' ORDER BY base."due_date" DESC NULLS LAST LIMIT $3`
	gotSQL, gotArgs := DialectMySQL.RewriteSQLWithArgs(pgQuery, "%acme%", "pending", 25)
	if strings.Contains(gotSQL, "$1") && !strings.Contains(gotSQL, `'$1 "keep"'`) {
		t.Errorf("unexpected remaining placeholder in %s", gotSQL)
	}
	if !strings.Contains(gotSQL, `'$1 "keep"'`) {
		t.Errorf("string literal was mutated in %s", gotSQL)
	}
	if strings.Contains(gotSQL, "NULLS LAST") || strings.Contains(gotSQL, "ILIKE") || strings.Contains(gotSQL, "AS TEXT") {
		t.Errorf("Postgres syntax leaked into MySQL query: %s", gotSQL)
	}
	if !strings.Contains(gotSQL, "`orders`") || !strings.Contains(gotSQL, "AS DOUBLE") || !strings.Contains(gotSQL, "AS CHAR") {
		t.Errorf("expected MySQL constructs missing in: %s", gotSQL)
	}
	wantArgs := []any{"%acme%", "%acme%", "pending", 25}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("gotArgs = %#v, want %#v", gotArgs, wantArgs)
	}
}

func TestPaginationCursorEncodingAndConditions(t *testing.T) {
	if got := PaginationMode("").Normalized(); got != PaginationOffset {
		t.Fatalf("default mode = %q", got)
	}
	if got := PaginationMode("CURSOR").Normalized(); got != PaginationCursor {
		t.Fatalf("cursor mode = %q", got)
	}
	if got := PaginationMode("simple").Normalized(); got != PaginationSimple {
		t.Fatalf("simple mode = %q", got)
	}

	tok := cursorToken{Sort: "amount", Dir: "desc", Value: 1500, ID: 42, Back: false}
	encoded := encodeCursor(tok)
	if encoded == "" {
		t.Fatal("encodeCursor returned empty string")
	}
	decoded, ok := decodeCursor(encoded)
	if !ok {
		t.Fatal("decodeCursor failed")
	}
	if decoded.Sort != "amount" || decoded.Dir != "desc" || decoded.Back {
		t.Fatalf("decoded mismatch: %+v", decoded)
	}
	if _, ok := decodeCursor("not-valid-base64!!!"); ok {
		t.Fatal("expected invalid cursor to fail")
	}

	// ID sort DESC forward
	clause, args, nextIdx := buildCursorCondition("id", `base."id"`, `base."id"`, "desc", false, 100, 100, 1)
	if clause != `base."id" < $1` || len(args) != 1 || nextIdx != 2 {
		t.Fatalf("id desc forward = %q, %v, %d", clause, args, nextIdx)
	}

	// ID sort DESC backward
	clause, args, nextIdx = buildCursorCondition("id", `base."id"`, `base."id"`, "desc", true, 100, 100, 3)
	if clause != `base."id" > $3` || len(args) != 1 || nextIdx != 4 {
		t.Fatalf("id desc back = %q, %v, %d", clause, args, nextIdx)
	}

	// Non-ID sort ASC forward
	clause, args, nextIdx = buildCursorCondition("amount", `base."amount"`, `base."id"`, "asc", false, 500, 12, 2)
	want := `(base."amount" > $2 OR (base."amount" = $3 AND base."id" < $4) OR base."amount" IS NULL)`
	if clause != want || len(args) != 3 || nextIdx != 5 {
		t.Fatalf("amount asc forward = %q, %v, %d", clause, args, nextIdx)
	}

	// Non-ID sort with nil value
	clause, args, nextIdx = buildCursorCondition("due_date", `base."due_date"`, `base."id"`, "desc", false, nil, 9, 1)
	if clause != `(base."due_date" IS NULL AND base."id" < $1)` || len(args) != 1 || nextIdx != 2 {
		t.Fatalf("nil value condition = %q, %v, %d", clause, args, nextIdx)
	}

	// reverseRows
	rows := []map[string]any{{"id": 1}, {"id": 2}, {"id": 3}}
	reverseRows(rows)
	if rows[0]["id"] != 3 || rows[2]["id"] != 1 {
		t.Fatalf("reverseRows failed: %v", rows)
	}
}

func TestPanelCustomI18nMeta(t *testing.T) {
	p := New("Asaka", "/admin").
		WithLocale("ar").
		WithTranslations("ar", map[string]string{"dashboard": "الرئيسية"}).
		WithTranslations("fr", map[string]string{"dashboard": "Tableau de bord"}).
		WithLabelTranslations("fr", map[string]string{"Orders": "Commandes"})

	meta := p.panelMeta(nil)
	if meta["locale"] != "ar" {
		t.Fatalf("locale = %v, want ar", meta["locale"])
	}
	if meta["dir"] != "rtl" {
		t.Fatalf("expected ar default locale to resolve dir=rtl, got %v", meta["dir"])
	}
	locales, ok := meta["available_locales"].([]string)
	if !ok {
		t.Fatalf("available_locales missing or wrong type: %T", meta["available_locales"])
	}
	joined := strings.Join(locales, ",")
	for _, want := range []string{"en", "ja", "ar", "fr"} {
		if !strings.Contains(joined, want) {
			t.Errorf("available_locales %v missing %q", locales, want)
		}
	}
	tr, ok := meta["translations"].(map[string]map[string]string)
	if !ok || tr["fr"]["dashboard"] != "Tableau de bord" {
		t.Fatalf("translations mismatch: %#v", meta["translations"])
	}
	lbl, ok := meta["label_translations"].(map[string]map[string]string)
	if !ok || lbl["fr"]["Orders"] != "Commandes" {
		t.Fatalf("label_translations mismatch: %#v", meta["label_translations"])
	}
}

package asaka_test

import (
	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/queuetest"
	"testing"

	"go.laravel.com/db"
)

// SQLite gives a column NUMERIC affinity when its declared type is none of the
// INT, CHAR/CLOB/TEXT, BLOB or REAL/FLOA/DOUB names, so a MONEY or NUMBER column
// is summed in a group.
func TestGroupSumOnAnUnknownSQLiteTypeName(t *testing.T) {
	e, _ := v27Setup(t, aggItems())
	if e.driver != "sqlite" {
		t.Skip("SQLite type affinity")
	}
	conn := db.From(e.ctx)
	for _, s := range []string{
		`DROP TABLE IF EXISTS agg_items`,
		`CREATE TABLE agg_items (id INTEGER PRIMARY KEY AUTOINCREMENT, cat VARCHAR(50) NULL, at DATETIME NULL, day DATE NULL, amount MONEY NOT NULL DEFAULT 0, lo NUMBER NULL, tenant_id BIGINT NOT NULL DEFAULT 1, created_at DATETIME NULL, updated_at DATETIME NULL)`,
		`INSERT INTO agg_items (cat, amount, lo) VALUES ('a', 1, 5), ('a', 2, 7)`,
	} {
		if _, err := conn.ExecContext(e.ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = conn.ExecContext(e.ctx, `DROP TABLE IF EXISTS agg_items`) })
	props := rsPage(t, v27As(e, false).Get("/admin/agg-items?group=cat").AssertOK())
	groups := v27Groups(t, props)
	v27WantGroup(t, groups, "a", 2, map[string]float64{"amount": 3})
	if r := groups["a"].Ranges["lo"]; r["min"] != 5 || r["max"] != 7 {
		t.Errorf("range of lo = %v, want 5 - 7", r)
	}
}

// A column the catalog cannot give is remembered as unknown for a while, so the
// list does not read the catalog on every request.
func TestUnknownColumnKindIsCached(t *testing.T) {
	e, _ := v27Setup(t, aggItems())
	res := aggItems()
	conn := db.From(e.ctx)
	if got := e.panel.KindOfColumn(e.ctx, conn, res, "no_such_column"); got != 0 {
		t.Fatalf("kind of a missing column = %d, want unknown (0)", got)
	}
	if !e.panel.ColumnKindCached(res.Table, "no_such_column") {
		t.Error("the unknown answer was not kept")
	}
}

// PostgreSQL: a table named with its schema, outside current_schema(), has its
// type read, so a group of "" rows is counted with the NULL ones.
func TestColumnKindOfASchemaQualifiedTable(t *testing.T) {
	e, _ := v27Setup(t, aggItems())
	if e.driver != "postgres" {
		t.Skip("PostgreSQL schemas")
	}
	conn := db.From(e.ctx)
	for _, s := range []string{
		`DROP SCHEMA IF EXISTS asaka_kind_other CASCADE`,
		`CREATE SCHEMA asaka_kind_other`,
		`CREATE TABLE asaka_kind_other.kind_items (id BIGSERIAL PRIMARY KEY, cat VARCHAR(20), amount NUMERIC(10,2), at TIMESTAMP)`,
	} {
		if _, err := conn.ExecContext(e.ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = conn.ExecContext(e.ctx, `DROP SCHEMA IF EXISTS asaka_kind_other CASCADE`) })
	res := aggItems()
	res.Table = "asaka_kind_other.kind_items"
	for col, want := range map[string]int{"cat": 2, "amount": 1, "at": 3} {
		if got := e.panel.KindOfColumn(e.ctx, conn, res, col); got != want {
			t.Errorf("%s: kind = %d, want %d", col, got, want)
		}
	}
}

// A queued CSV job that fails before it can name its Resource still writes its
// notification with the panel's overrides, and a job with no Locale uses the
// panel's default language.
func TestQueuedCSVFailureNotificationUsesThePanelsTranslations(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	p.WithLocale("ja")
	p.WithTranslations("ja", map[string]string{"notifyCSVImportFailed": "取込に失敗(上書き)", "notifyCSVExportFailed": "書出に失敗(上書き)"})
	e := qcSetupPanel(t, p)
	queued := queuetest.New(e.client)
	e.as("7", "1").PostJSON("/admin/pk-items/import-async", map[string]any{"csv": "Name\nAlice\n"}).AssertAccepted()
	e.as("7", "1").PostJSON("/admin/pk-items/export-async", nil).AssertAccepted()
	imp := queued.Pushed[asaka.ImportCSV]()[0].Job
	exp := queued.Pushed[asaka.ExportCSV]()[0].Job
	imp.Resource, exp.Resource = "gone", "gone"
	imp.Locale, exp.Locale = "", ""

	e.client.Attempt(imp).AssertFailed()
	e.client.Attempt(exp).AssertFailed()

	if n := e.notificationsOf(t, "7", "取込に失敗(上書き)"); n != 1 {
		t.Errorf("%d import failure notifications with the override, want 1", n)
	}
	if n := e.notificationsOf(t, "7", "書出に失敗(上書き)"); n != 1 {
		t.Errorf("%d export failure notifications with the override, want 1", n)
	}
}

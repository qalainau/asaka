package asaka

import (
	"strings"
	"testing"

	"go.laravel.com/web"
)

// S4: a dump leaves out what the user may not see, and a table that several Resources share needs all of them.
func TestBackupOmitsHiddenColumnsAndUnionsThemAcrossResources(t *testing.T) {
	r, conn := newBackupFixture(t,
		`CREATE TABLE gadgets (id INTEGER PRIMARY KEY, name TEXT, cost TEXT, memo TEXT)`,
		`INSERT INTO gadgets (id, name, cost, memo) VALUES (1, 'visible-name', 'COST-SECRET', 'MEMO-SECRET')`)
	never := func(*web.Request) bool { return false }
	p := backupPanel(
		&Resource{Slug: "gadgets", Table: "gadgets", Columns: []Column{{Name: "name", Label: "Name"}, {Name: "cost", Label: "Cost", VisibleIf: never}}},
		&Resource{Slug: "gadgets-b", Table: "gadgets", Fields: []Field{{Name: "memo", Label: "Memo", Type: "text", VisibleIf: never}}},
	)
	raw, err, resp := runBackup(t, p, r, conn)
	if resp != nil || err != nil {
		t.Fatalf("backup: %v %v", err, resp)
	}
	out, _ := gunzip(t, raw)
	if !strings.Contains(out, "visible-name") || strings.Contains(out, "COST-SECRET") || strings.Contains(out, "MEMO-SECRET") || strings.Contains(out, "memo") {
		t.Errorf("the dump = %s", out)
	}
}

func TestBackupSkipsATableThatOneOfItsResourcesDoesNotLetTheUserView(t *testing.T) {
	r, conn := newBackupFixture(t,
		`CREATE TABLE gadgets (id INTEGER PRIMARY KEY, name TEXT)`,
		`INSERT INTO gadgets (id, name) VALUES (1, 'GADGET-ROW')`)
	p := backupPanel(
		&Resource{Slug: "gadgets", Table: "gadgets", Columns: []Column{{Name: "name", Label: "Name"}}},
		&Resource{Slug: "gadgets-b", Table: "gadgets", Policy: Policy{CanView: func(*web.Request) bool { return false }}},
	)
	raw, err, resp := runBackup(t, p, r, conn)
	if resp != nil || err != nil {
		t.Fatalf("backup: %v %v", err, resp)
	}
	if out, _ := gunzip(t, raw); strings.Contains(out, "GADGET-ROW") {
		t.Errorf("the dump has a table that a Resource refuses: %s", out)
	}
}

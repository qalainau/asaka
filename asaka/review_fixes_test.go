package asaka_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

// Fixes after the review of v0.26 parts A and B.

// qcImportAs is a client of a user who may not do what only an admin may.
func (e *qcEnv) importAs(admin bool, tenant string) *laraveltest.Client {
	return e.client.ActingAs(&FpUser{ID: 1, Admin: admin}).WithoutRedirects().
		WithHeader("X-User", "7").WithHeader("X-Tenant", tenant).
		WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test")
}

// qcRules gives the import Resource a field that only an admin may change and one that only an admin may see.
func qcRules(p *asaka.Panel) {
	p.Resources[0].Fields = []asaka.Field{
		asaka.TextInput("name", "Name").MakeRequired().MakeUnique().EditableFor(asaka.Allows(fpAdminOnly)),
		asaka.TextInput("tenant_id", "Tenant Secret").VisibleFor(asaka.Allows(fpAdminOnly)),
	}
}

// S1: the queued import carries what the user may not see or change.
func TestQueuedImportRefusesANotEditableColumnAndTreatsAHiddenOneAsUnknown(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	qcRules(p)
	e := qcSetupPanel(t, p)
	queued := queuetest.New(e.client)

	e.importAs(false, "1").PostJSON("/admin/pk-items/import-async", map[string]any{"csv": "Name,Tenant Secret\nSneaky,9\n"})
	for _, pushed := range queued.Pushed[asaka.ImportCSV]() {
		if !slices.Equal(pushed.Job.NotEditable, []string{"name"}) || !slices.Equal(pushed.Job.Hidden, []string{"tenant_id"}) {
			t.Errorf("the job carries not editable %v and hidden %v", pushed.Job.NotEditable, pushed.Job.Hidden)
		}
		e.client.Attempt(pushed.Job)
	}
	if got := e.names(t, 1); len(got) != 0 {
		t.Errorf("a column that the user may not change was imported: %v", got)
	}
	if got := e.names(t, 9); len(got) != 0 {
		t.Errorf("a hidden column was imported into tenant 9: %v", got)
	}
}

func TestQueuedImportOfAHiddenColumnIsAsIfTheColumnWasNotThere(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	qcRules(p)
	p.Resources[0].Fields[0] = asaka.TextInput("name", "Name").MakeRequired().MakeUnique()
	e := qcSetupPanel(t, p)
	queued := queuetest.New(e.client)

	e.importAs(false, "1").PostJSON("/admin/pk-items/import-async", map[string]any{"csv": "Name,Tenant Secret\nHid,9\n"}).AssertAccepted()
	for _, pushed := range queued.Pushed[asaka.ImportCSV]() {
		e.client.Attempt(pushed.Job).AssertSucceeded()
	}
	if got := strings.Join(e.names(t, 1), ","); got != "Hid" {
		t.Errorf("tenant 1 has %q, want Hid", got)
	}
	if got := e.names(t, 9); len(got) != 0 {
		t.Errorf("the hidden column moved the row to tenant 9: %v", got)
	}
}

func TestSyncImportRefusesANotEditableColumnBeforeAnyRow(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, false)
	qcRules(p)
	p.Resources[0].Fields[0] = asaka.TextInput("name", "Name").MakeRequired().EditableFor(asaka.Allows(fpAdminOnly))
	e := qcSetupPanel(t, p)
	as := e.importAs(false, "1")
	as.PostJSON("/admin/pk-items/import.csv", map[string]any{"csv": "Name\nSneaky\n"})
	if f := as.Get("/admin/pk-items").AssertOK().Prop[string]("flash"); !strings.Contains(f, "Name") || !strings.Contains(f, "You may not change this field.") {
		t.Errorf("flash = %q, want the column and the reason", f)
	}
	if got := e.names(t, 1); len(got) != 0 {
		t.Errorf("rows were written: %v", got)
	}
}

// C1: a unique check inside a transaction or a background run still sees the tenant.
func TestImportOfTheSameValueTwiceIntoOneTenantKeepsOne(t *testing.T) {
	_, _, dialect := mbDriver(t)
	for _, route := range []string{"/admin/pk-items/import.csv", "/admin/pk-items/import-async"} {
		p := qcPanel(dialect, false)
		p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) { fn(ctx) }
		e := qcSetupPanel(t, p)
		res := e.as("7", "1").PostJSON(route, map[string]any{"csv": "Name\nDup\nDup\n"})
		if res.Status >= 400 {
			t.Fatalf("%s: status %d", route, res.Status)
		}
		if got := strings.Join(e.names(t, 1), ","); got != "Dup" {
			t.Errorf("%s: tenant 1 has %q, want one Dup", route, got)
		}
	}
}

func wpKid(t *testing.T, e *wpEnv, parent int64, name string, tenant int64) int64 {
	t.Helper()
	pid := parent
	k := wpSeed(t, e, WpChild{ParentID: &pid, Name: name, TenantID: tenant})[0]
	return k.ID
}

// S2, R1: a tab on the table of its own Resource goes through that Resource (or reads the row through it first), whatever the field rules are.
func TestSelfTableTabGoesThroughItsOwnerWhateverTheFieldRules(t *testing.T) {
	for _, withRule := range []bool{false, true} {
		e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
			if withRule {
				tab := &p.Resources[1].Relations[0]
				tab.Fields = append(tab.Fields, asaka.TextInput("zzz", "Z").VisibleFor(wpNever))
			}
		})
		root := wpSeed(t, e, WpChild{Name: "root", TenantID: 1})[0].ID
		kid := wpKid(t, e, root, "under", 1)
		wpStatus(t, fmt.Sprintf("update (rule %v)", withRule), e.as("1").PutJSON(fmt.Sprintf("/admin/wp-children/%d/related/self/%d", root, kid), map[string]any{"name": "renamed"}), http.StatusOK)
		if n := e.took("child.before_update"); n != 1 {
			t.Errorf("rule %v: the hooks of the owner ran %d times, want 1", withRule, n)
		}
	}
}

func TestSelfTableTabHidesWhatItsResourceHides(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		p.Resources[1].Columns = append(p.Resources[1].Columns, asaka.TextColumn("secret_note", "Note").VisibleFor(wpNever))
		tab := &p.Resources[1].Relations[0]
		tab.Columns = append(tab.Columns, asaka.TextColumn("secret_note", "Note"))
	})
	root := wpSeed(t, e, WpChild{Name: "root", TenantID: 1})[0].ID
	wpKid(t, e, root, "under", 1)
	e.exec(t, `UPDATE wp_children SET secret_note = 'SELF-SECRET'`)
	body := e.as("1").Get(fmt.Sprintf("/admin/wp-children/%d/related/self", root)).AssertOK().Body
	if strings.Contains(body, "SELF-SECRET") || strings.Contains(body, "secret_note") {
		t.Errorf("the tab shows what its own Resource hides: %s", body)
	}
}

// C6: a tab refuses a field that the user may not change, with a 422, in every case.
func TestRelationTabsRefuseANotEditableField(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		p.Resources[1].Fields[0] = asaka.TextInput("name", "Name").MakeRequired().EditableFor(wpNever)
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0].ID
	kid := wpKid(t, e, parent, "kid", 1)
	root := wpSeed(t, e, WpChild{Name: "root", TenantID: 1})[0].ID
	under := wpKid(t, e, root, "under", 1)
	as := e.as("1")
	for _, tc := range []struct{ what, base string }{
		{"through the child", fmt.Sprintf("/admin/wp-parents/%d/related/children", parent)},
		{"on its own table", fmt.Sprintf("/admin/wp-children/%d/related/self", root)},
	} {
		id := kid
		if strings.Contains(tc.base, "self") {
			id = under
		}
		url := fmt.Sprintf("%s/%d", tc.base, id)
		wpStatus(t, tc.what+": update of another value", as.PutJSON(url, map[string]any{"name": "changed"}), http.StatusUnprocessableEntity)
		wpStatus(t, tc.what+": update with the same value", as.PutJSON(url, map[string]any{"name": map[bool]string{true: "under", false: "kid"}[id == under]}), http.StatusOK)
		wpStatus(t, tc.what+": create", as.PostJSON(tc.base, map[string]any{"name": "fresh"}), http.StatusUnprocessableEntity)
	}
}

// S3: the list of a belongs_to_many tab applies the tenant, the Scope and the soft delete of the Resources of the target.
func TestManyToManyListAppliesTheTargetsTenantScopeAndTrash(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0].ID
	tags := wpSeed(t, e,
		WpTag{Name: "good-tag", TenantID: 1}, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "b-secret", TenantID: 1},
		WpTag{Name: "foreign-tag", TenantID: 2}, WpTag{Name: "trashed-tag", TenantID: 1})
	for _, tag := range tags {
		e.exec(t, fmt.Sprintf(`INSERT INTO wp_pivot (parent_id, tag_id) VALUES (%d, %d)`, parent, tag.ID))
	}
	e.exec(t, fmt.Sprintf(`UPDATE wp_tags SET deleted_at = CURRENT_TIMESTAMP WHERE id = %d`, tags[4].ID))
	body := e.as("1").Get(fmt.Sprintf("/admin/wp-parents/%d/related/tags", parent)).AssertOK().Body
	if !strings.Contains(body, "good-tag") {
		t.Fatalf("the list lost the good tag: %s", body)
	}
	for _, gone := range []string{"secret-tag", "b-secret", "foreign-tag", "trashed-tag"} {
		if strings.Contains(body, gone) {
			t.Errorf("the list shows %s: %s", gone, body)
		}
	}
}

// S12: Resources that share a table: the Scopes are ANDed for options and attach checks.
func TestSeveralResourcesOnATableAndTheirScopesForAttach(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0].ID
	tags := wpSeed(t, e, WpTag{Name: "plain-tag", TenantID: 1}, WpTag{Name: "b-secret", TenantID: 1}, WpTag{Name: "secret-tag", TenantID: 1})
	base := fmt.Sprintf("/admin/wp-parents/%d/related/tags/", parent)
	as := e.as("1")
	wpStatus(t, "attach out of the Scope of the second Resource", as.PostJSON(base+"attach", map[string]any{"related_id": tags[1].ID}), http.StatusNotFound)
	wpStatus(t, "attach out of the Scope of the first", as.PostJSON(base+"attach", map[string]any{"related_id": tags[2].ID}), http.StatusNotFound)
	wpStatus(t, "attach", as.PostJSON(base+"attach", map[string]any{"related_id": tags[0].ID}), http.StatusCreated)
	opts := as.Get(base + "attachable").AssertOK().Body
	if strings.Contains(opts, "b-secret") || strings.Contains(opts, "secret-tag") || !strings.Contains(opts, "plain-tag") {
		t.Errorf("attachable = %s", opts)
	}
}

// S12: the child of a tab is picked by RelationTab.Resource, or is the first Resource on the table and then every one must allow the write.
func TestSeveralResourcesOnATableForTheChildOfATab(t *testing.T) {
	e := wpSetup(t)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0].ID
	blocked := wpKid(t, e, parent, "bblocked", 1)
	hidden := wpKid(t, e, parent, "bsecret", 1)
	fine := wpKid(t, e, parent, "fine", 1)
	as := e.as("1")
	def := fmt.Sprintf("/admin/wp-parents/%d/related/children/", parent)
	wpStatus(t, "the other Resource refuses the update", as.PutJSON(def+fmt.Sprint(blocked), map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "the other Resource cannot see the record", as.PutJSON(def+fmt.Sprint(hidden), map[string]any{"name": "x"}), http.StatusNotFound)
	wpStatus(t, "all allow", as.PutJSON(def+fmt.Sprint(fine), map[string]any{"name": "renamed"}), http.StatusOK)
	if e.took("child.before_update") != 1 || e.took("childb.before_update") != 0 {
		t.Errorf("hooks: first %d, second %d, want 1 and 0", e.took("child.before_update"), e.took("childb.before_update"))
	}
	// A tab that names its Resource goes through that one.
	named := fmt.Sprintf("/admin/wp-parents/%d/related/kidsb/", parent)
	wpStatus(t, "named Resource update", as.PutJSON(named+fmt.Sprint(fine), map[string]any{"name": "again"}), http.StatusOK)
	if e.took("childb.before_update") != 1 {
		t.Errorf("the named Resource ran its hook %d times, want 1", e.took("childb.before_update"))
	}
	wpStatus(t, "named Resource refuses", as.PutJSON(named+fmt.Sprint(blocked), map[string]any{"name": "x"}), http.StatusForbidden)
}

// S5: a belongs_to value has to exist inside the tenant and the Scope of the target.
func TestBelongsToValueMustBeInsideTheTargetsTenantAndScope(t *testing.T) {
	e := wpSetup(t)
	tags := wpSeed(t, e, WpTag{Name: "mine", TenantID: 1}, WpTag{Name: "theirs", TenantID: 2}, WpTag{Name: "secret-tag", TenantID: 1})
	as := e.as("1")
	for _, bad := range []int64{tags[1].ID, tags[2].ID, 99999} {
		res := as.PostJSON("/admin/wp-parents", map[string]any{"name": "x", "tag_id": bad})
		wpStatus(t, fmt.Sprintf("create with tag %d", bad), res, http.StatusUnprocessableEntity)
		if !strings.Contains(res.Body, "The selected Tag is invalid.") {
			t.Errorf("create with tag %d: body = %s", bad, res.Body)
		}
	}
	if e.scalar(t, `SELECT COUNT(*) FROM wp_parents`) != "0" {
		t.Fatal("a refused create wrote the parent")
	}
	wpStatus(t, "create", as.PostJSON("/admin/wp-parents", map[string]any{"name": "ok", "tag_id": tags[0].ID}), http.StatusFound)
	id := e.scalar(t, `SELECT id FROM wp_parents WHERE name = 'ok'`)
	wpStatus(t, "update with another tenant's tag", as.PutJSON("/admin/wp-parents/"+id, map[string]any{"name": "ok", "tag_id": tags[1].ID}), http.StatusUnprocessableEntity)
	wpStatus(t, "update", as.PutJSON("/admin/wp-parents/"+id, map[string]any{"name": "ok2", "tag_id": tags[0].ID}), http.StatusSeeOther)
	// The import refuses the row, not the file.
	as.PostJSON("/admin/wp-parents/import.csv", map[string]any{"csv": fmt.Sprintf("Name,Tag\nimp-ok,%d\nimp-bad,%d\n", tags[0].ID, tags[1].ID)})
	if e.scalar(t, `SELECT COUNT(*) FROM wp_parents WHERE name = 'imp-ok'`) != "1" || e.scalar(t, `SELECT COUNT(*) FROM wp_parents WHERE name = 'imp-bad'`) != "0" {
		t.Error("the import did not keep the row inside the tenant and drop the other")
	}
}

func TestBelongsToLabelOfARowOutOfTheTargetsScopeIsNotShown(t *testing.T) {
	e := wpSetup(t)
	tags := wpSeed(t, e, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "plain-label", TenantID: 1})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES ('a', %d, 1), ('b', %d, 1)`, tags[0].ID, tags[1].ID))
	body := e.as("1").Get("/admin/wp-parents").AssertOK().Body
	if strings.Contains(body, "secret-tag") || !strings.Contains(body, "plain-label") {
		t.Errorf("the list shows the labels of %s", body)
	}
}

// S5, every exit: the CSV, the PDFs, Cmd+K and the export of a job show no label of a row the user may not read.
func TestBelongsToLabelOfAnOutOfScopeRowIsInNoExit(t *testing.T) {
	var pdf strings.Builder
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.WithPDFRenderer(func(_ *web.Request, _ *asaka.Resource, rows []map[string]any, _ bool) ([]byte, error) {
			fmt.Fprint(&pdf, rows)
			return []byte("%PDF-1.4"), nil
		})
	})
	tags := wpSeed(t, e, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "plain-label", TenantID: 1})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES ('row-a', %d, 1), ('row-b', %d, 1)`, tags[0].ID, tags[1].ID))
	as := e.as("1")
	check := func(what, body string) {
		t.Helper()
		if strings.Contains(body, "secret-tag") || !strings.Contains(body, "plain-label") {
			t.Errorf("%s: %s", what, body)
		}
	}
	check("CSV", as.Get("/admin/wp-parents/export.csv").AssertOK().Body)
	as.Get("/admin/wp-parents/export.pdf").AssertOK()
	check("list PDF", pdf.String())
	pdf.Reset()
	check("Cmd+K", as.Get("/admin/search?q=row").AssertOK().Body)
	name := as.PostJSON("/admin/wp-parents/export-async", nil).AssertAccepted().JSON[map[string]any]()["filename"].(string)
	check("export job", as.Get("/admin/exports/"+name).AssertOK().Body)
	a, b := e.scalar(t, `SELECT id FROM wp_parents WHERE name = 'row-a'`), e.scalar(t, `SELECT id FROM wp_parents WHERE name = 'row-b'`)
	as.Get("/admin/wp-parents/" + a + "/pdf").AssertOK()
	if strings.Contains(pdf.String(), "secret-tag") {
		t.Errorf("record PDF: %s", pdf.String())
	}
	pdf.Reset()
	as.Get("/admin/wp-parents/" + b + "/pdf").AssertOK()
	if !strings.Contains(pdf.String(), "plain-label") {
		t.Errorf("record PDF of a readable label: %s", pdf.String())
	}
}

// S5: the gate is in the ON of the join, so the label of a row the user may not read cannot be found by the search.
func TestSearchingAHiddenLabelFindsNoRow(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.Resources[0].Columns[1] = asaka.BelongsToColumn("tag_id", "Tag", "wp_tags", "name").MakeSearchable()
	})
	tags := wpSeed(t, e, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "plain-label", TenantID: 1})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES ('row-a', %d, 1), ('row-b', %d, 1)`, tags[0].ID, tags[1].ID))
	as := e.as("1")
	if body := as.Get("/admin/wp-parents?search=secret").AssertOK().Body; strings.Contains(body, "row-a") {
		t.Errorf("the search found the row by its hidden label: %s", body)
	}
	if body := as.Get("/admin/wp-parents?search=plain").AssertOK().Body; !strings.Contains(body, "row-b") {
		t.Errorf("the search did not find the row by a label that the user may read: %s", body)
	}
}

// S5: sorting by a relation column puts the rows with a hidden label together, whatever the labels are.
func TestSortingByARelationColumnDoesNotShowTheOrderOfHiddenLabels(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.Resources[0].Columns[1] = asaka.BelongsToColumn("tag_id", "Tag", "wp_tags", "name").MakeSortable()
	})
	// Another tenant's tags are hidden. Their order (aaa, zzz) is the reverse of the order of the rows that the ties fall back to (id DESC).
	tags := wpSeed(t, e, WpTag{Name: "aaa-hidden", TenantID: 2}, WpTag{Name: "zzz-hidden", TenantID: 2}, WpTag{Name: "mmm-visible", TenantID: 1})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES ('row-sa', %d, 1), ('row-sb', %d, 1), ('row-sc', %d, 1)`, tags[0].ID, tags[1].ID, tags[2].ID))
	for _, dir := range []string{"asc", "desc"} {
		body := e.as("1").Get("/admin/wp-parents?sort=tag_id&dir=" + dir).AssertOK().Body
		c, b, a := strings.Index(body, "row-sc"), strings.Index(body, "row-sb"), strings.Index(body, "row-sa")
		// MySQL puts NULL first, the others last: the hidden ones are together, by id DESC, either way.
		if c < 0 || b < 0 || a < 0 || !(b < a && (c < b || c > a)) {
			t.Errorf("%s: the rows with a hidden label are not together by id DESC: %s", dir, body)
		}
	}
}

// R7: the count joins the targets only for a search; the placeholders follow, with a gate in the join.
func TestCountIsRightWithAndWithoutTheJoin(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.Resources[0].Columns[1] = asaka.BelongsToColumn("tag_id", "Tag", "wp_tags", "name").MakeSearchable()
	})
	tags := wpSeed(t, e, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "plain-label", TenantID: 1})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES ('row-a', %d, 1), ('row-b', %d, 1), ('row-c', %d, 1)`, tags[0].ID, tags[1].ID, tags[1].ID))
	total := func(query string) float64 {
		t.Helper()
		page := e.as("1").Get("/admin/wp-parents" + query).AssertOK()
		return page.JSON[map[string]any]()["props"].(map[string]any)["meta"].(map[string]any)["total"].(float64)
	}
	for query, want := range map[string]float64{"": 3, "?search=plain": 2, "?search=secret": 0, "?search=row": 3} {
		if got := total(query); got != want {
			t.Errorf("total of %q = %v, want %v", query, got, want)
		}
	}
}

// R4: cursor pagination sorted by a relation label does not drop the rows with no label.
func TestCursorPagesSortedByARelationShowEveryRowOnce(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		res := p.Resources[0]
		res.Columns[1] = asaka.BelongsToColumn("tag_id", "Tag", "wp_tags", "name").MakeSortable()
		res.PaginationMode, res.PerPage = asaka.PaginationCursor, 1
	})
	tags := wpSeed(t, e, WpTag{Name: "aaa", TenantID: 1}, WpTag{Name: "bbb", TenantID: 1}, WpTag{Name: "hidden", TenantID: 2})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES
		('r1', %d, 1), ('r2', NULL, 1), ('r3', %d, 1), ('r4', %d, 1), ('r5', NULL, 1), ('r6', %d, 1)`, tags[0].ID, tags[1].ID, tags[2].ID, tags[0].ID))
	for _, dir := range []string{"asc", "desc"} {
		seen := map[string]int{}
		cursor := ""
		for page := 0; page < 10; page++ {
			props := e.as("1").Get("/admin/wp-parents?sort=tag_id&dir=" + dir + "&cursor=" + cursor).AssertOK().JSON[map[string]any]()["props"].(map[string]any)
			for _, rec := range props["records"].([]any) {
				seen[rec.(map[string]any)["name"].(string)]++
			}
			cursor, _ = props["meta"].(map[string]any)["next_cursor"].(string)
			if cursor == "" {
				break
			}
		}
		if len(seen) != 6 {
			t.Errorf("%s: the pages showed %v, want the 6 rows", dir, seen)
		}
		for name, n := range seen {
			if n != 1 {
				t.Errorf("%s: %s shown %d times", dir, name, n)
			}
		}
	}
}

// R1: a tab on the table of its owner writes through the owner, with its Scope, its policy and its soft deletes.
func TestSelfTableTabWritesThroughItsOwnerResource(t *testing.T) {
	e := wpSetup(t)
	top := wpSeed(t, e, WpChild{Name: "top", TenantID: 1})[0]
	pid := top.ID
	kids := wpSeed(t, e,
		WpChild{ParentID: &pid, Name: "kid", TenantID: 1},
		WpChild{ParentID: &pid, Name: "secret", TenantID: 1},
		WpChild{ParentID: &pid, Name: "locked", TenantID: 1},
	)
	as := e.as("1")
	base := fmt.Sprintf("/admin/wp-children/%d/related/self/", pid)
	wpStatus(t, "update of a child out of the Scope", as.PutJSON(base+fmt.Sprint(kids[1].ID), map[string]any{"name": "x"}), http.StatusNotFound)
	wpStatus(t, "delete of a child out of the Scope", as.DeleteJSON(base+fmt.Sprint(kids[1].ID)), http.StatusNotFound)
	if got := e.scalar(t, fmt.Sprintf(`SELECT name FROM wp_children WHERE id = %d`, kids[1].ID)); got != "secret" {
		t.Errorf("a refused update changed the child to %q", got)
	}
	if got := e.scalar(t, fmt.Sprintf(`SELECT deleted_at FROM wp_children WHERE id = %d`, kids[1].ID)); got != "NULL" {
		t.Errorf("a refused delete removed the child (%q)", got)
	}
	wpStatus(t, "update of a locked child", as.PutJSON(base+fmt.Sprint(kids[2].ID), map[string]any{"name": "x"}), http.StatusForbidden)
	wpStatus(t, "delete", as.DeleteJSON(base+fmt.Sprint(kids[0].ID)), http.StatusOK)
	if got := e.scalar(t, fmt.Sprintf(`SELECT deleted_at IS NOT NULL FROM wp_children WHERE id = %d`, kids[0].ID)); got != "1" && got != "true" {
		t.Errorf("the child was not soft deleted (%q)", got)
	}
}

// wpGapTab is a tab with a field that is no column of the Model of its Resource, so it writes by SQL.
func wpGapTab(_ *wpEnv, p *asaka.Panel) {
	p.Resources[0].Relations = append(p.Resources[0].Relations, asaka.RelationTab{
		Slug: "gap", Label: "Gap", Table: "wp_children", ForeignKey: "parent_id", Resource: "wp-children",
		CanCreate: true, CanUpdate: true, CanDelete: true,
		Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
		Fields:  []asaka.Field{asaka.TextInput("name", "Name"), asaka.TextInput("secret_note", "Note")},
	})
}

// R1: the raw write of a tab with a gap loads the child through its Resource first, and never fails open.
func TestTabWithAGapChecksTheChildResourceBeforeTheRawWrite(t *testing.T) {
	e := wpSetup(t, wpGapTab)
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	kids := wpSeed(t, e,
		WpChild{ParentID: &pid, Name: "kid", TenantID: 1},
		WpChild{ParentID: &pid, Name: "secret", TenantID: 1},
		WpChild{ParentID: &pid, Name: "locked", TenantID: 1},
		WpChild{ParentID: &pid, Name: "other tenant", TenantID: 2},
	)
	as := e.as("1")
	base := fmt.Sprintf("/admin/wp-parents/%d/related/gap/", pid)
	body := map[string]any{"name": "x", "secret_note": "n"}
	wpStatus(t, "update out of the Scope", as.PutJSON(base+fmt.Sprint(kids[1].ID), body), http.StatusNotFound)
	wpStatus(t, "delete out of the Scope", as.DeleteJSON(base+fmt.Sprint(kids[1].ID)), http.StatusNotFound)
	wpStatus(t, "update of another tenant", as.PutJSON(base+fmt.Sprint(kids[3].ID), body), http.StatusNotFound)
	wpStatus(t, "update refused by the policy", as.PutJSON(base+fmt.Sprint(kids[2].ID), body), http.StatusForbidden)
	wpStatus(t, "delete refused by the policy", as.DeleteJSON(base+fmt.Sprint(kids[2].ID)), http.StatusForbidden)
	for _, k := range kids[1:] {
		if got := e.scalar(t, fmt.Sprintf(`SELECT name FROM wp_children WHERE id = %d AND deleted_at IS NULL`, k.ID)); got != k.Name {
			t.Errorf("a refused write changed %s: %q", k.Name, got)
		}
	}
	wpStatus(t, "update", as.PutJSON(base+fmt.Sprint(kids[0].ID), body), http.StatusOK)
	if e.took("child.before_update") != 1 || e.took("child.after_update") != 1 {
		t.Errorf("update hooks ran %d and %d times, want 1 and 1", e.took("child.before_update"), e.took("child.after_update"))
	}
	wpStatus(t, "delete", as.DeleteJSON(base+fmt.Sprint(kids[0].ID)), http.StatusOK)
	if got := e.scalar(t, fmt.Sprintf(`SELECT deleted_at IS NOT NULL FROM wp_children WHERE id = %d`, kids[0].ID)); got != "1" && got != "true" {
		t.Errorf("the child was not soft deleted (%q)", got)
	}
	if e.took("child.before_delete") != 1 || e.took("child.after_delete") != 1 {
		t.Errorf("delete hooks ran %d and %d times, want 1 and 1", e.took("child.before_delete"), e.took("child.after_delete"))
	}
}

// R1: a tab that names a Resource that does not exist is a startup error.
func TestRelationTabWithAnUnknownResourceFailsAtStartup(t *testing.T) {
	_, _, dialect := mbDriver(t)
	parent := &asaka.Resource{Slug: "wp-parents", Model: asaka.Model[WpParent](), Label: "Parents", Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
		Relations: []asaka.RelationTab{{Slug: "kids", Label: "Kids", Table: "wp_children", ForeignKey: "parent_id", Resource: "no-such-resource"}}}
	p := asaka.New("P", "/p").WithoutAuth().WithDialect(dialect)
	p.Register(parent)
	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), "no-such-resource") {
		t.Fatalf("Package = %v, want an error that names no-such-resource", err)
	}
}

// R2: a save that does not change the key does not look at its target; a changed key is checked against the tenant and the Scope.
func TestAnUnchangedBelongsToKeyIsNotCheckedAndAChangedOneIs(t *testing.T) {
	e := wpSetup(t)
	gone := time.Now()
	tags := wpSeed(t, e, WpTag{Name: "secret-tag", TenantID: 1}, WpTag{Name: "trashed", TenantID: 1, DeletedAt: &gone}, WpTag{Name: "plain-label", TenantID: 1})
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id, created_at, updated_at) VALUES ('on-secret', %d, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('on-trashed', %d, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('on-plain', %d, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, tags[0].ID, tags[1].ID, tags[2].ID))
	id := func(name string) string {
		return e.scalar(t, fmt.Sprintf(`SELECT id FROM wp_parents WHERE name = '%s'`, name))
	}
	as := e.as("1")
	for i, name := range []string{"on-secret", "on-trashed"} {
		renamed := fmt.Sprintf("renamed-%d", i)
		res := as.PutJSON("/admin/wp-parents/"+id(name), map[string]any{"name": renamed, "tag_id": tags[i].ID})
		if res.Status == http.StatusUnprocessableEntity {
			t.Errorf("a title-only update of %s: 422 %s", name, res.Body)
		}
		if got := e.scalar(t, fmt.Sprintf(`SELECT COUNT(*) FROM wp_parents WHERE name = '%s'`, renamed)); got != "1" {
			t.Errorf("a title-only update of %s was not saved", name)
		}
	}
	wpStatus(t, "a change to a key out of the Scope", as.PutJSON("/admin/wp-parents/"+id("on-plain"), map[string]any{"name": "on-plain", "tag_id": tags[0].ID}), http.StatusUnprocessableEntity)
	if got := e.scalar(t, `SELECT tag_id FROM wp_parents WHERE name = 'on-plain'`); got != fmt.Sprint(tags[2].ID) {
		t.Errorf("the refused change moved the key to %s", got)
	}
}

// R2, R6: the label of a target in the trash is still shown, as it was before the Scopes.
func TestTheLabelOfATargetInTheTrashIsStillShown(t *testing.T) {
	var pdf strings.Builder
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.WithPDFRenderer(func(_ *web.Request, _ *asaka.Resource, rows []map[string]any, _ bool) ([]byte, error) {
			fmt.Fprint(&pdf, rows)
			return []byte("%PDF-1.4"), nil
		})
	})
	gone := time.Now()
	tag := wpSeed(t, e, WpTag{Name: "trashed-label", TenantID: 1, DeletedAt: &gone})[0]
	e.exec(t, fmt.Sprintf(`INSERT INTO wp_parents (name, tag_id, tenant_id) VALUES ('row', %d, 1)`, tag.ID))
	as := e.as("1")
	for what, body := range map[string]string{
		"list": as.Get("/admin/wp-parents").AssertOK().Body,
		"CSV":  as.Get("/admin/wp-parents/export.csv").AssertOK().Body,
	} {
		if !strings.Contains(body, "trashed-label") {
			t.Errorf("%s does not show the label of a target in the trash: %s", what, body)
		}
	}
	as.Get("/admin/wp-parents/export.pdf").AssertOK()
	if !strings.Contains(pdf.String(), "trashed-label") {
		t.Errorf("the PDF does not show the label of a target in the trash: %s", pdf.String())
	}
}

// R3: a queued import checks the belongs_to keys against the Scope of the target, which the request made: a job has no user.
func TestQueuedImportChecksBelongsToKeysAgainstTheTargetsScope(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	p.Resources[0].Policy = asaka.ModelPolicy(asaka.Abilities[PkItem, FpUser]{
		Scope: func(_ context.Context, _ *FpUser, q *model.Builder[PkItem]) *model.Builder[PkItem] {
			return q.Where("name", "<>", "secret-item")
		},
	})
	p.Register(&asaka.Resource{
		Slug: "plain-items", Table: "qc_plain", Label: "Plain items", SkipTenant: true,
		Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
		Fields:  []asaka.Field{asaka.TextInput("name", "Name").MakeRequired(), asaka.BelongsToSelect("item_id", "Item", "pk_items", "name")},
	})
	e := qcSetupManual(t, p, false)
	queued := queuetest.New(e.client)
	exec := func(q string) {
		t.Helper()
		if _, err := db.From(e.ctx).ExecContext(e.ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`ALTER TABLE qc_plain ADD COLUMN item_id BIGINT NULL`)
	ok := pkSeed(t, e.client, PkItem{Name: "ok-item", TenantID: 1})
	secret := pkSeed(t, e.client, PkItem{Name: "secret-item", TenantID: 1})

	csv := fmt.Sprintf("Name,Item\nin-scope,%d\nout-of-scope,%d\n", ok.ID, secret.ID)
	e.importAs(true, "1").PostJSON("/admin/plain-items/import-async", map[string]any{"csv": csv}).AssertAccepted()
	e.client.Attempt(queued.Pushed[asaka.ImportCSV]()[0].Job).AssertSucceeded()
	count := func(name string) string {
		var n int
		if err := db.From(e.ctx).QueryRowContext(e.ctx, fmt.Sprintf(`SELECT COUNT(*) FROM qc_plain WHERE name = '%s'`, name)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(n)
	}
	if got := count("in-scope"); got != "1" {
		t.Errorf("the row with a key inside the Scope was not written (%s rows)", got)
	}
	if got := count("out-of-scope"); got != "0" {
		t.Errorf("the row with a key outside the Scope was written (%s rows)", got)
	}
}

// V3: a backslash escape inside a literal of a MySQL filter or tab does not end the string, so the placeholders after it are still the filter's.
func TestAQuoteEscapedByABackslashInAFilterAndATabKeepsThePlaceholders(t *testing.T) {
	var e *wpEnv
	e = wpSetup(t, func(env *wpEnv, p *asaka.Panel) {
		quote := `''`
		if env.driver == "mysql" {
			quote = `\'`
		}
		p.Resources[0].Filters = []asaka.Filter{asaka.CustomFilter("mine", "Mine", `base."name" <> 'x`+quote+`y $1' AND base."tenant_id" = $1`, 1)}
		p.Resources[0].Tabs = []asaka.TableTab{{Key: "quote", Label: "Quote", WhereSQL: `base."name" = 'it` + quote + `s $1' AND base."tenant_id" = $1`, WhereArgs: []any{1}}}
	})
	e.exec(t, `INSERT INTO wp_parents (name, tenant_id, created_at, updated_at) VALUES ('it''s $1', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('it''s other', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('plain', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('it''s $1', 2, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	body := e.as("1").Get("/admin/wp-parents?filter_mine=1&tab=quote").AssertOK().Body
	if !strings.Contains(body, `"total":1`) || !strings.Contains(body, "it's $1") || strings.Contains(body, "it's other") || strings.Contains(body, "plain") {
		t.Errorf("the filter and the tab did not select the one row: %s", body)
	}
}

// V1: the dissociation of a tab with a gap runs the update hooks of the child, and a refusal stops it.
func TestDissociationOfATabWithAGapRunsTheChildsUpdateHooks(t *testing.T) {
	refuse := true
	before, after := 0, 0
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		wpGapTab(nil, p)
		tabs := p.Resources[0].Relations
		tabs[len(tabs)-1].CanDissociate = true
		hooks := &p.Resources[1].Hooks
		hooks.BeforeUpdate = func(_ context.Context, _ int64, d map[string]any) (map[string]any, error) {
			before++
			if refuse {
				return nil, fmt.Errorf("refused by the hook")
			}
			return d, nil
		}
		hooks.AfterUpdate = func(context.Context, int64, map[string]any) error { after++; return nil }
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	pid := parent.ID
	kid := wpSeed(t, e, WpChild{ParentID: &pid, Name: "kid", TenantID: 1})[0]
	url := fmt.Sprintf("/admin/wp-parents/%d/related/gap/detach/%d", pid, kid.ID)
	if res := e.as("1").DeleteJSON(url); res.Status < 400 {
		t.Errorf("a refusal of the hook answered %d", res.Status)
	}
	if got := e.scalar(t, fmt.Sprintf(`SELECT parent_id FROM wp_children WHERE id = %d`, kid.ID)); got != fmt.Sprint(pid) {
		t.Errorf("a refused dissociation changed parent_id to %s", got)
	}
	if after != 0 {
		t.Errorf("AfterUpdate ran %d times after a refusal", after)
	}
	refuse, before = false, 0
	wpStatus(t, "dissociate", e.as("1").DeleteJSON(url), http.StatusOK)
	if got := e.scalar(t, fmt.Sprintf(`SELECT parent_id FROM wp_children WHERE id = %d`, kid.ID)); got != "NULL" {
		t.Errorf("parent_id = %s, want NULL", got)
	}
	if before != 1 || after != 1 {
		t.Errorf("the hooks ran %d and %d times, want 1 and 1", before, after)
	}
	if e.activities(t, "dissociated") != 1 {
		t.Errorf("the child has no activity entry of the dissociation")
	}
}

// V2: the belongs_to fields of a pivot row and of a create-option form are checked against the target, as every other write is.
func TestPivotAndCreateOptionBelongsToFieldsAreCheckedAgainstTheTarget(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		res := p.Resources[0]
		res.Relations[2].PivotFields = []asaka.Field{asaka.BelongsToSelect("extra_tag_id", "Extra", "wp_tags", "name")}
		res.Fields = append(res.Fields, asaka.BelongsToSelect("kid_id", "Kid", "wp_children", "name").WithCreateOptionForm(
			asaka.FieldNode(asaka.TextInput("name", "Name").MakeRequired()),
			asaka.FieldNode(asaka.BelongsToSelect("parent_id", "Parent", "wp_parents", "name")),
		))
	})
	e.exec(t, `ALTER TABLE wp_pivot ADD COLUMN extra_tag_id BIGINT NULL`)
	parents := wpSeed(t, e, WpParent{Name: "mine", TenantID: 1}, WpParent{Name: "theirs", TenantID: 2})
	tags := wpSeed(t, e, WpTag{Name: "related", TenantID: 1}, WpTag{Name: "own-extra", TenantID: 1}, WpTag{Name: "their-extra", TenantID: 2})
	as := e.as("1")

	attach := fmt.Sprintf("/admin/wp-parents/%d/related/tags/attach", parents[0].ID)
	wpStatus(t, "attach with a pivot key of another tenant", as.PostJSON(attach, map[string]any{"related_id": tags[0].ID, "pivot": map[string]any{"extra_tag_id": tags[2].ID}}), http.StatusUnprocessableEntity)
	if got := e.scalar(t, `SELECT COUNT(*) FROM wp_pivot`); got != "0" {
		t.Errorf("a refused attach wrote %s pivot rows", got)
	}
	wpStatus(t, "attach with a pivot key of the tenant", as.PostJSON(attach, map[string]any{"related_id": tags[0].ID, "pivot": map[string]any{"extra_tag_id": tags[1].ID}}), http.StatusCreated)

	option := "/admin/wp-parents/_api/options/kid_id/create"
	wpStatus(t, "create option pointing out of the tenant", as.PostJSON(option, map[string]any{"name": "kid", "parent_id": parents[1].ID, "_screen": "create"}), http.StatusUnprocessableEntity)
	if got := e.scalar(t, `SELECT COUNT(*) FROM wp_children WHERE name = 'kid'`); got != "0" {
		t.Errorf("a refused create option wrote %s rows", got)
	}
	wpStatus(t, "create option pointing inside the tenant", as.PostJSON(option, map[string]any{"name": "kid", "parent_id": parents[0].ID, "_screen": "create"}), http.StatusCreated)
}

// V4: cursor pages sorted by a plain column with NULLs show every row once, forward and back, on every dialect.
func TestCursorPagesSortedByAColumnWithNullsShowEveryRowOnce(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		res := p.Resources[0]
		res.Columns[1] = asaka.TextColumn("tag_id", "Number").MakeSortable()
		res.PaginationMode, res.PerPage = asaka.PaginationCursor, 1
	})
	e.exec(t, `INSERT INTO wp_parents (name, tag_id, tenant_id, created_at, updated_at) VALUES
		('n5', 5, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('null-a', NULL, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		('n7', 7, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('null-b', NULL, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	page := func(dir, cursor string) (names []string, next, prev string) {
		props := e.as("1").Get("/admin/wp-parents?sort=tag_id&dir=" + dir + "&cursor=" + cursor).AssertOK().JSON[map[string]any]()["props"].(map[string]any)
		for _, rec := range props["records"].([]any) {
			names = append(names, rec.(map[string]any)["name"].(string))
		}
		meta := props["meta"].(map[string]any)
		next, _ = meta["next_cursor"].(string)
		prev, _ = meta["prev_cursor"].(string)
		return
	}
	for _, dir := range []string{"asc", "desc"} {
		var forward []string
		cursor, last := "", ""
		for i := 0; i < 8; i++ {
			names, next, prev := page(dir, cursor)
			forward = append(forward, names...)
			last = prev
			if next == "" {
				break
			}
			cursor = next
		}
		if len(forward) != 4 || len(slices.Compact(slices.Sorted(slices.Values(forward)))) != 4 {
			t.Errorf("%s forward: %v, want the 4 rows once", dir, forward)
		}
		// Back from the last page.
		back := []string{forward[len(forward)-1]}
		for i := 0; i < 8 && last != ""; i++ {
			names, _, prev := page(dir, last)
			back = append(back, names...)
			last = prev
		}
		if len(back) != 4 || len(slices.Compact(slices.Sorted(slices.Values(back)))) != 4 {
			t.Errorf("%s back: %v, want the 4 rows once", dir, back)
		}
	}
}

// F1: the cursor ORDER BY has the NULL term only for a column that can hold NULL, so an index on the other still serves the page.
func TestCursorOrderByHasNoNullTermForAColumnThatCannotBeNull(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.ExposeQuerySQL = true
		for _, res := range p.Resources {
			switch res.Slug {
			case "wp-parents":
				res.Columns = []asaka.Column{asaka.TextColumn("name", "Name").MakeSortable(), asaka.TextColumn("tag_id", "Number").MakeSortable()}
				res.PaginationMode = asaka.PaginationCursor
			case "wp-raw":
				// No Model: the catalog says which columns are NULL.
				res.Columns = []asaka.Column{asaka.TextColumn("name", "Name").MakeSortable(), asaka.TextColumn("deleted_at", "Gone").MakeSortable()}
				res.PaginationMode = asaka.PaginationCursor
			}
		}
	})
	querySQL := func(path string) string {
		t.Helper()
		props := e.as("1").Get(path).AssertOK().JSON[map[string]any]()["props"].(map[string]any)
		sql := props["meta"].(map[string]any)["query_sql"].(string)
		return sql[strings.Index(sql, "ORDER BY"):]
	}
	for _, c := range []struct {
		path     string
		wantNull bool
	}{
		{"/admin/wp-parents?sort=name", false},
		{"/admin/wp-parents?sort=tag_id", true},
		{"/admin/wp-raw?sort=name", false},
		{"/admin/wp-raw?sort=deleted_at", true},
	} {
		if got := strings.Contains(querySQL(c.path), "IS NULL"); got != c.wantNull {
			t.Errorf("%s: the ORDER BY has an IS NULL term = %v, want %v: %s", c.path, got, c.wantNull, querySQL(c.path))
		}
	}
}

// F2: a create-option follows the field rules of the Resource that owns the target table.
func TestCreateOptionFollowsTheFieldRulesOfTheTargetResource(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		for _, res := range p.Resources {
			if res.Slug == "wp-tags" {
				res.Fields = []asaka.Field{asaka.TextInput("name", "Name").MakeRequired().EditableFor(wpNever)}
			}
		}
	})
	path := "/admin/wp-parents/_api/options/tag_id/create"
	wpStatus(t, "create option with a field that the user may not edit", e.as("1").PostJSON(path, map[string]any{"name": "blocked", "_screen": "create"}), http.StatusUnprocessableEntity)
	if got := e.scalar(t, `SELECT COUNT(*) FROM wp_tags WHERE name = 'blocked'`); got != "0" {
		t.Errorf("a refused create option wrote %s rows", got)
	}
}

// F3: a scoped panel writes the tenant it resolved, whatever the user submits; an update does not move a row. With AllTenants the submitted value stays.
func TestTheTenantColumnIsTheResolvedTenantOnEveryWrite(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		res := p.Resources[0]
		res.Fields = []asaka.Field{
			asaka.TextInput("name", "Name").MakeRequired(),
			asaka.TextInput("tenant_id", "Tenant"),
			asaka.BelongsToSelect("tag_id", "Tag", "wp_tags", "name").WithCreateOptionForm(
				asaka.FieldNode(asaka.TextInput("name", "Name").MakeRequired()),
				asaka.FieldNode(asaka.TextInput("tenant_id", "Tenant")),
			),
		}
		res.Relations[0].Fields = append(res.Relations[0].Fields, asaka.TextInput("tenant_id", "Tenant"))
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0]
	as := e.as("1")
	tenantOf := func(table, name string) string {
		t.Helper()
		return e.scalar(t, fmt.Sprintf(`SELECT tenant_id FROM %s WHERE name = '%s'`, table, name))
	}
	check := func(what, table, name, want string) {
		t.Helper()
		if got := tenantOf(table, name); got != want {
			t.Errorf("%s: tenant_id = %s, want %s", what, got, want)
		}
	}

	as.PostJSON("/admin/wp-parents", map[string]any{"name": "stored", "tenant_id": 2})
	check("store", "wp_parents", "stored", "1")
	wpStatus(t, "create option", as.PostJSON("/admin/wp-parents/_api/options/tag_id/create", map[string]any{"name": "opt", "tenant_id": 2, "_screen": "create"}), http.StatusCreated)
	check("create option", "wp_tags", "opt", "1")
	wpStatus(t, "related create", as.PostJSON(fmt.Sprintf("/admin/wp-parents/%d/related/children", parent.ID), map[string]any{"name": "kid", "tenant_id": 2}), http.StatusCreated)
	check("related create", "wp_children", "kid", "1")
	as.PostJSON("/admin/wp-parents/import.csv", map[string]any{"csv": "Name,Tenant\nimported,2\n"})
	check("import", "wp_parents", "imported", "1")
	as.PostJSON("/admin/wp-parents/import-async", map[string]any{"csv": "Name,Tenant\nasync-imported,2\n"})
	check("async import", "wp_parents", "async-imported", "1")

	// An update does not move the row.
	id := e.scalar(t, `SELECT id FROM wp_parents WHERE name = 'stored'`)
	as.PutJSON("/admin/wp-parents/"+id, map[string]any{"name": "stored-2", "tenant_id": 2})
	check("update", "wp_parents", "stored-2", "1")
	kid := e.scalar(t, `SELECT id FROM wp_children WHERE name = 'kid'`)
	wpStatus(t, "related update", as.PutJSON(fmt.Sprintf("/admin/wp-parents/%d/related/children/%s", parent.ID, kid), map[string]any{"name": "kid-2", "tenant_id": 2}), http.StatusOK)
	check("related update", "wp_children", "kid-2", "1")

	// With every tenant, the value that was sent stays.
	e.as("all").PostJSON("/admin/wp-parents", map[string]any{"name": "all-tenants", "tenant_id": 2})
	check("store with AllTenants", "wp_parents", "all-tenants", "2")
}

// F4: the user who may not edit the field of the reorder column does not reorder.
func TestReorderIsRefusedWhenTheReorderColumnIsNotEditable(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		for _, res := range p.Resources {
			if res.Slug == "wp-raw" {
				res.Fields = append(res.Fields, asaka.TextInput("sort_order", "Order").EditableFor(wpNever))
			}
		}
	})
	e.exec(t, `INSERT INTO wp_raw (name, created_at, updated_at) VALUES ('a', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP), ('b', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	a, b := e.scalar(t, `SELECT id FROM wp_raw WHERE name = 'a'`), e.scalar(t, `SELECT id FROM wp_raw WHERE name = 'b'`)
	var ia, ib int64
	_, _ = fmt.Sscan(a, &ia)
	_, _ = fmt.Sscan(b, &ib)
	wpStatus(t, "reorder", e.as("1").PostJSON("/admin/wp-raw/reorder", map[string]any{"ids": []int64{ib, ia}}), http.StatusForbidden)
	if got := e.scalar(t, `SELECT COUNT(*) FROM wp_raw WHERE sort_order <> 0`); got != "0" {
		t.Errorf("a refused reorder moved %s rows", got)
	}
}

// F3 on the raw paths: a Resource with no Model, scoped by tenant, writes the resolved tenant whatever the user submits.
func TestTheTenantColumnIsTheResolvedTenantOnTheRawPaths(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug: "wp-rawt", Table: "wp_rawt", Label: "Raw tenant", SingularLabel: "Raw tenant",
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields: []asaka.Field{
				asaka.TextInput("name", "Name").MakeRequired(),
				asaka.TextInput("tenant_id", "Tenant"),
				asaka.BelongsToSelect("opt_id", "Opt", "wp_rawo", "name").WithCreateOptionForm(
					asaka.FieldNode(asaka.TextInput("name", "Name").MakeRequired()),
					asaka.FieldNode(asaka.TextInput("tenant_id", "Tenant")),
				),
			},
			Relations: []asaka.RelationTab{{
				Slug: "kids", Label: "Kids", Table: "wp_rawk", ForeignKey: "rawt_id", CanCreate: true, CanUpdate: true,
				Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
				Fields:  []asaka.Field{asaka.TextInput("name", "Name"), asaka.TextInput("tenant_id", "Tenant")},
			}},
		})
	})
	idCol, ts := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	switch e.driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	tables := map[string]string{
		"wp_rawt": "name VARCHAR(190) NOT NULL, opt_id BIGINT NULL, tenant_id BIGINT NOT NULL DEFAULT 0",
		"wp_rawk": "rawt_id BIGINT NULL, name VARCHAR(190) NOT NULL, tenant_id BIGINT NOT NULL DEFAULT 0",
		"wp_rawo": "name VARCHAR(190) NOT NULL, tenant_id BIGINT NOT NULL DEFAULT 0",
	}
	for table, cols := range tables {
		e.exec(t, `DROP TABLE IF EXISTS `+table)
		e.exec(t, fmt.Sprintf(`CREATE TABLE %s (id %s, %s, created_at %s NULL, updated_at %s NULL)`, table, idCol, cols, ts, ts))
		t.Cleanup(func() { _, _ = db.From(e.ctx).ExecContext(context.Background(), `DROP TABLE IF EXISTS `+table) })
	}
	e.exec(t, `INSERT INTO wp_rawt (name, tenant_id, created_at, updated_at) VALUES ('parent', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	parent := e.scalar(t, `SELECT id FROM wp_rawt WHERE name = 'parent'`)
	as := e.as("1")
	check := func(what, table, name string) {
		t.Helper()
		if got := e.scalar(t, fmt.Sprintf(`SELECT tenant_id FROM %s WHERE name = '%s'`, table, name)); got != "1" {
			t.Errorf("%s: tenant_id = %s, want 1", what, got)
		}
	}

	as.PostJSON("/admin/wp-rawt", map[string]any{"name": "stored", "tenant_id": 2})
	check("raw store", "wp_rawt", "stored")
	wpStatus(t, "raw related create", as.PostJSON("/admin/wp-rawt/"+parent+"/related/kids", map[string]any{"name": "kid", "tenant_id": 2}), http.StatusCreated)
	check("raw related create", "wp_rawk", "kid")
	wpStatus(t, "raw create-option", as.PostJSON("/admin/wp-rawt/_api/options/opt_id/create", map[string]any{"name": "opt", "tenant_id": 2, "_screen": "create"}), http.StatusCreated)
	check("raw create-option", "wp_rawo", "opt")
	as.PostJSON("/admin/wp-rawt/import.csv", map[string]any{"csv": "Name,Tenant\nimported,2\n"})
	check("raw sync import", "wp_rawt", "imported")

	id := e.scalar(t, `SELECT id FROM wp_rawt WHERE name = 'stored'`)
	as.PutJSON("/admin/wp-rawt/"+id, map[string]any{"name": "stored-2", "tenant_id": 2})
	check("raw update", "wp_rawt", "stored-2")
}

// G5: a user of every tenant (AllTenants) is not scoped: the backup holds the rows of every tenant.
func TestBackupOfAUserOfEveryTenantHoldsEveryTenant(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) { p.BackupEnabled = true })
	wpSeed(t, e, WpParent{Name: "tenant-one-row", TenantID: 1}, WpParent{Name: "tenant-two-row", TenantID: 2})
	dump := func(tenant string) string {
		t.Helper()
		res := e.as(tenant).Get("/admin/backup.sql.gz").AssertOK()
		zr, err := gzip.NewReader(bytes.NewReader([]byte(res.Body)))
		if err != nil {
			t.Fatalf("the backup is not gzip: %v", err)
		}
		out, err := io.ReadAll(zr)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got := dump("all"); !strings.Contains(got, "tenant-one-row") || !strings.Contains(got, "tenant-two-row") {
		t.Errorf("the backup of AllTenants lacks a tenant: %s", got)
	}
	if got := dump("1"); !strings.Contains(got, "tenant-one-row") || strings.Contains(got, "tenant-two-row") {
		t.Errorf("the backup of tenant 1 is not tenant 1: %s", got)
	}
}

// G4: the tenant column of a tab is the child's: a child that is SkipTenant keeps it as an ordinary field.
func TestATabOfASkipTenantChildKeepsItsTenantColumnAsAField(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug: "wp-rawt", Table: "wp_rawt", Label: "Raw tenant", SingularLabel: "Raw tenant",
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name").MakeRequired()},
			Relations: []asaka.RelationTab{{
				Slug: "kids", Label: "Kids", Table: "wp_rawk", ForeignKey: "rawt_id", CanCreate: true, CanUpdate: true,
				Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
				Fields:  []asaka.Field{asaka.TextInput("name", "Name"), asaka.TextInput("tenant_id", "Data")},
			}},
		}, &asaka.Resource{
			// The table of the tab keeps a tenant_id of its own, which is data and not the tenant of the panel.
			Slug: "wp-rawk", Table: "wp_rawk", Label: "Raw kids", SingularLabel: "Raw kid", SkipTenant: true,
			Columns: []asaka.Column{asaka.TextColumn("name", "Name")},
			Fields:  []asaka.Field{asaka.TextInput("name", "Name"), asaka.TextInput("tenant_id", "Data")},
		})
	})
	idCol, ts := "BIGSERIAL PRIMARY KEY", "TIMESTAMPTZ"
	switch e.driver {
	case "mysql":
		idCol, ts = "BIGINT AUTO_INCREMENT PRIMARY KEY", "DATETIME(6)"
	case "sqlite":
		idCol, ts = "INTEGER PRIMARY KEY AUTOINCREMENT", "DATETIME"
	}
	for table, cols := range map[string]string{
		"wp_rawt": "name VARCHAR(190) NOT NULL, tenant_id BIGINT NOT NULL DEFAULT 0",
		"wp_rawk": "rawt_id BIGINT NULL, name VARCHAR(190) NOT NULL, tenant_id BIGINT NOT NULL DEFAULT 0",
	} {
		e.exec(t, `DROP TABLE IF EXISTS `+table)
		e.exec(t, fmt.Sprintf(`CREATE TABLE %s (id %s, %s, created_at %s NULL, updated_at %s NULL)`, table, idCol, cols, ts, ts))
		t.Cleanup(func() { _, _ = db.From(e.ctx).ExecContext(context.Background(), `DROP TABLE IF EXISTS `+table) })
	}
	e.exec(t, `INSERT INTO wp_rawt (name, tenant_id, created_at, updated_at) VALUES ('parent', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	parent := e.scalar(t, `SELECT id FROM wp_rawt WHERE name = 'parent'`)
	as := e.as("1")
	base := "/admin/wp-rawt/" + parent + "/related/kids"
	wpStatus(t, "create", as.PostJSON(base, map[string]any{"name": "kid", "tenant_id": 9}), http.StatusCreated)
	if got := e.scalar(t, `SELECT tenant_id FROM wp_rawk WHERE name = 'kid'`); got != "9" {
		t.Errorf("a create gave the ordinary field %s, want 9", got)
	}
	kid := e.scalar(t, `SELECT id FROM wp_rawk WHERE name = 'kid'`)
	wpStatus(t, "update", as.PutJSON(base+"/"+kid, map[string]any{"name": "kid", "tenant_id": 7}), http.StatusOK)
	if got := e.scalar(t, `SELECT tenant_id FROM wp_rawk WHERE name = 'kid'`); got != "7" {
		t.Errorf("an update left the ordinary field at %s, want 7", got)
	}
}

// WpScoreVal is a nullable number of a type of its own: it is NULL-able by its Scanner, not by its name.
type WpScoreVal struct{ sql.NullInt64 }

type WpScore struct {
	ID    int64
	Name  string
	Score WpScoreVal
}

func (WpScore) TableName() string { return "wp_scores" }

// G1: a field of a custom Scanner type can hold NULL, so the cursor pages cross the NULLs.
func TestCursorPagesSortedByAScannerTypedColumnShowEveryRowOnce(t *testing.T) {
	e := wpSetup(t, func(_ *wpEnv, p *asaka.Panel) {
		p.Register(&asaka.Resource{
			Slug: "wp-scores", Model: asaka.Model[WpScore](), Label: "Scores", SingularLabel: "Score", SkipTenant: true,
			Columns:        []asaka.Column{asaka.TextColumn("name", "Name"), asaka.TextColumn("score", "Score").MakeSortable()},
			Fields:         []asaka.Field{asaka.TextInput("name", "Name")},
			PaginationMode: asaka.PaginationCursor, PerPage: 1,
		})
	})
	idCol := "BIGSERIAL PRIMARY KEY"
	switch e.driver {
	case "mysql":
		idCol = "BIGINT AUTO_INCREMENT PRIMARY KEY"
	case "sqlite":
		idCol = "INTEGER PRIMARY KEY AUTOINCREMENT"
	}
	e.exec(t, `DROP TABLE IF EXISTS wp_scores`)
	e.exec(t, fmt.Sprintf(`CREATE TABLE wp_scores (id %s, name VARCHAR(190) NOT NULL, score BIGINT NULL)`, idCol))
	t.Cleanup(func() { _, _ = db.From(e.ctx).ExecContext(context.Background(), `DROP TABLE IF EXISTS wp_scores`) })
	e.exec(t, `INSERT INTO wp_scores (name, score) VALUES ('n5', 5), ('null-a', NULL), ('n7', 7), ('null-b', NULL)`)
	for _, dir := range []string{"asc", "desc"} {
		seen := map[string]int{}
		cursor := ""
		for i := 0; i < 8; i++ {
			props := e.as("1").Get("/admin/wp-scores?sort=score&dir=" + dir + "&cursor=" + cursor).AssertOK().JSON[map[string]any]()["props"].(map[string]any)
			for _, rec := range props["records"].([]any) {
				seen[rec.(map[string]any)["name"].(string)]++
			}
			if cursor, _ = props["meta"].(map[string]any)["next_cursor"].(string); cursor == "" {
				break
			}
		}
		if len(seen) != 4 {
			t.Errorf("%s: the pages showed %v, want the 4 rows", dir, seen)
		}
		for name, n := range seen {
			if n != 1 {
				t.Errorf("%s: %s shown %d times", dir, name, n)
			}
		}
	}
}

// S5: a queued export carries the gate of the target table, so its file shows no label of another tenant.
func TestQueuedExportShowsNoLabelOfAnotherTenant(t *testing.T) {
	_, _, dialect := mbDriver(t)
	p := qcPanel(dialect, true)
	p.Register(&asaka.Resource{
		Slug: "plain-items", Table: "qc_plain", Label: "Plain items", SkipTenant: true,
		Columns: []asaka.Column{asaka.TextColumn("name", "Name"), asaka.BelongsToColumn("item_id", "Item", "pk_items", "name")},
	})
	e := qcSetupManual(t, p, false)
	queued := queuetest.New(e.client)
	exec := func(q string) {
		t.Helper()
		if _, err := db.From(e.ctx).ExecContext(e.ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`ALTER TABLE qc_plain ADD COLUMN item_id BIGINT NULL`)
	mine := pkSeed(t, e.client, PkItem{Name: "my-item", TenantID: 1})
	theirs := pkSeed(t, e.client, PkItem{Name: "their-item", TenantID: 2})
	exec(fmt.Sprintf(`INSERT INTO qc_plain (name, item_id) VALUES ('p1', %d), ('p2', %d)`, mine.ID, theirs.ID))

	name := e.as("7", "1").PostJSON("/admin/plain-items/export-async", nil).AssertAccepted().JSON[map[string]any]()["filename"].(string)
	e.client.Attempt(queued.Pushed[asaka.ExportCSV]()[0].Job).AssertSucceeded()
	got := e.as("7", "1").Get("/admin/exports/" + name).AssertOK().Body
	if !strings.Contains(got, "my-item") || strings.Contains(got, "their-item") {
		t.Errorf("the file = %q, want my-item and not their-item", got)
	}
}

// C10: a required field that the user cannot send is filled from its default.
func TestCreateFillsANotEditableRequiredFieldFromItsDefault(t *testing.T) {
	e := wpSetup(t)
	wpStatus(t, "create", e.as("1").PostJSON("/admin/wp-docs", map[string]any{"name": "d"}), http.StatusFound)
	if got := e.scalar(t, `SELECT kind FROM wp_docs WHERE name = 'd'`); got != "std" {
		t.Errorf("kind = %q, want the default std", got)
	}
}

// C2: the modal sends every field, with the defaults or the values of the row: no 422 unless a value changed.
func TestModalShapedPayloadsAreNotRefusedUnlessAValueChanged(t *testing.T) {
	e := wpSetup(t)
	as := e.as("1")
	notRefused := func(what string, res *webtest.Response) {
		t.Helper()
		if res.Status == http.StatusUnprocessableEntity {
			t.Errorf("%s: 422 %s", what, res.Body)
		}
	}
	notRefused("create with the defaults", as.PostJSON("/admin/wp-docs", map[string]any{"name": "c1", "due": "", "active": false, "meta": "", "kind": "std"}))
	due := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	doc := wpSeed(t, e, WpDoc{Name: "d", Due: &due, Active: true, Meta: `{"a":1,"b":[1,2]}`, Kind: "k"})[0]
	url := fmt.Sprintf("/admin/wp-docs/%d", doc.ID)
	notRefused("edit with the values of the row", as.PutJSON(url, map[string]any{
		"name": "d2", "due": "2026-01-02T00:00:00Z", "active": "1", "meta": `{ "a": 1, "b": [1, 2] }`, "kind": "k"}))
	notRefused("edit with a date of another shape", as.PutJSON(url, map[string]any{"name": "d3", "due": "2026-01-02", "active": true, "meta": `{"b":[1,2],"a":1}`, "kind": "k"}))
	for what, change := range map[string]map[string]any{
		"another date": {"due": "2026-02-03"}, "a flag turned off": {"active": false}, "another JSON": {"meta": `{"a":2}`},
	} {
		payload := map[string]any{"name": "d4", "due": "2026-01-02", "active": true, "meta": `{"a":1,"b":[1,2]}`, "kind": "k"}
		for k, v := range change {
			payload[k] = v
		}
		wpStatus(t, what, as.PutJSON(url, payload), http.StatusUnprocessableEntity)
	}
	wpStatus(t, "create with a changed value", as.PostJSON("/admin/wp-docs", map[string]any{"name": "c2", "due": "2026-05-05", "kind": "std"}), http.StatusUnprocessableEntity)
}

// C9: a row that BeforeCreate refuses is reported with its message.
func TestSyncImportReportsTheMessageOfARefusedRow(t *testing.T) {
	e := wpSetup(t)
	as := e.as("1")
	as.PostJSON("/admin/wp-raw/import.csv", map[string]any{"csv": "name\nfine\nbad\n"})
	if f := as.Get("/admin/wp-raw").AssertOK().Prop[string]("flash"); !strings.Contains(f, "bad name") {
		t.Errorf("flash = %q, want the message of the hook", f)
	}
}

// S6: a live update never carries a field that the user may not see.
func TestLiveUpdateLeavesOutHiddenFields(t *testing.T) {
	e := fpSetup(t, func(run *rsRun) *asaka.Resource {
		return fpResource("fp-live", run, func(res *asaka.Resource) {
			res.Fields[3] = res.Fields[3].WithAfterStateUpdated(func(_ context.Context, _ map[string]any, set func(string, any)) {
				set("wholesale", fpSecret)
				set("margin", fpMargin)
				set("name", "shown")
			})
		})
	})
	body := map[string]any{"changed_field": "note", "state": map[string]any{}}
	user := e.as(false).PostJSON("/admin/fp-live/live", body).AssertOK().Body
	if strings.Contains(user, fpSecret) || strings.Contains(user, fpMargin) || strings.Contains(user, "wholesale") || !strings.Contains(user, "shown") {
		t.Errorf("live update for a user = %s", user)
	}
	if admin := e.as(true).PostJSON("/admin/fp-live/live", body).AssertOK().Body; !strings.Contains(admin, fpSecret) {
		t.Errorf("live update for an admin = %s, want the wholesale", admin)
	}
}

// S10: the version of a record does not move when only a column hidden from the user changed.
func TestVersionGivesNoSignalOfAHiddenColumn(t *testing.T) {
	e := fpSetup(t)
	item := fpSeed(t, e)[0]
	id := fmt.Sprint(item.ID)
	user, admin := e.as(false), e.as(true)
	opened := user.Get("/admin/fp-items/" + id + "/edit").AssertOK().Prop[string]("record_version")
	if opened == "" {
		t.Fatal("the edit page has no version")
	}
	// Only the hidden column changes (a save by an admin would move updated_at too).
	if _, err := db.From(e.ctx).ExecContext(e.ctx, fmt.Sprintf(`UPDATE fp_items SET wholesale = 'CHANGED-SECRET' WHERE id = %s`, id)); err != nil {
		t.Fatal(err)
	}
	if again := user.Get("/admin/fp-items/" + id + "/edit").AssertOK().Prop[string]("record_version"); again != opened {
		t.Errorf("the version moved from %s to %s because a hidden column changed", opened, again)
	}
	res := user.PutJSON("/admin/fp-items/"+id, map[string]any{"name": "Renamed", "note": item.Note, "_version": opened})
	if res.Status == http.StatusConflict || strings.Contains(res.Body, "CHANGED-SECRET") {
		t.Errorf("a hidden column made a 409: %s", res.Body)
	}
	// A visible column still does.
	admin.PutJSON("/admin/fp-items/"+id, map[string]any{"name": "Admin was here", "wholesale": "x", "margin": "1", "note": item.Note}).AssertStatus(http.StatusSeeOther)
	if res := user.PutJSON("/admin/fp-items/"+id, map[string]any{"name": "Late", "note": item.Note, "_version": opened}); res.Status != http.StatusConflict {
		t.Errorf("a change of a visible column answered %d, want 409", res.Status)
	}
}

// C3, R1: a tab with a field that is no column of the Model writes by SQL, after the Resource has read the row, and its hooks run.
func TestATabWithAFieldThatIsNoColumnOfTheModelWritesBySQL(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		tab := &p.Resources[0].Relations[0]
		tab.Fields = append(tab.Fields, asaka.TextInput("secret_note", "Note"))
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0].ID
	kid := wpKid(t, e, parent, "kid", 1)
	wpStatus(t, "update", e.as("1").PutJSON(fmt.Sprintf("/admin/wp-parents/%d/related/children/%d", parent, kid), map[string]any{"name": "kid", "secret_note": "raw-note"}), http.StatusOK)
	if got := e.scalar(t, fmt.Sprintf(`SELECT secret_note FROM wp_children WHERE id = %d`, kid)); got != "raw-note" {
		t.Errorf("secret_note = %q", got)
	}
	if n := e.took("child.before_update"); n != 1 {
		t.Errorf("the hook ran %d times, want 1", n)
	}
}

func TestATabCreateTakesTheDefaultOfAnAbsentField(t *testing.T) {
	e := wpSetup(t, func(e *wpEnv, p *asaka.Panel) {
		tab := &p.Resources[0].Relations[0]
		tab.Fields = []asaka.Field{asaka.TextInput("name", "Name").MakeRequired().WithDefault("from-default")}
	})
	parent := wpSeed(t, e, WpParent{Name: "p", TenantID: 1})[0].ID
	wpStatus(t, "create", e.as("1").PostJSON(fmt.Sprintf("/admin/wp-parents/%d/related/children", parent), map[string]any{}), http.StatusCreated)
	if e.scalar(t, `SELECT COUNT(*) FROM wp_children WHERE name = 'from-default'`) != "1" {
		t.Error("the default of the absent field was not used")
	}
}

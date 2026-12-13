package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

type rhChange struct {
	Column, Label string
	Old, New      any
	Restorable    bool
}
type rhEntry struct {
	ID              int64
	Action, Summary string
	CreatedAt       string `json:"created_at"`
	Changes         []rhChange
	Restorable      bool
	Reason          string
}
type rhList struct {
	Data []rhEntry
	Page int
	More bool `json:"has_more"`
}

func rhGet(t *testing.T, e *mbEnv, path string) rhList {
	t.Helper()
	response := e.http("1").Get(path).AssertOK()
	var out rhList
	if err := json.Unmarshal([]byte(response.Body), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func rhSetup(t *testing.T, mutate ...func(*asaka.Panel)) *mbEnv {
	t.Helper()
	return mbSetup(t, func(p *asaka.Panel) {
		p.WithRecordHistory(true)
		for _, fn := range mutate {
			fn(p)
		}
	})
}
func rhInsert(t *testing.T, e *mbEnv, slug string, id int64, action, changes string) {
	t.Helper()
	q, args := e.panel.Dialect.RewriteSQLWithArgs(`INSERT INTO activity_logs (resource_slug,record_id,action,summary,changes,created_at) VALUES ($1,$2,$3,$4,$5,$6)`, slug, id, action, "History entry", changes, time.Now())
	if _, err := db.From(e.ctx).ExecContext(e.ctx, q, args...); err != nil {
		t.Fatal(err)
	}
}
func rhRestore(t *testing.T, e *mbEnv, slug string, id, entry int64, force bool, version string, want int) string {
	t.Helper()
	if version == "" {
		version = stVersion(t, e, slug, id)
	}
	response := e.http("1").PostJSON(fmt.Sprintf("/admin/%s/%d/history/%d/restore", slug, id, entry), map[string]any{"expected_version": version, "force": force}).AssertStatus(want)
	return response.Body
}
func rhRoundTrip(t *testing.T) {
	t.Helper()
	before, after := 0, 0
	e := rhSetup(t, func(p *asaka.Panel) {
		p.Resources[0].Hooks = asaka.ResourceHooks{
			BeforeUpdate: func(_ context.Context, _ int64, data map[string]any) (map[string]any, error) {
				before++
				return data, nil
			},
			AfterUpdate: func(context.Context, int64, map[string]any) error { after++; return nil },
		}
	})
	o := e.seedOrder(t, MbOrder{Title: "Before", Qty: 3, Status: "draft"})
	path := stURL("mb-orders", o.ID)
	e.http("1").PutJSON(path, map[string]any{"title": "After", "qty": 5, "status": "draft"}).AssertStatus(http.StatusFound)
	history := rhGet(t, e, path+"/history")
	if len(history.Data) != 1 || !history.Data[0].Restorable || len(history.Data[0].Changes) != 2 {
		t.Fatalf("history: %+v", history)
	}
	if _, err := time.Parse(time.RFC3339, history.Data[0].CreatedAt); err != nil {
		t.Fatal(err)
	}
	entry := history.Data[0].ID
	e.events.reset()
	rhRestore(t, e, "mb-orders", o.ID, entry, false, "", 200)
	got := e.order(t, o.ID)
	if got.Title != "Before" || got.Qty != 3 || got.Status != "draft" {
		t.Fatalf("restored: %+v", got)
	}
	if before != 2 || after != 2 || len(e.events.snapshot().orderUpdated) != 1 {
		t.Fatalf("hooks before=%d after=%d events=%+v", before, after, e.events.snapshot())
	}
	logs := e.activity(t, "mb-orders")
	if len(logs) != 2 || logs[1].Action != "history_restored" || logs[1].Changes == nil || !strings.Contains(logs[1].Summary, "to before entry #") {
		t.Fatalf("logs: %+v", logs)
	}
	var changes map[string]map[string]any
	if err := json.Unmarshal([]byte(*logs[1].Changes), &changes); err != nil {
		t.Fatal(err)
	}
	if changes["title"]["old"] != "After" || changes["title"]["new"] != "Before" {
		t.Fatalf("audit: %+v", changes)
	}
	latest := rhGet(t, e, path+"/history")
	if latest.Data[0].Restorable {
		t.Fatal("a history restore must not itself be restorable")
	}
	rhRestore(t, e, "mb-orders", o.ID, latest.Data[0].ID, false, "", 422)
}
func TestRecordHistoryRoundTrip(t *testing.T) { rhRoundTrip(t) }

func TestRecordHistoryPaginationAndVisibility(t *testing.T) {
	e := rhSetup(t, func(p *asaka.Panel) {
		p.Resources[0].Fields = []asaka.Field{asaka.TextInput("title", "Title"), asaka.NumberInput("qty", "Qty").VisibleFor(func(*web.Request) bool { return false }), asaka.HiddenInput("note"), asaka.PasswordInput("slug", "Password")}
	})
	o := e.seedOrder(t, MbOrder{Title: "Now"})
	path := stURL("mb-orders", o.ID) + "/history"
	for i := 0; i < 23; i++ {
		rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Then","new":"Now"},"qty":{"old":1,"new":2},"note":{"old":"private","new":"secret"},"slug":{"old":"private","new":"secret"},"unknown":{"old":1,"new":2}}`)
	}
	first := rhGet(t, e, path)
	second := rhGet(t, e, path+"?page=2")
	if len(first.Data) != 20 || !first.More || len(second.Data) != 3 || second.More || first.Data[19].ID <= second.Data[0].ID {
		t.Fatalf("pages: %+v %+v", first, second)
	}
	for i, entry := range first.Data {
		if len(entry.Changes) != 1 || entry.Changes[0].Column != "title" || i > 0 && entry.ID >= first.Data[i-1].ID {
			t.Fatalf("entry: %+v", entry)
		}
	}
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"qty":{"old":1,"new":2}}`)
	hidden := rhGet(t, e, path).Data[0]
	if len(hidden.Changes) != 0 || hidden.Restorable {
		t.Fatalf("hidden: %+v", hidden)
	}
}

func TestRecordHistoryConflictsForceStaleAndValidation(t *testing.T) {
	e := rhSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "Later", Qty: 9})
	path := stURL("mb-orders", o.ID) + "/history"
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Before","new":"After"}}`)
	entry := rhGet(t, e, path).Data[0].ID
	stale := stVersion(t, e, "mb-orders", o.ID)
	body := rhRestore(t, e, "mb-orders", o.ID, entry, false, "", 409)
	if !strings.Contains(body, `"conflicts"`) || !strings.Contains(body, "Later") || e.order(t, o.ID).Title != "Later" || len(e.activity(t, "mb-orders")) != 1 {
		t.Fatalf("conflicts: %s", body)
	}
	rhRestore(t, e, "mb-orders", o.ID, entry, true, "", 200)
	if e.order(t, o.ID).Title != "Before" {
		t.Fatal("force did not restore")
	}
	body = rhRestore(t, e, "mb-orders", o.ID, entry, true, stale, 409)
	if !strings.Contains(body, `"code":"stale"`) {
		t.Fatalf("stale: %s", body)
	}
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"","new":"Before"}}`)
	invalid := rhGet(t, e, path).Data[0].ID
	rhRestore(t, e, "mb-orders", o.ID, invalid, false, "", 422)
	if e.order(t, o.ID).Title != "Before" || len(e.activity(t, "mb-orders")) != 3 {
		t.Fatal("validation failure wrote data")
	}
	rhInsert(t, e, "mb-orders", o.ID, "created", `{"title":{"old":"x","new":"Before"}}`)
	rhRestore(t, e, "mb-orders", o.ID, rhGet(t, e, path).Data[0].ID, true, "", 422)
}

func TestRecordHistorySkippedAndPermissions(t *testing.T) {
	e := rhSetup(t, func(p *asaka.Panel) {
		p.Resources[0].Fields = []asaka.Field{
			asaka.TextInput("title", "Title").MakeRequired(), asaka.NumberInput("qty", "Qty").EditableFor(func(*web.Request) bool { return false }), asaka.FileUploadInput("note", "File"), asaka.TextInput("status", "Status").MakeDisabled(),
		}
	})
	note := "new-file"
	o := e.seedOrder(t, MbOrder{Title: "After", Qty: 9, Note: &note, Status: "draft"})
	path := stURL("mb-orders", o.ID) + "/history"
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Before","new":"After"},"qty":{"old":3,"new":9},"note":{"old":"old-file","new":"new-file"},"status":{"old":"sent","new":"draft"}}`)
	entry := rhGet(t, e, path).Data[0].ID
	body := rhRestore(t, e, "mb-orders", o.ID, entry, false, "", 200)
	var out struct {
		Skipped []struct{ Column, Reason string }
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Skipped) != 3 {
		t.Fatalf("skipped: %s", body)
	}
	got := e.order(t, o.ID)
	if got.Title != "Before" || got.Qty != 9 || *got.Note != "new-file" || got.Status != "draft" {
		t.Fatalf("partial: %+v", got)
	}
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"qty":{"old":3,"new":9}}`)
	rhRestore(t, e, "mb-orders", o.ID, rhGet(t, e, path).Data[0].ID, false, "", 422)
}

func TestRecordHistoryAuthorizationAndAvailability(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*asaka.Panel)
	}{
		{"off", func(p *asaka.Panel) { p.WithRecordHistory(false) }},
		{"logging off", func(p *asaka.Panel) { p.EnableActivityLog = false }},
		{"no model", func(p *asaka.Panel) { p.Resources[0].Model = nil }},
		{"no changes", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := rhSetup(t, func(p *asaka.Panel) {
				if tc.mutate != nil {
					tc.mutate(p)
				}
			})
			o := e.seedOrder(t, MbOrder{Title: "Hello"})
			path := stURL("mb-orders", o.ID) + "/history"
			if tc.name == "no changes" {
				if _, err := db.From(e.ctx).ExecContext(e.ctx, `ALTER TABLE activity_logs DROP COLUMN changes`); err != nil {
					t.Fatal(err)
				}
			}
			e.http("1").Get(path).AssertStatus(404)
			e.http("1").PostJSON(path+"/1/restore", map[string]any{}).AssertStatus(404)
			e.http("").PostJSON(path+"/1/restore", map[string]any{}).AssertStatus(404)
		})
	}
	for _, hide := range []bool{false, true} {
		t.Run(fmt.Sprint("view policy ", hide), func(t *testing.T) {
			e := rhSetup(t, func(p *asaka.Panel) {
				p.Resources[0].Policy.CanViewRecord = func(*web.Request, map[string]any) bool { return false }
				if hide {
					p.Resources[0].Policy.CanView = func(*web.Request) bool { return false }
				}
			})
			o := e.seedOrder(t, MbOrder{Title: "Hello"})
			path := stURL("mb-orders", o.ID)
			detail := e.http("1").Get(path)
			e.http("1").Get(path + "/history").AssertStatus(detail.Status)
		})
	}
	e := rhSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "Hello", TenantID: 2})
	path := stURL("mb-orders", o.ID)
	e.http("1").Get(path + "/history").AssertStatus(404)
	e.http("1").PostJSON(path+"/history/1/restore", map[string]any{}).AssertStatus(404)
	own := e.seedOrder(t, MbOrder{Title: "Own"})
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Before","new":"Hello"}}`)
	rhRestore(t, e, "mb-orders", own.ID, 1, true, "", 404)
	rhInsert(t, e, "other-resource", own.ID, "updated", `{"title":{"old":"Before","new":"Own"}}`)
	rhRestore(t, e, "mb-orders", own.ID, 2, true, "", 404)
}

func TestRecordHistoryModelHookRefusal(t *testing.T) {
	e := rhSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "After", Status: "locked"})
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Before","new":"After"}}`)
	entry := rhGet(t, e, stURL("mb-orders", o.ID)+"/history").Data[0].ID
	rhRestore(t, e, "mb-orders", o.ID, entry, false, "", 422)
	if e.order(t, o.ID).Title != "After" || len(e.activity(t, "mb-orders")) != 1 || len(e.events.snapshot().orderUpdated) != 0 {
		t.Fatal("model hook refusal wrote data")
	}
}

func TestRecordHistoryNonIntegerKey(t *testing.T) {
	e := rhSetup(t)
	tag := MbTag{Name: "Tag"}
	if err := model.Create(e.ctx, &tag); err != nil {
		t.Fatal(err)
	}
	// Entries of a uuid key have no record_id: no History section and no routes.
	path := fmt.Sprintf("/admin/mb-tags/%v", tag.ID)
	e.http("1").Get(path + "/history").AssertNotFound()
	e.http("1").PostJSON(path+"/history/1/restore", map[string]any{}).AssertNotFound()
	e.page("1").Get(path).AssertOK().AssertDontSee(`"record_history":true`)
}

func TestRecordHistoryExactNumbersAndNullableValues(t *testing.T) {
	e := rhSetup(t)
	note := "After"
	o := e.seedOrder(t, MbOrder{Title: "After", Qty: 9007199254740993, Note: &note})
	path := stURL("mb-orders", o.ID) + "/history"
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"qty":{"old":9007199254740991,"new":9007199254740992}}`)
	entry := rhGet(t, e, path).Data[0].ID
	rhRestore(t, e, "mb-orders", o.ID, entry, false, "", 409)
	rhRestore(t, e, "mb-orders", o.ID, entry, true, "", 200)
	if e.order(t, o.ID).Qty != 9007199254740991 {
		t.Fatal("large integer was rounded")
	}
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"note":{"old":"Before","new":"After"}}`)
	rhRestore(t, e, "mb-orders", o.ID, rhGet(t, e, path).Data[0].ID, false, "", 200)
	if got := e.order(t, o.ID).Note; got == nil || *got != "Before" {
		t.Fatal("nullable string not restored")
	}
}

func TestRecordHistoryDoctorMissingChanges(t *testing.T) {
	e := rhSetup(t)
	if _, err := db.From(e.ctx).ExecContext(e.ctx, `ALTER TABLE activity_logs DROP COLUMN changes`); err != nil {
		t.Fatal(err)
	}
	notes := strings.Join(e.panel.DoctorNotes(e.ctx), "\n")
	if !strings.Contains(notes, "WithRecordHistory") || !strings.Contains(notes, `no "changes" column`) {
		t.Fatal(notes)
	}
}

func TestRecordHistoryUpdatePolicyAndPageProps(t *testing.T) {
	e := rhSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "protected"})
	path := stURL("mb-orders", o.ID)
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Before","new":"protected"}}`)
	history := rhGet(t, e, path+"/history")
	if history.Data[0].Restorable {
		t.Fatal("update-denied history is restorable")
	}
	// Use an explicit version because the edit page is correctly forbidden.
	rhRestore(t, e, "mb-orders", o.ID, history.Data[0].ID, false, "any-version", 403)
	view := e.page("1").Get(path).AssertOK()
	var page struct{ Props map[string]any }
	if err := json.Unmarshal([]byte(view.Body), &page); err != nil {
		t.Fatal(err)
	}
	if page.Props["record_history"] != true || page.Props["record_version"] == "" {
		t.Fatalf("props: %+v", page.Props)
	}
	e.panel.WithRecordHistory(false)
	view = e.page("1").Get(path).AssertOK()
	if err := json.Unmarshal([]byte(view.Body), &page); err != nil {
		t.Fatal(err)
	}
	if page.Props["record_history"] != false {
		t.Fatal("disabled history exposed")
	}
}

func TestRecordHistoryModelPolicyAndReadScope(t *testing.T) {
	e := mpSetup(t, func(p *asaka.Panel) {
		p.WithRecordHistory(true)
		p.EnableActivityLog = true
		r := mpDocResource("history-scoped", asaka.ModelPolicy(asaka.Abilities[MpDoc, MpUser]{
			View: mpView, Update: mpUpdate,
			Scope: func(_ context.Context, u *MpUser, q *model.Builder[MpDoc]) *model.Builder[MpDoc] {
				return q.WhereEq("owner_id", u.ID)
			},
		}), &mpRun{})
		p.Register(r)
	})
	q := e.panel.Dialect.RewriteSQL(`CREATE TABLE activity_logs (id BIGSERIAL PRIMARY KEY, resource_slug VARCHAR(190), record_id BIGINT NULL, action VARCHAR(190), summary TEXT, changes TEXT NULL, created_at TIMESTAMPTZ NULL)`)
	if _, err := db.From(e.ctx).ExecContext(e.ctx, q); err != nil {
		t.Fatal(err)
	}
	mine := e.seed(t, MpDoc{Title: "Mine", OwnerID: 1, Private: true})
	theirs := e.seed(t, MpDoc{Title: "Theirs", OwnerID: 2, Private: true})
	for _, tc := range []struct {
		slug   string
		id     int64
		status int
	}{
		{"mp-docs", theirs.ID, 403}, {"mp-hidden", theirs.ID, 404}, {"history-scoped", theirs.ID, 404}, {"history-scoped", mine.ID, 200},
	} {
		path := fmt.Sprintf("/admin/%s/%d", tc.slug, tc.id)
		client := e.as(&MpUser{ID: 1, Editor: true})
		client.Get(path).AssertStatus(tc.status)
		client.Get(path + "/history").AssertStatus(tc.status)
		if tc.status != 200 {
			client.PostJSON(path+"/history/1/restore", map[string]any{}).AssertStatus(tc.status)
		}
	}
	// Edit must evaluate model-policy view access before stripping policy columns.
	e.as(&MpUser{ID: 1, Editor: true}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(fmt.Sprintf("/admin/mp-docs/%d/edit", mine.ID)).AssertOK().AssertSee(`"record_history":true`)
}

func TestRecordHistoryTextAndNullConflicts(t *testing.T) {
	e := rhSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "After "})
	path := stURL("mb-orders", o.ID) + "/history"
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"title":{"old":"Before","new":"After"}}`)
	rhRestore(t, e, "mb-orders", o.ID, rhGet(t, e, path).Data[0].ID, false, "", 409)
	rhInsert(t, e, "mb-orders", o.ID, "updated", `{"note":{"old":"Before","new":""}}`)
	rhRestore(t, e, "mb-orders", o.ID, rhGet(t, e, path).Data[0].ID, false, "", 409)
}

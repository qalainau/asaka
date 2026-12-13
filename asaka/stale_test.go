package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

// v0.25: a save that was written for an older version of the record is refused.
// The tests run on the table path (st-plain: Table "mb_orders", no Model) and on
// the Model path (st-model), on SQLite, PostgreSQL and MySQL.

type stCounts struct {
	before, after atomic.Int32
	gate          atomic.Pointer[stGate]
}

// stGate holds the first BeforeUpdate until n have arrived, so that concurrent saves truly overlap.
type stGate struct {
	n       int32
	arrived atomic.Int32
	met     chan struct{}
}

func newStGate(n int32) *stGate { return &stGate{n: n, met: make(chan struct{})} }

// wait reports whether all n arrived in time.
func (g *stGate) wait() bool {
	if g.arrived.Add(1) == g.n {
		close(g.met)
	}
	select {
	case <-g.met:
		return true
	case <-time.After(5 * time.Second):
		return false
	}
}

func stHooks(c *stCounts) asaka.ResourceHooks {
	return asaka.ResourceHooks{
		BeforeUpdate: func(_ context.Context, _ int64, d map[string]any) (map[string]any, error) {
			c.before.Add(1)
			if g := c.gate.Load(); g != nil {
				g.wait()
			}
			return d, nil
		},
		AfterUpdate: func(context.Context, int64, map[string]any) error {
			c.after.Add(1)
			return nil
		},
	}
}

func stFields() []asaka.Field {
	return []asaka.Field{
		asaka.TextInput("title", "Title").MakeRequired(),
		asaka.NumberInput("qty", "Qty"),
		asaka.TextInput("status", "Status"),
		asaka.PasswordInput("slug", "Secret"),
		asaka.HiddenInput("note"),
	}
}

func stResource(slug string, c *stCounts, mutate func(*asaka.Resource)) *asaka.Resource {
	res := &asaka.Resource{
		Slug: slug, Table: "mb_orders", Label: "Orders", SingularLabel: "Order", SoftDeletes: true,
		Columns: []asaka.Column{asaka.TextColumn("title", "Title"), asaka.TextColumn("qty", "Qty")},
		Fields:  stFields(),
		Hooks:   stHooks(c),
		Policy: asaka.Policy{
			CanUpdateRecord: func(_ *web.Request, record map[string]any) bool { return fmt.Sprint(record["title"]) != "protected" },
		},
	}
	if mutate != nil {
		mutate(res)
	}
	return res
}

func stSetup(t *testing.T) (*mbEnv, *stCounts) {
	t.Helper()
	c := &stCounts{}
	e := mbSetup(t, func(p *asaka.Panel) {
		p.Register(
			stResource("st-plain", c, nil),
			stResource("st-model", c, func(r *asaka.Resource) { r.Table = ""; r.Model = asaka.Model[MbOrder]() }),
			stResource("st-lww", c, func(r *asaka.Resource) { r.LastWriteWins = true }),
			stResource("st-lww-model", c, func(r *asaka.Resource) {
				r.Table = ""
				r.Model = asaka.Model[MbOrder]()
				r.LastWriteWins = true
			}),
			stResource("st-open", c, func(r *asaka.Resource) { r.Policy = asaka.Policy{} }),
			stResource("st-open-model", c, func(r *asaka.Resource) { r.Table = ""; r.Model = asaka.Model[MbOrder](); r.Policy = asaka.Policy{} }),
			stResource("st-select", c, func(r *asaka.Resource) {
				r.Fields = []asaka.Field{asaka.TextInput("title", "Title"), asaka.SelectInput("status", "Status", []asaka.Option{{Value: "draft", Label: "Draft"}, {Value: "open", Label: "Open"}})}
			}),
			stResource("st-select-model", c, func(r *asaka.Resource) {
				r.Table = ""
				r.Model = asaka.Model[MbOrder]()
				r.Fields = []asaka.Field{asaka.TextInput("title", "Title"), asaka.SelectInput("status", "Status", []asaka.Option{{Value: "draft", Label: "Draft"}, {Value: "open", Label: "Open"}})}
			}),
			stResource("st-denied", c, func(r *asaka.Resource) {
				r.Policy = asaka.Policy{CanUpdate: func(*web.Request) bool { return false }}
			}),
		)
	})
	return e, c
}

// stPaths are the two write paths that every test runs.
var stPaths = []string{"st-plain", "st-model"}

func stURL(slug string, id int64) string { return fmt.Sprintf("/admin/%s/%d", slug, id) }

// stProps reads the props of the edit page.
func stProps(t *testing.T, e *mbEnv, tenant, slug string, id int64) map[string]any {
	t.Helper()
	res := e.page(tenant).Get(stURL(slug, id) + "/edit").AssertOK()
	var page struct {
		Props map[string]any `json:"props"`
	}
	if err := json.Unmarshal([]byte(res.Body), &page); err != nil {
		t.Fatalf("edit page: %v\n%s", err, res.Body)
	}
	return page.Props
}

// stVersion is the version that the edit page hands to the form.
func stVersion(t *testing.T, e *mbEnv, slug string, id int64) string {
	t.Helper()
	v, _ := stProps(t, e, "1", slug, id)["record_version"].(string)
	if v == "" {
		t.Fatalf("%s: the edit page has no record_version", slug)
	}
	return v
}

func stBody(title string, qty int, extra map[string]any) map[string]any {
	b := map[string]any{"title": title, "qty": qty, "status": "draft", "slug": "", "note": "kept"}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

type stStale struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Version string `json:"version"`
	Changed []struct {
		Field   string `json:"field"`
		Label   string `json:"label"`
		Current any    `json:"current"`
	} `json:"changed"`
}

func stDecode(t *testing.T, body string) stStale {
	t.Helper()
	var s stStale
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatalf("not a stale body: %v\n%s", err, body)
	}
	return s
}

// 1: the second save with the same version is a 409 that lists the changed fields; the row stays.
func TestStaleSecondSaveIsRefused(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, c := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			v := stVersion(t, e, slug, o.ID)

			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, map[string]any{"_version": v})).AssertStatus(http.StatusFound)
			versionAfterA := stVersion(t, e, slug, o.ID)
			before, after := c.before.Load(), c.after.Load()
			activityBefore := len(e.activity(t, slug))
			updatedBefore := len(e.events.snapshot().orderUpdated)

			res := e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 3, map[string]any{
				"_version": v,
				// The form's values when the page opened; they only name the changed fields.
				"_original": stBody("orig", 3, nil),
			}))
			res.AssertStatus(http.StatusConflict)
			s := stDecode(t, res.Body)
			if s.Code != "stale" || s.Message != "Someone else changed this record after you opened it." {
				t.Fatalf("body = %+v", s)
			}
			if s.Version != versionAfterA {
				t.Fatalf("version = %q, want the current %q", s.Version, versionAfterA)
			}
			if len(s.Changed) != 1 || s.Changed[0].Field != "title" || s.Changed[0].Label != "Title" || s.Changed[0].Current != "A" {
				t.Fatalf("changed = %+v, want only title = A", s.Changed)
			}
			if got := e.order(t, o.ID).Title; got != "A" {
				t.Fatalf("the refused save wrote: title = %q", got)
			}
			if c.before.Load() != before || c.after.Load() != after {
				t.Fatalf("hooks ran for a refused save: before %d->%d after %d->%d", before, c.before.Load(), after, c.after.Load())
			}
			if got := len(e.activity(t, slug)); got != activityBefore {
				t.Fatalf("activity rows %d -> %d for a refused save", activityBefore, got)
			}
			if got := len(e.events.snapshot().orderUpdated); got != updatedBefore {
				t.Fatalf("Updated events %d -> %d for a refused save", updatedBefore, got)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

// 2: saving again with the version the 409 returned goes through.
func TestStaleOverwriteWithTheReturnedVersion(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			v := stVersion(t, e, slug, o.ID)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, map[string]any{"_version": v})).AssertStatus(http.StatusFound)

			res := e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 4, map[string]any{"_version": v})).AssertStatus(http.StatusConflict)
			s := stDecode(t, res.Body)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 4, map[string]any{"_version": s.Version})).AssertStatus(http.StatusFound)
			if got := e.order(t, o.ID); got.Title != "B" || got.Qty != 4 {
				t.Fatalf("row = %+v, want B/4", got)
			}
		})
	}
}

// 3: opening the page and saving without a change is not a conflict (the version survives the time round trip).
func TestStaleSaveWithoutChangesIsNotRefused(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			for i := 0; i < 3; i++ {
				v := stVersion(t, e, slug, o.ID)
				if again := stVersion(t, e, slug, o.ID); again != v {
					t.Fatalf("the version of an untouched record changed: %q then %q", v, again)
				}
				e.http("1").PutJSON(stURL(slug, o.ID), stBody("orig", 3, map[string]any{"_version": v})).AssertStatus(http.StatusFound)
			}
		})
	}
}

// 4: two saves with the same version, held at BeforeUpdate until both are there, so that they truly overlap:
// one wins, the other is a 409, never both. The loser's BeforeUpdate ran (it runs before the lock), but
// AfterUpdate, the activity log and the model's events run for the winner only.
func TestStaleConcurrentSavesOnlyOneWins(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, c := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			for round := 1; round <= 4; round++ {
				v := stVersion(t, e, slug, o.ID)
				gate := newStGate(2)
				c.gate.Store(gate)
				var wg sync.WaitGroup
				var mu sync.Mutex
				var statuses []int
				for i := 0; i < 2; i++ {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						res := e.http("1").PutJSON(stURL(slug, o.ID), stBody(fmt.Sprintf("r%d-%d", round, i), round, map[string]any{"_version": v}))
						mu.Lock()
						statuses = append(statuses, res.Status)
						mu.Unlock()
					}(i)
				}
				wg.Wait()
				c.gate.Store(nil)
				select {
				case <-gate.met:
				default:
					t.Fatalf("round %d: the two saves never met at BeforeUpdate", round)
				}
				ok, conflict := 0, 0
				for _, s := range statuses {
					switch s {
					case http.StatusFound:
						ok++
					case http.StatusConflict:
						conflict++
					}
				}
				if ok != 1 || conflict != 1 {
					t.Fatalf("round %d: statuses %v, want exactly one 302 and one 409", round, statuses)
				}
				if got := c.after.Load(); got != int32(round) {
					t.Fatalf("round %d: AfterUpdate ran %d times in all, want once per round", round, got)
				}
				if got := len(e.activity(t, slug)); got != round {
					t.Fatalf("round %d: %d activity rows, want %d", round, got, round)
				}
				if slug == "st-model" {
					if got := len(e.events.snapshot().orderUpdated); got != round {
						t.Fatalf("round %d: %d Updated events, want %d", round, got, round)
					}
				}
			}
		})
	}
}

// 5: a save without _version is the old behaviour, for the form and for the inline edit.
func TestStaleWithoutVersionKeepsOldBehaviour(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, nil)).AssertStatus(http.StatusFound)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 3, nil)).AssertStatus(http.StatusFound)
			e.http("1").PatchJSON(stURL(slug, o.ID)+"/inline", map[string]any{"field": "qty", "value": 9}).AssertOK()
			if got := e.order(t, o.ID); got.Title != "B" || got.Qty != 9 {
				t.Fatalf("row = %+v", got)
			}
		})
	}
}

// 6: LastWriteWins turns the check off, and the page hands out no version.
func TestStaleLastWriteWins(t *testing.T) {
	for _, slug := range []string{"st-lww", "st-lww-model"} {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			if v := stProps(t, e, "1", slug, o.ID)["record_version"]; v != nil && v != "" {
				t.Fatalf("a LastWriteWins resource hands out record_version %v", v)
			}
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, map[string]any{"_version": "0000"})).AssertStatus(http.StatusFound)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 3, map[string]any{"_version": "0000"})).AssertStatus(http.StatusFound)
			e.http("1").PatchJSON(stURL(slug, o.ID)+"/inline", map[string]any{"field": "qty", "value": 8, "expected": 12345}).AssertOK()
			if got := e.order(t, o.ID); got.Title != "B" || got.Qty != 8 {
				t.Fatalf("row = %+v", got)
			}
		})
	}
}

// 7: the tenant (404) and the policy (403) answer before the version does.
func TestStaleTenantAndPolicyComeFirst(t *testing.T) {
	e, c := stSetup(t)
	for _, slug := range []string{"st-plain", "st-model", "st-open", "st-open-model"} {
		o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
		v := stVersion(t, e, slug, o.ID)
		// Another tenant: not found, whatever the version says.
		e.http("2").PutJSON(stURL(slug, o.ID), stBody("X", 3, map[string]any{"_version": v})).AssertStatus(http.StatusNotFound)
		e.http("2").PutJSON(stURL(slug, o.ID), stBody("X", 3, map[string]any{"_version": "stale"})).AssertStatus(http.StatusNotFound)
		e.http("2").PatchJSON(stURL(slug, o.ID)+"/inline", map[string]any{"field": "qty", "value": 1, "expected": 99}).AssertStatus(http.StatusNotFound)
		if got := e.order(t, o.ID); got.Title != "orig" || got.Qty != 3 {
			t.Fatalf("%s: another tenant wrote %+v", slug, got)
		}
	}
	// A record that the policy protects: 403, not 409.
	for _, slug := range []string{"st-plain", "st-model"} {
		p := e.seedOrder(t, MbOrder{Title: "protected", Qty: 1, Status: "draft", Note: ptr("kept")})
		e.http("1").PutJSON(stURL(slug, p.ID), stBody("x", 1, map[string]any{"_version": "stale"})).AssertStatus(http.StatusForbidden)
		e.http("1").PatchJSON(stURL(slug, p.ID)+"/inline", map[string]any{"field": "qty", "value": 2, "expected": 99}).AssertStatus(http.StatusForbidden)
	}
	// A user who may not update at all: 403.
	d := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
	e.http("1").PutJSON(stURL("st-denied", d.ID), stBody("x", 1, map[string]any{"_version": "stale"})).AssertStatus(http.StatusForbidden)
	_ = c
}

// 8: the changed list never shows a password or a hidden field, even when it changed.
func TestStaleChangedHidesPasswordAndHiddenFields(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			v := stVersion(t, e, slug, o.ID)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, map[string]any{"_version": v, "slug": "s3cret-new", "note": "hidden-new"})).AssertStatus(http.StatusFound)

			res := e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 3, map[string]any{
				"_version":  v,
				"_original": stBody("orig", 3, map[string]any{"slug": "", "note": "kept"}),
			})).AssertStatus(http.StatusConflict)
			s := stDecode(t, res.Body)
			for _, ch := range s.Changed {
				if ch.Field == "slug" || ch.Field == "note" {
					t.Fatalf("changed lists %q: %+v", ch.Field, s.Changed)
				}
			}
			for _, secret := range []string{"s3cret-new", "hidden-new"} {
				if strings.Contains(res.Body, secret) {
					t.Fatalf("the 409 body leaks %q: %s", secret, res.Body)
				}
			}
			if len(s.Changed) != 1 || s.Changed[0].Field != "title" {
				t.Fatalf("changed = %+v, want title only", s.Changed)
			}
		})
	}
}

// 9: an inline edit that expected another value than the stored one is a 409 with the current value.
func TestStaleInlineExpectedMismatch(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, c := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 5, Status: "draft", Note: ptr("kept")})
			url := stURL(slug, o.ID) + "/inline"
			before := c.before.Load()

			res := e.http("1").PatchJSON(url, map[string]any{"field": "qty", "value": 9, "expected": 3}).AssertStatus(http.StatusConflict)
			s := stDecode(t, res.Body)
			if s.Code != "stale" || len(s.Changed) != 1 || s.Changed[0].Field != "qty" || s.Changed[0].Label != "Qty" || fmt.Sprint(s.Changed[0].Current) != "5" || s.Version == "" {
				t.Fatalf("body = %+v", s)
			}
			if got := e.order(t, o.ID).Qty; got != 5 {
				t.Fatalf("a refused inline edit wrote qty = %d", got)
			}
			if c.before.Load() != before {
				t.Fatal("BeforeUpdate ran for a refused inline edit")
			}
			if rows := e.activity(t, slug); len(rows) != 0 {
				t.Fatalf("activity for a refused inline edit: %+v", rows)
			}

			// The value the cell showed, as a number or as the text of it, is a match.
			e.http("1").PatchJSON(url, map[string]any{"field": "qty", "value": 6, "expected": 5}).AssertOK()
			e.http("1").PatchJSON(url, map[string]any{"field": "qty", "value": 7, "expected": "6"}).AssertOK()
			// Another field changing in between does not matter to a cell.
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("elsewhere", 7, nil)).AssertStatus(http.StatusFound)
			e.http("1").PatchJSON(url, map[string]any{"field": "qty", "value": 8, "expected": 7}).AssertOK()
			if got := e.order(t, o.ID); got.Qty != 8 || got.Title != "elsewhere" {
				t.Fatalf("row = %+v", got)
			}
			// No expected: the old behaviour.
			e.http("1").PatchJSON(url, map[string]any{"field": "qty", "value": 1}).AssertOK()
			e.http("1").PatchJSON(url, map[string]any{"field": "title", "value": "T", "expected": "elsewhere"}).AssertOK()
		})
	}
}

// 10: on the Model path a refused save runs no model hook and dispatches no event.
func TestStaleModelPathRunsNoHookOrEventWhenRefused(t *testing.T) {
	e, _ := stSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
	v := stVersion(t, e, "st-model", o.ID)
	e.http("1").PutJSON(stURL("st-model", o.ID), stBody("A", 3, map[string]any{"_version": v})).AssertStatus(http.StatusFound)
	if n := len(e.events.snapshot().orderUpdated); n != 1 {
		t.Fatalf("Updated events = %d, want 1", n)
	}
	// A locked row makes MbOrder.Updating fail with a form error, if it ran. A refused save must not get that far.
	if _, err := db.Table("mb_orders").WhereEq("id", o.ID).Update(e.ctx, db.Values{"status": "locked"}); err != nil {
		t.Fatal(err)
	}
	e.http("1").PutJSON(stURL("st-model", o.ID), stBody("B", 3, map[string]any{"_version": v})).AssertStatus(http.StatusConflict)
	if n := len(e.events.snapshot().orderUpdated); n != 1 {
		t.Fatalf("a refused save dispatched Updated: events = %d", n)
	}
	if rows := e.activity(t, "st-model"); len(rows) != 1 {
		t.Fatalf("activity rows = %d, want only the first save's", len(rows))
	}
}

// 11: the edit page hands out the version; two reads of an untouched record agree and a save changes it.
func TestStaleEditPageVersionChangesWithTheRow(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			v1 := stVersion(t, e, slug, o.ID)
			if len(v1) != 32 {
				t.Fatalf("version %q is not 16 bytes of hex", v1)
			}
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, nil)).AssertStatus(http.StatusFound)
			if v2 := stVersion(t, e, slug, o.ID); v2 == v1 {
				t.Fatal("the version did not change after a save")
			}
		})
	}
}

// 12: a successful save reaches the subscribers of that record, in that tenant only.
func TestStaleSaveReachesSubscribersOfThatRecordAndTenant(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			other := e.seedOrder(t, MbOrder{Title: "other", Qty: 3, Status: "draft", Note: ptr("kept")})
			same, un1 := asaka.SubscribeRecordSaved(slug, fmt.Sprint(o.ID), int64(1))
			defer un1()
			otherTenant, un2 := asaka.SubscribeRecordSaved(slug, fmt.Sprint(o.ID), int64(2))
			defer un2()
			otherRecord, un3 := asaka.SubscribeRecordSaved(slug, fmt.Sprint(other.ID), int64(1))
			defer un3()
			otherResource, un4 := asaka.SubscribeRecordSaved("st-lww", fmt.Sprint(o.ID), int64(1))
			defer un4()

			v := stVersion(t, e, slug, o.ID)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("A", 3, map[string]any{"_version": v, "_client": "tab-1"})).AssertStatus(http.StatusFound)

			select {
			case ev := <-same:
				if ev.Resource != slug || ev.Key != fmt.Sprint(o.ID) || ev.Client != "tab-1" || ev.Version != stVersion(t, e, slug, o.ID) {
					t.Fatalf("event = %+v", ev)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the subscriber of the record got no event")
			}
			for name, ch := range map[string]<-chan asaka.RecordSavedEvent{"other tenant": otherTenant, "other record": otherRecord, "other resource": otherResource} {
				select {
				case ev := <-ch:
					t.Fatalf("%s got %+v", name, ev)
				default:
				}
			}

			// A refused save and an inline edit: the refusal says nothing, the inline edit does.
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("B", 3, map[string]any{"_version": v})).AssertStatus(http.StatusConflict)
			select {
			case ev := <-same:
				t.Fatalf("a refused save published %+v", ev)
			default:
			}
			e.http("1").PatchJSON(stURL(slug, o.ID)+"/inline", map[string]any{"field": "qty", "value": 4, "client": "tab-2"}).AssertOK()
			select {
			case ev := <-same:
				if ev.Client != "tab-2" {
					t.Fatalf("event = %+v", ev)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the inline edit published nothing")
			}
		})
	}
}

// 13: an AFTER UPDATE trigger that touches the row (an updated_at trigger) must not make every save a conflict.
func TestStaleSurvivesAnUpdateTrigger(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			if e.driver != "sqlite" {
				t.Skip("the trigger is written for SQLite")
			}
			if _, err := db.From(e.ctx).ExecContext(e.ctx, `CREATE TRIGGER mb_touch AFTER UPDATE ON mb_orders WHEN NEW.slug = OLD.slug BEGIN UPDATE mb_orders SET slug = slug || 'x' WHERE id = NEW.id; END`); err != nil {
				t.Fatal(err)
			}
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			for i := 0; i < 3; i++ {
				v := stVersion(t, e, slug, o.ID)
				e.http("1").PutJSON(stURL(slug, o.ID), stBody(fmt.Sprintf("t%d", i), 3, map[string]any{"_version": v, "slug": fmt.Sprint("s", i)})).AssertStatus(http.StatusFound)
			}
			v := stVersion(t, e, slug, o.ID)
			// Saving with no change: the row is rewritten, the trigger fires, and the next page still opens on a version that is true.
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("t2", 3, map[string]any{"_version": v, "slug": e.orderSlug(t, o.ID)})).AssertStatus(http.StatusFound)
			e.http("1").PutJSON(stURL(slug, o.ID), stBody("t3", 3, map[string]any{"_version": stVersion(t, e, slug, o.ID), "slug": e.orderSlug(t, o.ID)})).AssertStatus(http.StatusFound)
		})
	}
}

func (e *mbEnv) orderSlug(t *testing.T, id int64) string { return e.order(t, id).Slug }

// 14: an inline edit of a field that the edit form does not show ignores `expected`: no oracle for its value.
func TestStaleInlineExpectedIgnoredForHiddenFields(t *testing.T) {
	for _, slug := range stPaths {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("hidden-a")})
			for _, field := range []string{"slug", "note"} {
				res := e.http("1").PatchJSON(stURL(slug, o.ID)+"/inline", map[string]any{"field": field, "value": "new-" + field, "expected": "a wrong guess"})
				res.AssertOK()
				if strings.Contains(res.Body, "orig") || strings.Contains(res.Body, "hidden-a") {
					t.Fatalf("%s: the answer leaks a value: %s", field, res.Body)
				}
			}
		})
	}
}

// 15: the changed list shows the label of a select option, not its stored value.
func TestStaleChangedShowsSelectLabels(t *testing.T) {
	for _, slug := range []string{"st-select", "st-select-model"} {
		t.Run(slug, func(t *testing.T) {
			e, _ := stSetup(t)
			o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
			v := stVersion(t, e, slug, o.ID)
			e.http("1").PutJSON(stURL(slug, o.ID), map[string]any{"title": "orig", "status": "open", "_version": v}).AssertStatus(http.StatusFound)
			res := e.http("1").PutJSON(stURL(slug, o.ID), map[string]any{"title": "orig", "status": "draft", "_version": v, "_original": map[string]any{"title": "orig", "status": "draft"}}).AssertStatus(http.StatusConflict)
			s := stDecode(t, res.Body)
			if len(s.Changed) != 1 || s.Changed[0].Field != "status" || s.Changed[0].Current != "Open" {
				t.Fatalf("changed = %+v, want status = Open", s.Changed)
			}
		})
	}
}

// 16: an unusable ?watch= does not end the stream, and the answer says nothing about the record.
func TestStaleWatchNeverKillsTheStream(t *testing.T) {
	e, _ := stSetup(t)
	o := e.seedOrder(t, MbOrder{Title: "orig", Qty: 3, Status: "draft", Note: ptr("kept")})
	var bodies []string
	for _, c := range []struct{ tenant, watch string }{
		{"1", fmt.Sprintf("st-open/%d", o.ID)}, // fine
		{"1", fmt.Sprintf("st-denied/%d", o.ID)},
		{"2", fmt.Sprintf("st-open/%d", o.ID)},
		{"1", "st-open/999999"},
		{"1", "nope/1"},
		{"1", "garbage"},
		{"1", "st-lww/1"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		res := e.http(c.tenant).WithContext(func(context.Context) context.Context { return ctx }).Get("/admin/notifications/stream?watch=" + c.watch)
		cancel()
		if res.Status != http.StatusOK {
			t.Fatalf("watch %q (tenant %s): status %d, the stream must go on", c.watch, c.tenant, res.Status)
		}
		bodies = append(bodies, res.Body)
	}
	for i, b := range bodies {
		if b != bodies[0] {
			t.Fatalf("answer %d differs from the first: %q vs %q", i, b, bodies[0])
		}
	}
}

// 17: the version is keyed with the application's key, so a low-entropy column cannot be guessed from it.
func TestStaleVersionIsKeyed(t *testing.T) {
	e, _ := stSetup(t)
	row := map[string]any{"id": int64(1), "title": "a"}
	keyed, plain := asaka.HashRow(e.ctx, row, nil), asaka.HashRow(context.Background(), row, nil)
	if keyed == plain || len(keyed) != 32 || len(plain) != 32 {
		t.Fatalf("keyed %q, plain %q", keyed, plain)
	}
	if asaka.HashRow(e.ctx, row, nil) != keyed {
		t.Fatal("the version is not stable")
	}
}

// 18: values compare as the screen shows them.
func TestStaleSameCell(t *testing.T) {
	same := [][2]any{
		{"true", 1}, {true, "1"}, {int64(1), true}, {"1", "true"}, {"false", int64(0)}, {false, "0"},
		{nil, ""}, {5, "5"}, {5.0, int64(5)}, {"12.50", 12.5},
		{[]any{map[string]any{"a": 1.0, "b": "x"}}, `[{"b":"x","a":1}]`},
		{map[string]any{"a": []any{1.0}}, `{"a":[1]}`},
	}
	for _, c := range same {
		if !asaka.SameCell(c[0], c[1]) || !asaka.SameCell(c[1], c[0]) {
			t.Errorf("%#v and %#v should be the same", c[0], c[1])
		}
	}
	differ := [][2]any{{"007", "7"}, {"true", 0}, {"a", "b"}, {nil, 0}, {[]any{1.0}, `[2]`}}
	for _, c := range differ {
		if asaka.SameCell(c[0], c[1]) {
			t.Errorf("%#v and %#v should differ", c[0], c[1])
		}
	}
}

// 19: bytes are hashed as they are, not through a lossy conversion to text.
func TestStaleHashKeepsBytes(t *testing.T) {
	a := asaka.HashRow(context.Background(), map[string]any{"blob": "\xff\x01"}, nil)
	b := asaka.HashRow(context.Background(), map[string]any{"blob": "\xfe\x01"}, nil)
	c := asaka.HashRow(context.Background(), map[string]any{"blob": []byte("\xff\x01")}, nil)
	if a == b {
		t.Fatal("two different byte strings have the same version")
	}
	if a != c {
		t.Fatal("a string and the same bytes should have one version")
	}
}

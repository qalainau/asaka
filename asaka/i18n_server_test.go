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
	"go.laravel.com/laraveltest"
	"go.laravel.com/notification"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"
)

// v0.27 D: the server writes its texts in the language on screen (the
// asaka_lang cookie), with English as it was when there is no cookie.

const i18nCookie = "asaka_lang"

// i18nBulkSetup is the bulk test panel with a Japanese label, a locale probe
// and a Japanese override.
func i18nBulkSetup(t *testing.T) *bkEnv {
	t.Helper()
	return bkSetup(t, func(p *asaka.Panel) {
		p.WithLocale("en").WithAvailableLocales("en", "ja", "ar")
		p.WithLabelTranslations("ja", map[string]string{"Row": "行", "Rows": "行一覧", "Title": "題名", "Probe": "確認"})
		p.WithTranslations("ja", map[string]string{"flashRestored": "{label} #{id} を元に戻しました。"})
		p.Register(&asaka.Resource{
			Slug: "bk-loc", Table: "bk_rows", Label: "Rows", SingularLabel: "Row", SoftDeletes: true,
			Columns: []asaka.Column{asaka.TextColumn("title", "Title")},
			Fields:  []asaka.Field{asaka.TextInput("title", "Title").MakeRequired()},
			HeaderActions: []asaka.Action{{Name: "loc", Label: "Probe", Run: func(ctx context.Context, _ []int64) (string, error) {
				type k struct{}
				return asaka.Locale(context.WithValue(ctx, k{}, 1)), nil
			}}},
		})
	})
}

func i18nFlashOf(t *testing.T, e *bkEnv, as *laraveltest.Client, path string) string {
	t.Helper()
	return as.Get(path).AssertOK().Prop[string]("flash")
}

// The cookie, the panel's locales, and the contexts made from the request.
func TestLocaleIsReadFromTheCookieOnARequest(t *testing.T) {
	for _, c := range []struct{ cookie, want string }{
		{"", "en"}, {"ja", "ja"}, {"ar", "ar"}, {"JA", "ja"}, {"fr", "en"}, {"zz-ZZ", "en"},
	} {
		t.Run("cookie="+c.cookie, func(t *testing.T) {
			e := i18nBulkSetup(t)
			as := e.as("1")
			if c.cookie != "" {
				as = as.WithCookie(i18nCookie, c.cookie)
			}
			as.PostJSON("/admin/bk-loc/actions/loc", map[string]any{}).AssertFound()
			if got := i18nFlashOf(t, e, as, "/admin/bk-loc"); got != c.want {
				t.Errorf("asaka.Locale = %q, want %q", got, c.want)
			}
		})
	}

	// The browser writes the cookie, so EncryptCookies finds a value that it did
	// not encrypt and discards it; the server still reads it.
	t.Run("a cookie that the browser wrote", func(t *testing.T) {
		e := i18nBulkSetup(t)
		e.client.SetCookie(i18nCookie, "ja")
		as := e.as("1")
		as.PostJSON("/admin/bk-loc/actions/loc", map[string]any{}).AssertFound()
		if got := i18nFlashOf(t, e, as, "/admin/bk-loc"); got != "ja" {
			t.Errorf("asaka.Locale = %q, want ja", got)
		}
	})

	// The default locale of the panel is the answer when there is no cookie.
	t.Run("panel default", func(t *testing.T) {
		e := bkSetup(t, func(p *asaka.Panel) {
			p.WithLocale("ja")
			p.Register(&asaka.Resource{
				Slug: "bk-loc", Table: "bk_rows", Label: "Rows", SingularLabel: "Row",
				Columns: []asaka.Column{asaka.TextColumn("title", "Title")},
				HeaderActions: []asaka.Action{{Name: "loc", Label: "Probe", Run: func(ctx context.Context, _ []int64) (string, error) {
					return asaka.Locale(ctx), nil
				}}},
			})
		})
		as := e.as("1")
		as.PostJSON("/admin/bk-loc/actions/loc", map[string]any{}).AssertFound()
		if got := i18nFlashOf(t, e, as, "/admin/bk-loc"); got != "ja" {
			t.Errorf("asaka.Locale = %q, want the panel's ja", got)
		}
	})
}

// Flashes, validation and the 422 of a bulk limit, in Japanese and Arabic, and English as before.
func TestCrudFlashAndValidationAreTranslated(t *testing.T) {
	e := i18nBulkSetup(t)
	post := func(as *laraveltest.Client, body map[string]any) int64 {
		as.PostJSON("/admin/bk-loc", body).AssertFound()
		var id int64
		if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT MAX(id) FROM bk_rows`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, c := range []struct {
		cookie, created, updated, deleted, restored string
	}{
		{"", "Created Row successfully.", "Updated Row #%d.", "Deleted Row #%d.", "Restored Row #%d."},
		{"ja", "行を作成しました。", "行 #%d を更新しました。", "行 #%d を削除しました。", "行 #%d を元に戻しました。"},
		{"ar", "تم إنشاء Row بنجاح.", "تم تحديث Row #%d.", "تم حذف Row #%d.", "تمت استعادة Row #%d."},
	} {
		t.Run("cookie="+c.cookie, func(t *testing.T) {
			as := e.as("1")
			if c.cookie != "" {
				as = as.WithCookie(i18nCookie, c.cookie)
			}
			id := post(as, map[string]any{"title": "one"})
			if got := i18nFlashOf(t, e, as, "/admin/bk-loc"); got != c.created {
				t.Errorf("created flash = %q, want %q", got, c.created)
			}
			as.PutJSON(fmt.Sprintf("/admin/bk-loc/%d", id), map[string]any{"title": "two"}).AssertStatus(http.StatusSeeOther)
			if got, want := i18nFlashOf(t, e, as, "/admin/bk-loc"), fmt.Sprintf(c.updated, id); got != want {
				t.Errorf("updated flash = %q, want %q", got, want)
			}
			as.Delete(fmt.Sprintf("/admin/bk-loc/%d", id)).AssertStatus(http.StatusSeeOther)
			if got, want := i18nFlashOf(t, e, as, "/admin/bk-loc"), fmt.Sprintf(c.deleted, id); got != want {
				t.Errorf("deleted flash = %q, want %q", got, want)
			}
			as.PostJSON(fmt.Sprintf("/admin/bk-loc/_api/restore/%d", id), nil).AssertFound()
			if got, want := i18nFlashOf(t, e, as, "/admin/bk-loc"), fmt.Sprintf(c.restored, id); got != want {
				t.Errorf("restored flash = %q, want %q (the override of ja applies)", got, want)
			}
		})
	}

	// Validation: the field's label goes through the label translations.
	errorOf := func(cookie string) string {
		as := e.as("1")
		if cookie != "" {
			as = as.WithCookie(i18nCookie, cookie)
		}
		res := as.PostJSON("/admin/bk-loc", map[string]any{"title": ""}).AssertUnprocessable()
		var body struct {
			Errors map[string]string `json:"errors"`
		}
		if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
			t.Fatal(err)
		}
		return body.Errors["title"]
	}
	if got := errorOf(""); got != "Title is required." {
		t.Errorf("en = %q", got)
	}
	if got := errorOf("ja"); got != "題名は必須です。" {
		t.Errorf("ja = %q", got)
	}
	if got := errorOf("ar"); got != "Title مطلوب." {
		t.Errorf("ar = %q", got)
	}
}

// The bulk reasons and summaries are written in the language; the code stays.
func TestBulkTextsAreTranslated(t *testing.T) {
	for _, c := range []struct{ cookie, reason, action, deleted string }{
		{"", "You do not have permission.", "Delete", "Deleted 2 Row(s)."},
		{"ja", "権限がありません。", "削除", "行を 2 件削除しました。"},
		{"ar", "ليست لديك صلاحية.", "حذف", "تم حذف 2 من Row."},
	} {
		t.Run("cookie="+c.cookie, func(t *testing.T) {
			e := i18nBulkSetup(t)
			as := e.as("1")
			if c.cookie != "" {
				as = as.WithCookie(i18nCookie, c.cookie)
			}
			ids := e.seed(t, 1, "open", "a", "protected", "c")
			as.PostJSON("/admin/bk-plain/bulk-delete", bkIDs(ids)).AssertFound()
			r := e.result(t, as, "bk-plain")
			en := r.entry(t, ids[1])
			if en.Reason != c.reason || en.Status != "rejected" {
				t.Errorf("reason = %+v, want %q", en, c.reason)
			}
			if r.Action != c.action {
				t.Errorf("action = %q, want %q", r.Action, c.action)
			}
			if en.Code != "forbidden" {
				t.Errorf("code = %q, want forbidden in every language", en.Code)
			}

			// A run that is all done flashes the translated message.
			rest := []int64{ids[0], ids[2]}
			as.PostJSON("/admin/bk-plain/bulk-delete", bkIDs(rest)).AssertFound()
			if got := i18nFlashOf(t, e, as, "/admin/bk-plain"); got != c.deleted {
				t.Errorf("flash = %q, want %q", got, c.deleted)
			}
		})
	}

	// The limit is a 422 with its code, in the language.
	e := i18nBulkSetup(t)
	as := e.as("1").WithCookie(i18nCookie, "ja")
	ids := e.seed(t, 1, "open", "p", "q", "r", "s")
	res := as.PostJSON("/admin/bk-small/bulk-delete", bkIDs(ids)).AssertUnprocessable()
	var body struct {
		Code   string            `json:"code"`
		Errors map[string]string `json:"errors"`
	}
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "bulk_limit" || body.Errors["_form"] != "一度に選べるのは 3 行までです。" {
		t.Errorf("limit = %+v", body)
	}
}

// The 409 and the 422 of a save, and the override of a text by the panel.
func TestConflictAndRefusalTextsAreTranslated(t *testing.T) {
	for _, slug := range secSlugs {
		t.Run(slug, func(t *testing.T) {
			h := &secHooks{}
			e := mbSetup(t, func(p *asaka.Panel) {
				p.WithAvailableLocales("en", "ja", "ar")
				p.WithLabelTranslations("ja", map[string]string{"Title": "題名", "Note": "メモ"})
				p.WithTranslations("ja", map[string]string{"sectionRefused": "このセクションだけでは保存できません（上書き）。"})
				p.Register(secResource(slug, h))
			})
			o := secSeed(t, e)
			as := func(cookie string) *webtest.Client {
				c := e.http("1")
				if cookie != "" {
					c = c.WithCookie(i18nCookie, cookie)
				}
				return c
			}
			v := stVersion(t, e, slug, o.ID)
			as("").PutJSON(stURL(slug, o.ID), stBody("A", 3, map[string]any{"_version": v})).AssertStatus(http.StatusFound)

			stale := func(cookie string) stStale {
				res := as(cookie).PutJSON(stURL(slug, o.ID), stBody("B", 3, map[string]any{"_version": v, "_original": stBody("orig", 3, nil)}))
				res.AssertStatus(http.StatusConflict)
				return stDecode(t, res.Body)
			}
			if s := stale(""); s.Code != "stale" || s.Message != "Someone else changed this record after you opened it." || s.Changed[0].Label != "Title" {
				t.Errorf("en = %+v", s)
			}
			if s := stale("ja"); s.Code != "stale" || s.Message != "開いたあとに、ほかの人がこのレコードを変更しました。" || s.Changed[0].Label != "題名" {
				t.Errorf("ja = %+v", s)
			}
			if s := stale("ar"); s.Code != "stale" || s.Message != "قام شخص آخر بتغيير هذا السجل بعد أن فتحته." {
				t.Errorf("ar = %+v", s)
			}

			// 422: a section that cannot be saved (overridden in ja), and a field that may not change.
			current := stVersion(t, e, slug, o.ID)
			message := func(cookie string, body map[string]any, key string) string {
				body["_version"] = current
				res := as(cookie).PutJSON(stURL(slug, o.ID), body).AssertUnprocessable()
				var out struct {
					Errors map[string]string `json:"errors"`
				}
				if err := json.Unmarshal([]byte(res.Body), &out); err != nil {
					t.Fatal(err)
				}
				return out.Errors[key]
			}
			if got := message("", map[string]any{"_section": "nope"}, "_form"); got != "This section cannot be saved on its own." {
				t.Errorf("section en = %q", got)
			}
			if got := message("ja", map[string]any{"_section": "nope"}, "_form"); got != "このセクションだけでは保存できません（上書き）。" {
				t.Errorf("section ja (the override) = %q", got)
			}
			if got := message("ar", map[string]any{"_section": "nope"}, "_form"); got != "لا يمكن حفظ هذا القسم بمفرده." {
				t.Errorf("section ar = %q", got)
			}
			change := map[string]any{"_section": "details", "title": "A", "note": "changed"}
			if got := message("", change, "note"); got != "You may not change this field." {
				t.Errorf("not editable en = %q", got)
			}
			if got := message("ja", change, "note"); got != "この項目は変えられません。" {
				t.Errorf("not editable ja = %q", got)
			}
			if got := message("ja", map[string]any{"_section": "details", "title": ""}, "title"); got != "題名は必須です。" {
				t.Errorf("required ja = %q", got)
			}
		})
	}
}

// The bell and the system pages write their times as RFC3339, and the system
// pages their errors in the language; the activity log stays English.
func TestTimesAreRFC3339AndSystemErrorsAreTranslated(t *testing.T) {
	e := spSetup(t, spWith(spAll()), laraveltest.Queue("database"))
	spFlakyFails.Store(true)
	t.Cleanup(func() { spFlakyFails.Store(false) })
	failed := e.start(t, "1", spFlaky{Name: "b"})
	time.Sleep(3 * time.Millisecond)
	done := e.start(t, "1", spQuick{Name: "c"})

	isTime := func(what string, v any) {
		t.Helper()
		s, _ := v.(string)
		if _, err := time.Parse(time.RFC3339, s); err != nil || !strings.HasSuffix(s, "Z") {
			t.Errorf("%s = %q, want RFC3339 in UTC", what, v)
		}
	}
	for _, row := range e.rows(t, e.page("").Get("/admin/system/workflows")) {
		cells := row["cells"].(map[string]any)
		isTime("workflow created", cells["created"])
		if f, _ := cells["finished"].(string); f != "" {
			isTime("workflow finished", f)
		}
	}
	fields := e.page("").Get("/admin/system/workflows/" + string(failed)).AssertOK().AssertInertia("Admin/SystemPage").Prop[[]map[string]any]("system.fields")
	isTime("run started", fields[3]["value"])

	job := e.failJob(t, "x")
	rows := e.rows(t, e.page("").Get("/admin/system/jobs"))
	isTime("failed_at", rows[0]["cells"].(map[string]any)["failed_at"])
	jobFields := e.page("").Get("/admin/system/jobs/" + string(job.ID)).AssertOK().AssertInertia("Admin/SystemPage").Prop[[]map[string]any]("system.fields")
	isTime("Failed at", jobFields[4]["value"])

	// An error and a done message in Japanese; the log keeps English.
	ja := e.http("").WithCookie(i18nCookie, "ja")
	res := ja.PostJSON("/admin/system/workflows/"+string(done)+"/cancel", nil).AssertUnprocessable()
	if !strings.Contains(res.Body, "この実行はすでに終わっています。") {
		t.Errorf("error body = %s", res.Body)
	}
	if res := e.http("").PostJSON("/admin/system/workflows/"+string(done)+"/cancel", nil).AssertUnprocessable(); !strings.Contains(res.Body, "This run has already ended.") {
		t.Errorf("english error body = %s", res.Body)
	}
	forgotten := ja.PostJSON("/admin/system/jobs/"+string(job.ID)+"/forget", nil).AssertOK()
	if !strings.Contains(forgotten.Body, "削除しました") {
		t.Errorf("done body = %s", forgotten.Body)
	}
	var summary string
	if err := db.From(e.ctx).QueryRowContext(e.ctx, `SELECT summary FROM activity_logs WHERE resource_slug = 'system' ORDER BY id DESC LIMIT 1`).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if summary != "Forgot failed job "+string(job.ID)+"." {
		t.Errorf("activity summary = %q, want English", summary)
	}

	// The bell: created_at is RFC3339.
	b := bellSetup(t)
	if err := notification.Send(b.ctx, invoicePaid{asaka.Bell{Title: "Paid"}}, &bellUser{"7"}); err != nil {
		t.Fatal(err)
	}
	items := b.as("7", "").GetJSON("/admin/notifications")
	var list struct {
		Notifications []struct {
			CreatedAt string `json:"created_at"`
		} `json:"notifications"`
	}
	if err := json.Unmarshal([]byte(items.Body), &list); err != nil || len(list.Notifications) != 1 {
		t.Fatalf("bell body %v: %s", err, items.Body)
	}
	if ts, err := time.Parse(time.RFC3339, list.Notifications[0].CreatedAt); err != nil || time.Since(ts) > time.Minute || time.Since(ts) < -time.Minute {
		t.Errorf("bell created_at = %q (%v), want RFC3339 of now", list.Notifications[0].CreatedAt, err)
	}
}

// A queued CSV job writes its notification in the language that was on screen
// when it was queued; a job queued by an earlier version (no Locale) uses the
// panel's default.
func TestQueuedCSVJobsCarryTheLocaleIntoTheirNotifications(t *testing.T) {
	setup := func(t *testing.T, queued bool) *qcEnv {
		_, _, dialect := mbDriver(t)
		p := qcPanel(dialect, queued)
		p.WithLabelTranslations("ja", map[string]string{"Items": "品目"})
		return qcSetupPanel(t, p)
	}

	t.Run("import", func(t *testing.T) {
		e := setup(t, true)
		queued := queuetest.New(e.client)
		e.as("7", "1").WithCookie(i18nCookie, "ja").PostJSON("/admin/pk-items/import-async", map[string]any{"csv": "Name\nAlice\n"}).AssertAccepted()
		job := queued.Pushed[asaka.ImportCSV]()[0].Job
		if job.Locale != "ja" {
			t.Fatalf("job.Locale = %q, want ja", job.Locale)
		}
		e.client.Attempt(job).AssertSucceeded()
		if n := e.notifications(t, "品目の取り込みが完了しました"); n != 1 {
			t.Fatalf("%d Japanese completion notifications, want 1", n)
		}

		// The job queued before this version has no Locale: the panel's default.
		e.importCSV("7", "1", "Name\nBob\n").AssertAccepted()
		old := queued.Pushed[asaka.ImportCSV]()[1].Job
		if old.Locale != "en" {
			t.Fatalf("a request with no cookie queued Locale %q, want the panel default en", old.Locale)
		}
		old.Locale = ""
		e.client.Attempt(old).AssertSucceeded()
		if n := e.notifications(t, "Items Import Complete"); n != 1 {
			t.Fatalf("%d English completion notifications, want 1", n)
		}
	})

	t.Run("export", func(t *testing.T) {
		e := setup(t, true)
		pkSeed(t, e.client, PkItem{Name: "Mine", TenantID: 1})
		queued := queuetest.New(e.client)
		e.as("7", "1").WithCookie(i18nCookie, "ja").PostJSON("/admin/pk-items/export-async", nil).AssertAccepted()
		job := queued.Pushed[asaka.ExportCSV]()[0].Job
		if job.Locale != "ja" {
			t.Fatalf("job.Locale = %q, want ja", job.Locale)
		}
		e.client.Attempt(job).AssertSucceeded()
		if n := e.notifications(t, "品目の書き出しが完了しました"); n != 1 {
			t.Fatalf("%d Japanese ready notifications, want 1", n)
		}
		body := e.as("7", "1").GetJSON("/admin/notifications").Body
		if !strings.Contains(body, "1 行を CSV に書き出しました。") || !strings.Contains(body, "CSV をダウンロード") {
			t.Fatalf("the notification body and action are not Japanese: %s", body)
		}
	})

	// The older path (a goroutine, no queue) takes the language of the request as well.
	t.Run("goroutine import", func(t *testing.T) {
		_, _, dialect := mbDriver(t)
		p := qcPanel(dialect, false)
		p.WithLabelTranslations("ja", map[string]string{"Items": "品目"})
		var run func(context.Context)
		p.AsyncRunner = func(_ context.Context, f func(context.Context)) { run = f }
		e := qcSetupManual(t, p, true)
		e.as("7", "1").WithCookie(i18nCookie, "ja").PostJSON("/admin/pk-items/import-async", map[string]any{"csv": "Name\nAlice\n"}).AssertAccepted()
		if run == nil {
			t.Fatal("the import was not handed to the runner")
		}
		run(e.ctx)
		if n := e.notifications(t, "品目の取り込みが完了しました"); n != 1 {
			t.Fatalf("%d Japanese completion notifications, want 1", n)
		}
	})
}

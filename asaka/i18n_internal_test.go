package asaka

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/web"
)

// v0.27 D: the server's own texts, in the language on screen.

func i18nPanel() *Panel {
	return New("Admin", "/admin").
		WithLabelTranslations("ja", map[string]string{"Order": "受注", "Title": "題名"})
}

func i18nRequest(cookie string) *web.Request {
	hr := httptest.NewRequest(http.MethodGet, "/admin", nil)
	if cookie != "" {
		hr.AddCookie(&http.Cookie{Name: localeCookie, Value: cookie})
	}
	return web.NewRequest(hr)
}

// The lookup runs: the panel's override of the language, Asaka's text of the
// language, the panel's English override, Asaka's English text, the key.
func TestServerMessageLookupAndOverride(t *testing.T) {
	p := i18nPanel()
	ja := p.trIn("ja")
	if got := ja.record("flashUpdated", "Order", 12); got != "受注 #12 を更新しました。" {
		t.Errorf("ja = %q", got)
	}
	if got := p.trIn("en").record("flashUpdated", "Order", 12); got != "Updated Order #12." {
		t.Errorf("en = %q", got)
	}
	if got := p.trIn("ar").T("stale"); got != "قام شخص آخر بتغيير هذا السجل بعد أن فتحته." {
		t.Errorf("ar = %q", got)
	}

	// WithTranslations overrides the server's text of that language, the same
	// map that the screen reads.
	p.WithTranslations("ja", map[string]string{"stale": "先に保存されました。"})
	p.WithTranslations("en", map[string]string{"flashDeleted": "Removed {label} #{id}."})
	if got := p.trIn("ja").T("stale"); got != "先に保存されました。" {
		t.Errorf("override ja = %q", got)
	}
	if got := p.trIn("en").record("flashDeleted", "Order", 3); got != "Removed Order #3." {
		t.Errorf("override en = %q", got)
	}
	// A language with no text of its own for a key falls back to the English override, then to Asaka's English.
	if got := p.trIn("fr").record("flashDeleted", "Order", 3); got != "Removed Order #3." {
		t.Errorf("fr falls back to the English override: %q", got)
	}
	if got := p.trIn("fr").T("stale"); got != "Someone else changed this record after you opened it." {
		t.Errorf("fr falls back to English: %q", got)
	}
	if got := p.trIn("fr").T("noSuchKey"); got != "noSuchKey" {
		t.Errorf("an unknown key is the key: %q", got)
	}
	// Without a panel nothing is overridden.
	if got := (translator{loc: "ja"}).T("stale"); got != "開いたあとに、ほかの人がこのレコードを変更しました。" {
		t.Errorf("no panel = %q", got)
	}
	// The labels go through LabelTranslations.
	if got := ja.L("Title"); got != "題名" {
		t.Errorf("label = %q", got)
	}
	if got := ja.L("Unlisted"); got != "Unlisted" {
		t.Errorf("an unlisted label is itself: %q", got)
	}
}

// Every language has every key, with the same {placeholders} as the English.
func TestServerCatalogsAreComplete(t *testing.T) {
	ph := regexp.MustCompile(`\{[a-zA-Z]+\}`)
	set := func(s string) string {
		var all []string
		for _, m := range ph.FindAllString(s, -1) {
			all = append(all, m)
		}
		// Order does not matter, the set does.
		seen := map[string]bool{}
		for _, m := range all {
			seen[m] = true
		}
		out := make([]string, 0, len(seen))
		for m := range seen {
			out = append(out, m)
		}
		sortStrings(out)
		return strings.Join(out, " ")
	}
	for key, en := range serverMessages["en"] {
		for _, loc := range []string{"ja", "ar"} {
			text, ok := serverMessages[loc][key]
			if !ok || strings.TrimSpace(text) == "" {
				t.Errorf("%s has no text for %q", loc, key)
				continue
			}
			if set(text) != set(en) {
				t.Errorf("%s %q has the placeholders [%s], want [%s]", loc, key, set(text), set(en))
			}
		}
	}
	for _, loc := range []string{"ja", "ar"} {
		for key := range serverMessages[loc] {
			if _, ok := serverMessages["en"][key]; !ok {
				t.Errorf("%s has %q that English does not", loc, key)
			}
		}
	}
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// The cookie names a locale only when the panel offers it; otherwise the
// panel's default. A context made from the request keeps the answer.
func TestLocaleOfARequestAndItsContexts(t *testing.T) {
	p := New("Admin", "/admin").WithLocale("ja").WithAvailableLocales("ja", "en", "ar")
	type key struct{}
	for _, c := range []struct{ cookie, want string }{
		{"", "ja"}, {"en", "en"}, {"AR", "ar"}, {"fr", "ja"}, {"../etc", "ja"},
	} {
		r := p.localized(i18nRequest(c.cookie))
		if got := Locale(r); got != c.want {
			t.Errorf("cookie %q: Locale = %q, want %q", c.cookie, got, c.want)
		}
		derived := context.WithValue(context.WithValue(r, key{}, 1), key{}, 2)
		if got := Locale(derived); got != c.want {
			t.Errorf("cookie %q: a derived context says %q, want %q", c.cookie, got, c.want)
		}
		if got := p.tr(derived).loc; got != c.want {
			t.Errorf("cookie %q: translator of a derived context says %q", c.cookie, got)
		}
	}
	// No panel to ask: a plain context is English, a bare request takes a cookie that looks like a locale.
	if got := Locale(context.Background()); got != "en" {
		t.Errorf("Background = %q", got)
	}
	if got := Locale(i18nRequest("ja")); got != "ja" {
		t.Errorf("bare request = %q", got)
	}
	if got := Locale(i18nRequest("a b")); got != "en" {
		t.Errorf("bare request with a bad cookie = %q", got)
	}
	// A request that carries no state does not panic.
	if got := Locale(&web.Request{Request: httptest.NewRequest(http.MethodGet, "/", nil)}); got != "en" {
		t.Errorf("hand made request = %q", got)
	}
}

// The PDF writes its fixed texts in the language, and its dates and Yes/No.
func TestPDFTextsFollowTheLanguage(t *testing.T) {
	ja := translator{loc: "ja"}
	if got := ja.T("pdfGenerated", "time", time.Date(2026, 12, 6, 9, 5, 0, 0, time.UTC).Format(ja.T("pdfTimeLayout"))); got != "作成日時 2026年12月6日 09:05 UTC" {
		t.Errorf("generated = %q", got)
	}
	if got := ja.T("pdfFooter", "page", 2, "pages", 5); got != "Asaka で作成 • 2 / 5 ページ" {
		t.Errorf("footer = %q", got)
	}
	if got := ja.T("pdfTruncated", "count", "1,000"); got != "先頭の 1,000 件を表示（以降は省略）" {
		t.Errorf("truncated = %q", got)
	}
	col := &Column{Type: "boolean"}
	if got := formatPDFCellValueIn(ja, col, true); got != "はい" {
		t.Errorf("yes = %q", got)
	}
	if got := formatPDFCellValueIn(translator{}, col, true); got != "Yes" {
		t.Errorf("english yes = %q", got)
	}
	d := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if got := formatPDFCellValueIn(ja, nil, d); got != "2026年12月6日" {
		t.Errorf("date = %q", got)
	}
	if got := formatPDFCellValueIn(translator{}, nil, d); got != "2026-12-06" {
		t.Errorf("english date = %q", got)
	}
	money := func(currency string) string {
		return formatPDFCellValueIn(translator{}, &Column{Type: "money", Currency: currency}, int64(12345))
	}
	if money("") != "$12,345" || money("USD") != "$12,345" || money("JPY") != "¥12,345" || money("EUR") != "€12,345" || money("CHF") != "CHF 12,345" {
		t.Errorf("money = %q %q %q %q %q", money(""), money("USD"), money("JPY"), money("EUR"), money("CHF"))
	}

	// The built-in fonts hold no Japanese: without a font of the app the fixed texts stay English.
	p := New("Admin", "/admin").WithLocale("ja")
	if got := p.pdfTranslator(i18nRequest(""), false).loc; got != "en" {
		t.Errorf("no font: %q, want en", got)
	}
	if got := p.pdfTranslator(i18nRequest(""), true).loc; got != "ja" {
		t.Errorf("font: %q, want ja", got)
	}
	// gopdf does no shaping and no bidi, so a right-to-left report keeps its fixed texts in English even with a font.
	for _, loc := range []string{"ar", "he", "fa", "ur", "ar-EG"} {
		rtl := New("Admin", "/admin").WithLocale(loc)
		if got := rtl.pdfTranslator(i18nRequest(""), true).loc; got != "en" {
			t.Errorf("%s with a font: %q, want en", loc, got)
		}
	}

	// The report is written with the translator it is given: the panel's
	// override (here in Latin letters, which the built-in font can print) is in the file.
	p = New("Admin", "/admin").WithTranslations("de", map[string]string{
		"pdfFooter": "Seite {page} von {pages}", "pdfRecords": "{count} Eintraege", "pdfGeneratedLabel": "Erstellt",
	})
	res := &Resource{Slug: "orders", Label: "Orders", Columns: []Column{TextColumn("name", "Name")}}
	out := renderTablePDF(p.trIn("de"), "Admin", "cyan", res, []map[string]any{{"id": int64(1), "name": "a"}, {"id": int64(2), "name": "b"}}, false, d)
	s := string(out)
	if !strings.Contains(s, "Seite 1 von 1") || !strings.Contains(s, "2 Eintraege") {
		t.Errorf("the report does not use the translator's texts")
	}
	rec := renderRecordPDF(p.trIn("de"), "Admin", "cyan", res, map[string]any{"id": int64(1), "name": "a"}, d)
	if !strings.Contains(string(rec), "Erstellt") || !strings.Contains(string(rec), "Seite 1 von 1") {
		t.Errorf("the record sheet does not use the translator's texts")
	}
	// The exported functions keep writing English.
	if en := string(RenderTablePDF("Admin", "cyan", res, nil, false, d)); !strings.Contains(en, "Page 1 / 1") || !strings.Contains(en, "No records matched") {
		t.Errorf("RenderTablePDF is no longer English")
	}
}

// A language with a region falls back to its base language before English.
func TestTranslatorFallsBackToTheBaseLanguage(t *testing.T) {
	p := New("Admin", "/admin")
	if got, want := (translator{p: p, loc: "ja-JP"}).T("pdfYes"), serverMessages["ja"]["pdfYes"]; got != want || got == serverMessages["en"]["pdfYes"] {
		t.Errorf("ja-JP: %q, want the Japanese %q", got, want)
	}
	if got, want := (translator{loc: "ar-EG"}).T("pdfYes"), serverMessages["ar"]["pdfYes"]; got != want {
		t.Errorf("ar-EG without a panel: %q, want %q", got, want)
	}
	p.WithTranslations("ja", map[string]string{"pdfYes": "はい!"}).WithLabelTranslations("ja", map[string]string{"Orders": "受注"})
	tr := translator{p: p, loc: "ja-JP"}
	if got := tr.T("pdfYes"); got != "はい!" {
		t.Errorf("the ja override for ja-JP: %q", got)
	}
	if got := tr.L("Orders"); got != "受注" {
		t.Errorf("the ja label for ja-JP: %q", got)
	}
	// The region's own text wins over the base language.
	p.WithTranslations("ja-jp", map[string]string{"pdfYes": "ええ"})
	if got := tr.T("pdfYes"); got != "ええ" {
		t.Errorf("the ja-jp override: %q", got)
	}
	if got := (translator{p: p, loc: "xx-YY"}).T("pdfYes"); got != serverMessages["en"]["pdfYes"] {
		t.Errorf("unknown language: %q, want English", got)
	}
}

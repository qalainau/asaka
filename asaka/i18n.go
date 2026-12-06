package asaka

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/web"
)

// localeCookie is the cookie the UI writes when it loads and when the user
// changes the language. The server reads it to write its own texts (flashes,
// validation messages, bulk reasons, PDF, the bell) in the language on screen.
const localeCookie = "asaka_lang"

type localeCtxKey struct{}

// withLocale returns ctx carrying loc for Locale and for the server's texts.
func withLocale(ctx context.Context, loc string) context.Context {
	return context.WithValue(ctx, localeCtxKey{}, loc)
}

// Locale is the language of the request that ctx belongs to: the asaka_lang
// cookie when it names one of the locales the panel offers, otherwise the
// panel's default locale. It works for the *web.Request that a Resource
// callback, an Action, a Stat or a custom page handler gets, and for a context
// derived from it. A queued CSV job sees the language that was on screen when
// it was queued. Anywhere else it returns "en".
//
// An application uses it to write its own flash, Stat value or action message
// in the language on screen.
func Locale(ctx context.Context) string {
	if ctx == nil {
		return "en"
	}
	if v, ok := ctx.Value(localeCtxKey{}).(string); ok && v != "" {
		return v
	}
	// A request that did not come through a panel route has no panel to ask:
	// take the cookie when it looks like a locale.
	if r, ok := ctx.(*web.Request); ok {
		if raw := cookieLocale(r); validLocaleTag(raw) {
			return raw
		}
	}
	return "en"
}

// cookieLocale is the asaka_lang cookie of r, lower case, or "". The cookie is
// written by the browser, not by the server, so EncryptCookies discards it;
// the raw header is read when the decoded cookies do not have it.
func cookieLocale(r *web.Request) (loc string) {
	if r == nil {
		return ""
	}
	// A *web.Request built by hand (a test, a unit of the app) has no request
	// state, and its Cookies panic: it has no cookie.
	defer func() {
		if recover() != nil {
			loc = ""
		}
	}()
	raw := ""
	if c, err := r.Cookie(localeCookie); err == nil {
		raw = c.Value
	} else if r.Request != nil {
		if c, err := r.Request.Cookie(localeCookie); err == nil {
			raw = c.Value
		}
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func validLocaleTag(s string) bool {
	if s == "" || len(s) > 16 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// requestLocale is the language of r for this panel.
func (p *Panel) requestLocale(r *web.Request) string {
	if raw := cookieLocale(r); raw != "" {
		for _, l := range p.availableLocales() {
			if l == raw {
				return l
			}
		}
	}
	return p.defaultLocale()
}

// localized returns r carrying the panel's language of the request, so that
// asaka.Locale(r) and everything derived from r agree with the panel.
func (p *Panel) localized(r *web.Request) *web.Request {
	if r == nil {
		return r
	}
	return r.WithContext(withLocale(r.Context(), p.requestLocale(r)))
}

// localeOf is the language of ctx for this panel.
func (p *Panel) localeOf(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(localeCtxKey{}).(string); ok && v != "" {
			return v
		}
		if r, ok := ctx.(*web.Request); ok {
			return p.requestLocale(r)
		}
	}
	return p.defaultLocale()
}

// translator writes the server's texts in one language. The zero value writes
// English with no overrides.
type translator struct {
	p   *Panel
	loc string
}

// tr is the translator of ctx.
func (p *Panel) tr(ctx context.Context) translator {
	return translator{p: p, loc: p.localeOf(ctx)}
}

// trIn is the translator of a language that was captured earlier, such as the
// one on screen when a CSV job was queued. An empty loc is the panel default.
func (p *Panel) trIn(loc string) translator {
	if loc == "" {
		loc = p.defaultLocale()
	}
	return translator{p: p, loc: loc}
}

// T is the text of key in the translator's language, with each {name} of the
// text replaced by the value that follows name in kv: T("flashCreated",
// "label", "Order"). The lookup order is the panel's WithTranslations of the
// language, Asaka's own text of the language, the panel's English override,
// Asaka's English text, and last the key.
func (t translator) T(key string, kv ...any) string {
	loc := strings.ToLower(t.loc)
	if loc == "" {
		loc = "en"
	}
	text, ok := "", false
	// A language with a region (ja-JP) is read as its own, then as its base language, before English.
	langs := []string{loc}
	if base, _, found := strings.Cut(loc, "-"); found && base != "" {
		langs = append(langs, base)
	}
	for _, l := range langs {
		if t.p != nil {
			if text, ok = t.p.Translations[l][key]; ok {
				break
			}
		}
		if text, ok = serverMessages[l][key]; ok {
			break
		}
	}
	if !ok && t.p != nil {
		text, ok = t.p.Translations["en"][key]
	}
	if !ok {
		text, ok = serverMessages["en"][key]
	}
	if !ok {
		text = key
	}
	if len(kv) >= 2 {
		pairs := make([]string, 0, len(kv))
		for i := 0; i+1 < len(kv); i += 2 {
			pairs = append(pairs, "{"+fmt.Sprint(kv[i])+"}", fmt.Sprint(kv[i+1]))
		}
		text = strings.NewReplacer(pairs...).Replace(text)
	}
	return text
}

// L is the label in the translator's language: the panel's
// WithLabelTranslations entry for it, or the label itself.
func (t translator) L(label string) string {
	if t.p == nil || label == "" {
		return label
	}
	loc := strings.ToLower(t.loc)
	if v := t.p.LabelTranslations[loc][label]; v != "" {
		return v
	}
	if base, _, found := strings.Cut(loc, "-"); found {
		if v := t.p.LabelTranslations[base][label]; v != "" {
			return v
		}
	}
	return label
}

// record is a message about one record: T(key) with {label} the translated
// label and {id} the key of the record.
func (t translator) record(key, label string, id any) string {
	return t.T(key, "label", t.L(label), "id", id)
}

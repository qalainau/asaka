package asaka

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// WithContentLocales configures the content languages supported by fields marked
// with MakeTranslatable(). The first locale is the default language.
func (p *Panel) WithContentLocales(locales ...string) *Panel {
	p.ContentLocales = nil
	seen := make(map[string]bool, len(locales))
	for _, loc := range locales {
		loc = strings.TrimSpace(loc)
		if loc == "" || seen[loc] {
			continue
		}
		seen[loc] = true
		p.ContentLocales = append(p.ContentLocales, loc)
	}
	return p
}

// DefaultContentLocale returns the first configured content locale, or "".
func (p *Panel) DefaultContentLocale() string {
	if p == nil || len(p.ContentLocales) == 0 {
		return ""
	}
	return p.ContentLocales[0]
}

// Translation extracts the text for locale from a translatable column value
// (stored as a JSON object like {"en":"Tea","ja":"お茶"}), falling back to
// fallback and then to the first non-empty translation. Plain non-JSON strings
// are returned as-is so existing records require no data migration.
func Translation(raw any, locale, fallback string) string {
	if raw == nil {
		return ""
	}
	var s string
	switch v := raw.(type) {
	case string:
		s = v
	case []byte:
		s = string(v)
	case map[string]string:
		return pickTranslationMap(v, locale, fallback)
	case map[string]any:
		m := make(map[string]string, len(v))
		for k, val := range v {
			if val != nil {
				m[k] = fmt.Sprint(val)
			}
		}
		return pickTranslationMap(m, locale, fallback)
	default:
		s = fmt.Sprint(v)
	}

	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "{") {
		return s
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return s
	}
	return pickTranslationMap(m, locale, fallback)
}

func pickTranslationMap(m map[string]string, locale, fallback string) string {
	if locale != "" {
		if v := strings.TrimSpace(m[locale]); v != "" {
			return m[locale]
		}
	}
	if fallback != "" {
		if v := strings.TrimSpace(m[fallback]); v != "" {
			return m[fallback]
		}
	}
	for _, v := range m {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ParseTranslations decodes a stored translatable column into a locale->text map.
// A plain non-JSON string is attributed to defaultLocale.
func ParseTranslations(raw any, defaultLocale string) map[string]string {
	out := map[string]string{}
	if raw == nil {
		return out
	}
	switch v := raw.(type) {
	case map[string]string:
		for k, val := range v {
			out[k] = val
		}
		return out
	case map[string]any:
		for k, val := range v {
			if val != nil {
				out[k] = fmt.Sprint(val)
			}
		}
		return out
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") {
			var m map[string]string
			if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
				return m
			}
		}
		if v != "" && defaultLocale != "" {
			out[defaultLocale] = v
		}
		return out
	case []byte:
		return ParseTranslations(string(v), defaultLocale)
	default:
		s := fmt.Sprint(v)
		if s != "" && defaultLocale != "" {
			out[defaultLocale] = s
		}
		return out
	}
}

// MergeTranslation updates a single locale inside an existing translatable column
// while preserving translations for all other locales.
func MergeTranslation(existing any, locale, defaultLocale, plain string) string {
	m := ParseTranslations(existing, defaultLocale)
	target := locale
	if target == "" {
		target = defaultLocale
	}
	if target == "" {
		return plain
	}
	m[target] = plain
	b, err := json.Marshal(m)
	if err != nil {
		return plain
	}
	return string(b)
}

func isTranslatableFieldType(t string) bool {
	switch t {
	case "text", "textarea", "rich_editor", "markdown_editor":
		return true
	default:
		return false
	}
}

func (p *Panel) translatableErrors() []error {
	if p == nil {
		return nil
	}
	var errs []error
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for _, f := range res.EffectiveFields() {
			if !f.Translatable {
				continue
			}
			if !isTranslatableFieldType(f.Type) {
				errs = append(errs, fmt.Errorf("asaka: resource %q field %q: MakeTranslatable() supports text, textarea, rich_editor, and markdown_editor (got %q)", res.Slug, f.Name, f.Type))
			}
			if f.Unique {
				errs = append(errs, fmt.Errorf("asaka: resource %q field %q: MakeTranslatable() cannot be combined with MakeUnique()", res.Slug, f.Name))
			}
			if len(p.ContentLocales) == 0 {
				errs = append(errs, fmt.Errorf("asaka: resource %q field %q: MakeTranslatable() requires Panel.WithContentLocales(...)", res.Slug, f.Name))
			}
		}
	}
	return errs
}

// validateTranslatableValue validates a translatable field payload (either a
// locale->string map or a plain string for the default locale) and returns the
// normalized JSON object string to store.
func validateTranslatableValue(f Field, raw any, locales []string) (any, string) {
	defaultLocale := "en"
	if len(locales) > 0 {
		defaultLocale = locales[0]
	}
	allowed := make(map[string]bool, len(locales))
	for _, l := range locales {
		allowed[l] = true
	}

	m := ParseTranslations(raw, defaultLocale)
	clean := make(map[string]string, len(m))
	for k, v := range m {
		if len(allowed) > 0 && !allowed[k] {
			continue
		}
		if f.Type == "text" {
			v = strings.TrimSpace(v)
		}
		if v != "" {
			clean[k] = v
		}
	}

	defVal := strings.TrimSpace(clean[defaultLocale])
	if f.Required && defVal == "" {
		return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label))
	}

	for loc, v := range clean {
		n := int64(utf8.RuneCountInString(v))
		if f.Min != nil && n < *f.Min {
			return nil, fmt.Sprintf("%s (%s): %s", f.tx.L(f.Label), loc, f.tx.T("valMinLength", "label", f.tx.L(f.Label), "min", *f.Min))
		}
		if f.Max != nil && n > *f.Max {
			return nil, fmt.Sprintf("%s (%s): %s", f.tx.L(f.Label), loc, f.tx.T("valMaxLength", "label", f.tx.L(f.Label), "max", *f.Max))
		}
		if f.Validator != nil {
			if msg := f.Validator(v); msg != "" {
				return nil, fmt.Sprintf("%s (%s): %s", f.tx.L(f.Label), loc, msg)
			}
		}
	}

	if len(clean) == 0 {
		return "", ""
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return nil, fmt.Sprintf("%s: invalid translation payload", f.tx.L(f.Label))
	}
	return string(b), ""
}

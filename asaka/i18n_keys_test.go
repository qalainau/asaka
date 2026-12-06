package asaka

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The server and the screen share one translation table (WithTranslations), so
// a key that both of them know must mean the same thing and take the same
// {placeholders}; a text that differs in meaning gets its own key.
func TestServerAndUIKeysShareTheirPlaceholders(t *testing.T) {
	src, err := os.ReadFile("stubs/lib/i18n.ts")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "const MESSAGES")
	end := strings.Index(text, "const LIBRARY_LABELS")
	if start < 0 || end < start {
		t.Fatal("MESSAGES not found in stubs/lib/i18n.ts")
	}
	localeRe := regexp.MustCompile(`^    ([a-z]{2}): \{$`)
	entryRe := regexp.MustCompile("^        ([A-Za-z0-9_]+): (['\"`])(.*)['\"`],?$")
	// An entry whose text is on the next line: "key:" then the string.
	keyOnlyRe := regexp.MustCompile(`^        ([A-Za-z0-9_]+):$`)
	textRe := regexp.MustCompile("^            (['\"`])(.*)['\"`],?$")
	anyEntryRe := regexp.MustCompile(`^        [A-Za-z0-9_]+:`)
	ui := map[string]map[string]string{}
	loc, pendingKey, entries := "", "", 0
	lines := strings.Split(text[start:end], "\n")
	for _, line := range lines {
		if m := localeRe.FindStringSubmatch(line); m != nil {
			loc = m[1]
			ui[loc] = map[string]string{}
			continue
		}
		if loc == "" {
			continue
		}
		if pendingKey != "" {
			m := textRe.FindStringSubmatch(line)
			if m == nil {
				t.Fatalf("%s/%s: its text is not on the next line as one string: %q", loc, pendingKey, line)
			}
			ui[loc][pendingKey] = m[2]
			pendingKey = ""
			continue
		}
		if anyEntryRe.MatchString(line) {
			entries++
		}
		if m := entryRe.FindStringSubmatch(line); m != nil {
			ui[loc][m[1]] = m[3]
		} else if m := keyOnlyRe.FindStringSubmatch(line); m != nil {
			pendingKey = m[1]
		}
	}
	parsed := 0
	for _, msgs := range ui {
		parsed += len(msgs)
	}
	if parsed != entries {
		t.Errorf("parsed %d of %d UI messages; the parser skips some entries", parsed, entries)
	}
	if len(ui["en"]) < 100 {
		t.Fatalf("parsed only %d English UI messages; the parser needs updating", len(ui["en"]))
	}
	placeholders := func(s string) string {
		var out []string
		for _, m := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	shared := 0
	for l, msgs := range serverMessages {
		for key, srv := range msgs {
			u, ok := ui[l][key]
			if !ok {
				continue
			}
			shared++
			if placeholders(srv) != placeholders(u) {
				t.Errorf("%s/%s: server {%s} and screen {%s} differ (%q vs %q); give one of them its own key", l, key, placeholders(srv), placeholders(u), srv, u)
			}
		}
	}
	// The queued texts have no placeholder, but the server's and the screen's say different things.
	for _, key := range []string{"importQueued", "exportQueued"} {
		if _, ok := serverMessages["en"][key]; ok {
			t.Errorf("server key %q is also a screen key with another meaning", key)
		}
	}
	t.Logf("%d shared keys checked", shared)
}

func TestClassifyColumnTypeOnSQLiteFollowsAffinity(t *testing.T) {
	for typ, want := range map[string]columnKind{
		"MONEY": kindNumber, "NUMBER": kindNumber, "BOOLEAN": kindNumber, "": kindUnknown, "DECIMAL(10,2)": kindNumber,
		"INTEGER": kindNumber, "BIGINT": kindNumber, "DOUBLE": kindNumber,
		"VARCHAR(50)": kindText, "TEXT": kindText, "NCHAR": kindText, "CLOB": kindText,
		"DATE": kindOther, "DATETIME": kindOther, "TIMESTAMP": kindOther, "TIME": kindOther,
	} {
		if got := classifyColumnType(DialectSQLite, typ); got != want {
			t.Errorf("%q = %v, want %v", typ, got, want)
		}
	}
}

func TestPDFLocalesAreReadLikeTheTranslatorReadsThem(t *testing.T) {
	for loc, want := range map[string]bool{"ar": true, "AR": true, "ar-EG": true, "AR-eg": true, " he ": true, "FA-IR": true, "ur": true, "en": false, "EN-us": false, "ja": false, "": false} {
		if got := pdfRTLLocale(loc); got != want {
			t.Errorf("pdfRTLLocale(%q) = %v, want %v", loc, got, want)
		}
	}
	for loc, want := range map[string]bool{"ja": false, "JA": false, "ja-JP": false, "ZH-cn": false, "en": true, "EN-US": true, "de": true, "": true} {
		if got := pdfLatinLocale(loc); got != want {
			t.Errorf("pdfLatinLocale(%q) = %v, want %v", loc, got, want)
		}
	}
}

func TestGenericSearchTranslationsDoNotDescribeTheDemo(t *testing.T) {
	src, err := os.ReadFile("stubs/lib/i18n.ts")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"liveSearchPlaceholder: 'Live search...'", "liveSearchPlaceholder: 'リアルタイム検索...'", "liveSearchPlaceholder: 'بحث فوري...'", "searchPlaceholder: 'Search records...'"} {
		if !strings.Contains(string(src), want) {
			t.Errorf("missing generic translation %q", want)
		}
	}
	for _, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, "10,000") || (strings.Contains(line, "searchHint:") && strings.Contains(line, "PostgreSQL")) {
			t.Errorf("demo-specific translation: %s", line)
		}
	}
}

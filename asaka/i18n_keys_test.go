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
	ui := map[string]map[string]string{}
	loc := ""
	for _, line := range strings.Split(text[start:end], "\n") {
		if m := localeRe.FindStringSubmatch(line); m != nil {
			loc = m[1]
			ui[loc] = map[string]string{}
			continue
		}
		if m := entryRe.FindStringSubmatch(line); m != nil && loc != "" {
			ui[loc][m[1]] = m[3]
		}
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
		"MONEY": kindNumber, "NUMBER": kindNumber, "BOOLEAN": kindNumber, "": kindNumber, "DECIMAL(10,2)": kindNumber,
		"INTEGER": kindNumber, "BIGINT": kindNumber, "DOUBLE": kindNumber,
		"VARCHAR(50)": kindText, "TEXT": kindText, "NCHAR": kindText, "CLOB": kindText,
		"DATE": kindOther, "DATETIME": kindOther, "TIMESTAMP": kindOther, "TIME": kindOther,
	} {
		if got := classifyColumnType(DialectSQLite, typ); got != want {
			t.Errorf("%q = %v, want %v", typ, got, want)
		}
	}
}

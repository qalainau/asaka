package asaka

import "strings"

// quoteIdent safely quotes a PostgreSQL identifier by escaping any embedded
// double quotes (" -> "") and wrapping the result in double quotes.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// neutralizeCSVCell prevents CSV formula injection by prefixing values that
// begin with spreadsheet formula trigger characters with a single quote.
func neutralizeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

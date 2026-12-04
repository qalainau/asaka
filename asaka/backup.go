package asaka

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// WithBackupEnabled enables the O(1) streaming gzip SQL backup endpoint (GET {prefix}/backup.sql.gz).
func (p *Panel) WithBackupEnabled(enabled bool) *Panel {
	p.BackupEnabled = enabled
	return p
}

// handleStreamingBackup streams a gzipped SQL dump of all registered resource tables
// directly to the HTTP response in constant O(1) memory without temp files or external pg_dump.
func (p *Panel) handleStreamingBackup(r *web.Request) *web.Response {
	if !p.BackupEnabled {
		return web.Abort(http.StatusNotFound)
	}

	filename := fmt.Sprintf("asaka-backup-%s.sql.gz", time.Now().UTC().Format("20060102-150405"))
	conn := db.From(r.Context())

	return web.Stream(func(w io.Writer) error {
		gz := gzip.NewWriter(w)
		defer gz.Close()

		fmt.Fprintf(gz, "-- Asaka Streaming SQL Backup (%s)\n", time.Now().UTC().Format(time.RFC3339))
		fmt.Fprintf(gz, "-- Panel: %s (%d resources)\n\n", p.Title, len(p.Resources))

		seen := make(map[string]bool)
		for _, res := range p.Resources {
			if res.Table == "" || seen[res.Table] {
				continue
			}
			seen[res.Table] = true

			fmt.Fprintf(gz, "-- Table: %s\n", res.Table)
			rows, err := conn.QueryContext(r.Context(), fmt.Sprintf(`SELECT * FROM "%s"`, res.Table))
			if err != nil {
				fmt.Fprintf(gz, "-- skipped (%v)\n\n", err)
				continue
			}
			cols, err := rows.Columns()
			if err != nil {
				rows.Close()
				continue
			}

			quotedCols := make([]string, len(cols))
			for i, c := range cols {
				quotedCols[i] = fmt.Sprintf(`"%s"`, c)
			}
			colList := strings.Join(quotedCols, ", ")

			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}

			for rows.Next() {
				if err := rows.Scan(ptrs...); err != nil {
					break
				}
				lit := make([]string, len(cols))
				for i, v := range vals {
					lit[i] = formatSQLLiteral(v)
				}
				if _, err := fmt.Fprintf(gz, `INSERT INTO "%s" (%s) VALUES (%s);`+"\n", res.Table, colList, strings.Join(lit, ", ")); err != nil {
					rows.Close()
					return err
				}
			}
			rows.Close()
			_, _ = io.WriteString(gz, "\n")
		}
		return gz.Flush()
	}).
		WithHeader("Content-Type", "application/gzip").
		WithHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
}

func formatSQLLiteral(v any) string {
	if v == nil {
		return "NULL"
	}
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprintf("%v", x)
	case bool:
		if x {
			return "TRUE"
		}
		return "FALSE"
	case []byte:
		return "'" + strings.ReplaceAll(string(x), "'", "''") + "'"
	case time.Time:
		return "'" + x.UTC().Format(time.RFC3339) + "'"
	default:
		return "'" + strings.ReplaceAll(fmt.Sprintf("%v", x), "'", "''") + "'"
	}
}

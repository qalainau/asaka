package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// runServe starts a zero-config single-binary SQLite admin server (`asaka serve --sqlite ./app.db`).
// Uses the system sqlite3 CLI so no CGO is required.
func runServe(args []string) error {
	fsFlags := flag.NewFlagSet("serve", flag.ContinueOnError)
	var dbPath string
	var port int
	fsFlags.StringVar(&dbPath, "sqlite", "", "path to SQLite database file")
	fsFlags.IntVar(&port, "port", 8090, "HTTP listen port")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(dbPath) == "" {
		return errors.New("--sqlite=<path> is required (e.g. asaka serve --sqlite ./app.db)")
	}
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("sqlite file %q: %w", dbPath, err)
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return errors.New("sqlite3 binary not found in PATH")
	}

	mux := newSQLiteServeMux(dbPath)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	fmt.Printf("Asaka Zero-Config SQLite Admin serving %s on http://%s\n", dbPath, addr)
	return http.ListenAndServe(addr, requireLocalHost(mux))
}

func requireLocalHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.ToLower(strings.TrimSpace(host))
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func neutralizeServeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + s
	}
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if trimmed != "" {
		switch trimmed[0] {
		case '=', '+', '-', '@':
			return "'" + s
		}
	}
	return s
}

func newSQLiteServeMux(dbPath string) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/tables", func(w http.ResponseWriter, r *http.Request) {
		tables, err := sqliteListTables(dbPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"tables": tables})
	})

	mux.HandleFunc("/api/table/", func(w http.ResponseWriter, r *http.Request) {
		table := strings.TrimPrefix(r.URL.Path, "/api/table/")
		if !isSafeSQLiteIdent(table) {
			http.Error(w, "invalid table name", http.StatusBadRequest)
			return
		}
		started := time.Now()
		rows, err := sqliteQueryJSON(dbPath, fmt.Sprintf(`SELECT * FROM "%s" LIMIT 200;`, table))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Server-Timing", fmt.Sprintf("sqlite;dur=%.2f", float64(time.Since(started).Microseconds())/1000.0))
		if r.URL.Query().Get("format") == "csv" {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, table))
			cw := csv.NewWriter(w)
			if len(rows) > 0 {
				var cols []string
				for k := range rows[0] {
					cols = append(cols, k)
				}
				_ = cw.Write(cols)
				for _, row := range rows {
					rec := make([]string, len(cols))
					for i, c := range cols {
						rec[i] = neutralizeServeCSVCell(fmt.Sprintf("%v", row[c]))
					}
					_ = cw.Write(rec)
				}
			}
			cw.Flush()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"table": table, "rows": rows})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		tables, err := sqliteListTables(dbPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		selected := r.URL.Query().Get("table")
		if selected == "" && len(tables) > 0 {
			selected = tables[0]
		}
		var rows []map[string]any
		var queryMs float64
		if selected != "" && isSafeSQLiteIdent(selected) {
			started := time.Now()
			rows, _ = sqliteQueryJSON(dbPath, fmt.Sprintf(`SELECT * FROM "%s" LIMIT 100;`, selected))
			queryMs = float64(time.Since(started).Microseconds()) / 1000.0
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var b strings.Builder
		b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><title>Asaka SQLite Admin</title>`)
		b.WriteString(`<style>body{font-family:system-ui,sans-serif;margin:0;display:flex;min-height:100vh;background:#f8fafc;color:#0f172a}aside{width:220px;background:#0f172a;color:#e2e8f0;padding:16px}aside a{display:block;color:#cbd5e1;text-decoration:none;padding:6px 10px;border-radius:6px;margin-bottom:4px;font-size:13px}aside a.active,aside a:hover{background:#1e293b;color:#fff}main{flex:1;padding:20px;overflow:auto}table{border-collapse:collapse;width:100%;background:#fff;font-size:12.5px}th,td{border:1px solid #e2e8f0;padding:6px 8px;text-align:left}th{background:#f1f5f9}</style></head><body>`)
		b.WriteString(`<aside><h3 style="margin:0 0 12px;font-size:14px">Asaka SQLite</h3>`)
		for _, t := range tables {
			cls := ""
			if t == selected {
				cls = ` class="active"`
			}
			fmt.Fprintf(&b, `<a href="/?table=%s"%s>%s</a>`, html.EscapeString(t), cls, html.EscapeString(t))
		}
		b.WriteString(`</aside><main>`)
		fmt.Fprintf(&b, `<div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:12px"><h2 style="margin:0;font-size:18px">%s</h2><span style="font-size:12px;color:#64748b">SQLite · %.2f ms · <a href="/api/table/%s?format=csv">Export CSV</a></span></div>`,
			html.EscapeString(selected), queryMs, html.EscapeString(selected))
		if len(rows) > 0 {
			var cols []string
			for k := range rows[0] {
				cols = append(cols, k)
			}
			b.WriteString(`<table><thead><tr>`)
			for _, c := range cols {
				fmt.Fprintf(&b, `<th>%s</th>`, html.EscapeString(c))
			}
			b.WriteString(`</tr></thead><tbody>`)
			for _, row := range rows {
				b.WriteString(`<tr>`)
				for _, c := range cols {
					fmt.Fprintf(&b, `<td>%s</td>`, html.EscapeString(fmt.Sprintf("%v", row[c])))
				}
				b.WriteString(`</tr>`)
			}
			b.WriteString(`</tbody></table>`)
		} else {
			b.WriteString(`<p style="color:#64748b;font-size:13px">No rows found.</p>`)
		}
		b.WriteString(`</main></body></html>`)
		_, _ = w.Write([]byte(b.String()))
	})

	return mux
}

func isSafeSQLiteIdent(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
			return false
		}
	}
	return true
}

func sqliteListTables(dbPath string) ([]string, error) {
	rows, err := sqliteQueryJSON(dbPath, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name;`)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if name, ok := r["name"].(string); ok && name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

func sqliteQueryJSON(dbPath, query string) ([]map[string]any, error) {
	cmd := exec.Command("sqlite3", "-json", dbPath, query)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("sqlite3: %w (%s)", err, strings.TrimSpace(errBuf.String()))
	}
	raw := bytes.TrimSpace(out.Bytes())
	if len(raw) == 0 {
		return nil, nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

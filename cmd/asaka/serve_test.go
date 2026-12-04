package main

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteServeMux(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 binary not available")
	}

	dbPath := filepath.Join(t.TempDir(), "test.db")
	cmd := exec.Command("sqlite3", dbPath, `CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO items (name) VALUES ('Alpha'), ('Beta');`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create sqlite db: %v (%s)", err, out)
	}

	mux := newSQLiteServeMux(dbPath)

	// 1. JSON tables endpoint
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tables", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items"`) {
		t.Fatalf("unexpected /api/tables: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. HTML UI endpoint
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?table=items", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Alpha") {
		t.Fatalf("unexpected HTML response: code=%d", rec.Code)
	}

	// 3. CSV export endpoint + Server-Timing header
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/table/items?format=csv", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Server-Timing"), "sqlite;dur=") || !strings.Contains(rec.Body.String(), "Beta") {
		t.Fatalf("unexpected CSV response: code=%d header=%s body=%s", rec.Code, rec.Header().Get("Server-Timing"), rec.Body.String())
	}
}

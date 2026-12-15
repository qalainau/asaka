package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFromCSV(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "quotes.csv")
	csvContent := "\uFEFFquote_no,customer_email,amount,is_approved,issued_date\nQ-001,a@example.com,12000,true,2026-12-01\n"
	if err := os.WriteFile(csvPath, []byte(csvContent), 0o644); err != nil {
		t.Fatalf("write csv: %v", err)
	}

	outDir := filepath.Join(dir, "app")
	if err := runFromCSV([]string{"client_quotes", csvPath, "--out", outDir}); err != nil {
		t.Fatalf("runFromCSV failed: %v", err)
	}

	expected := []string{
		filepath.Join(outDir, "database", "migrations", "create_client_quotes_table.go"),
		filepath.Join(outDir, "models", "clientquote.go"),
		filepath.Join(outDir, "admin", "client_quotes_resource.go"),
		filepath.Join(outDir, "database", "seeders", "client_quotes_seeder.go"),
	}
	for _, p := range expected {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("expected generated file %s: %v", p, err)
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			t.Fatalf("generated file %s is empty", p)
		}
	}

	// Second run without --force should fail safely
	if err := runFromCSV([]string{"client_quotes", csvPath, "--out", outDir}); err == nil {
		t.Fatalf("expected error without --force when files exist")
	}
	// With --force should succeed
	if err := runFromCSV([]string{"client_quotes", csvPath, "--out", outDir, "--force"}); err != nil {
		t.Fatalf("expected --force to overwrite: %v", err)
	}
}

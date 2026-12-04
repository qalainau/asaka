package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureDarkModeCSS(t *testing.T) {
	dir := t.TempDir()
	cssPath := filepath.Join(dir, "app.css")

	// Missing file is a no-op without error.
	updated, err := ensureDarkModeCSS(cssPath)
	if err != nil || updated {
		t.Fatalf("missing file: updated=%v err=%v", updated, err)
	}

	// File without directive gets it appended.
	if err := os.WriteFile(cssPath, []byte("@import \"tailwindcss\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	updated, err = ensureDarkModeCSS(cssPath)
	if err != nil || !updated {
		t.Fatalf("first update: updated=%v err=%v", updated, err)
	}
	got, _ := os.ReadFile(cssPath)
	if !strings.Contains(string(got), darkVariantDirective) {
		t.Fatalf("directive not written: %s", string(got))
	}

	// Second call is idempotent.
	updated, err = ensureDarkModeCSS(cssPath)
	if err != nil || updated {
		t.Fatalf("second update should be idempotent: updated=%v err=%v", updated, err)
	}
}

func TestHasPackageDependency(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "package.json")
	if hasPackageDependency(pkg, "lucide-react") {
		t.Fatal("missing package.json should return false")
	}
	if err := os.WriteFile(pkg, []byte(`{"dependencies":{"lucide-react":"^0.500.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !hasPackageDependency(pkg, "lucide-react") {
		t.Fatal("expected lucide-react to be detected")
	}
	if hasPackageDependency(pkg, "nonexistent-pkg") {
		t.Fatal("unexpected dependency match")
	}
}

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

func TestPanelStepIsThePackageForm(t *testing.T) {
	got := panelStep(2, false)
	for _, want := range []string{"2. Install Asaka as a package", "asaka.Package(admin.NewPanel())", "3. Create Asaka's tables", "laravel migrate"} {
		if !strings.Contains(got, want) {
			t.Errorf("package step lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, ".Mount(route)") {
		t.Errorf("package step still tells to Mount:\n%s", got)
	}
}

func TestPanelStepWithMountKeepsTheOlderForm(t *testing.T) {
	got := panelStep(2, true)
	for _, want := range []string{"2. Register and mount your panel in routes/web.go", ".Mount(route)"} {
		if !strings.Contains(got, want) {
			t.Errorf("--mount step lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "asaka.Package") {
		t.Errorf("--mount step mentions the package:\n%s", got)
	}
}

func TestInstallExtensionsWritesTheViteAdapterAndTheStub(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := runInstall([]string{"--extensions"}); err != nil {
		t.Fatal(err)
	}
	adapter, err := os.ReadFile("vite.asaka.ts")
	if err != nil {
		t.Fatalf("vite.asaka.ts: %v", err)
	}
	for _, want := range []string{"window.Asaka", "react/jsx-runtime", "asaka-extensions"} {
		if !strings.Contains(string(adapter), want) {
			t.Errorf("vite.asaka.ts lacks %q", want)
		}
	}
	stub, err := os.ReadFile(filepath.Join("resources", "js", "asaka-extensions.ts"))
	if err != nil {
		t.Fatalf("asaka-extensions.ts: %v", err)
	}
	if !strings.Contains(string(stub), "registerAsakaField") {
		t.Errorf("the stub shows no registerAsakaField:\n%s", stub)
	}
	// The bundled UI has the pages: nothing is copied into resources/js/pages.
	if _, err := os.Stat(filepath.Join("resources", "js", "pages")); err == nil {
		t.Error("--extensions copied the UI pages")
	}

	// Files that the application has changed stay, unless --force.
	if err := os.WriteFile("vite.asaka.ts", []byte("// mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runInstall([]string{"--extensions"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile("vite.asaka.ts"); string(got) != "// mine\n" {
		t.Errorf("vite.asaka.ts was overwritten without --force: %s", got)
	}
	if err := runInstall([]string{"--extensions", "--force"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile("vite.asaka.ts"); !strings.Contains(string(got), "window.Asaka") {
		t.Errorf("--force did not rewrite vite.asaka.ts: %s", got)
	}
}

func TestInstallWithoutExtensionsDoesNotWriteThem(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := runInstall(nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"vite.asaka.ts", filepath.Join("resources", "js", "asaka-extensions.ts")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("a default install wrote %s", path)
		}
	}
	if _, err := os.Stat(filepath.Join("resources", "js", "pages", "Admin", "Dashboard.tsx")); err != nil {
		t.Errorf("a default install lacks the UI pages: %v", err)
	}
}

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

func TestInstallDefaultUsesBundledUIAndWritesSkillAndScaffolds(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("go.mod", []byte("module example.com/acme\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join("tests", "feature"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := runInstall(nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"vite.asaka.ts", filepath.Join("resources", "js", "asaka-extensions.ts"), filepath.Join("resources", "js", "pages", "Admin", "Dashboard.tsx")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("a default bundled install should not write %s", path)
		}
	}
	skillBytes, err := os.ReadFile(filepath.Join(".agents", "skills", "asaka", "SKILL.md"))
	if err != nil {
		t.Fatalf("expected consumer SKILL.md to be installed: %v", err)
	}
	if !strings.Contains(string(skillBytes), "asakatest.VerifyApp") || !strings.Contains(string(skillBytes), "WithBundledUI()") {
		t.Errorf("installed SKILL.md missing canonical workflow:\n%s", string(skillBytes))
	}
	panelBytes, err := os.ReadFile(filepath.Join("admin", "panel.go"))
	if err != nil {
		t.Fatalf("expected admin/panel.go to be scaffolded: %v", err)
	}
	if !strings.Contains(string(panelBytes), "WithBundledUI()") || !strings.Contains(string(panelBytes), "WithStrictModelColumns(true)") {
		t.Errorf("unexpected admin/panel.go:\n%s", string(panelBytes))
	}
	contractTestBytes, err := os.ReadFile(filepath.Join("tests", "feature", "admin_contract_test.go"))
	if err != nil {
		t.Fatalf("expected tests/feature/admin_contract_test.go to be scaffolded: %v", err)
	}
	if !strings.Contains(string(contractTestBytes), "asakatest.VerifyApp(t, admin.Panel, client, asakatest.ContractWrites())") {
		t.Errorf("unexpected admin_contract_test.go:\n%s", string(contractTestBytes))
	}
}

func TestInstallPublishUICopiesPagesAndAutoUpgradesOnForce(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := runInstall([]string{"--publish-ui"}); err != nil {
		t.Fatal(err)
	}
	dashPath := filepath.Join("resources", "js", "pages", "Admin", "Dashboard.tsx")
	if _, err := os.Stat(dashPath); err != nil {
		t.Fatalf("--publish-ui lacks the UI pages: %v", err)
	}
	if _, err := os.Stat(filepath.Join(".agents", "skills", "asaka", "SKILL.md")); err != nil {
		t.Fatalf("--publish-ui lacks SKILL.md: %v", err)
	}

	// Simulate upgrading an app that already published UI files via `asaka install --force`.
	if err := os.WriteFile(dashPath, []byte("// outdated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runInstall([]string{"--force"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dashPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == "// outdated\n" {
		t.Fatal("expected `asaka install --force` to upgrade existing published UI stubs")
	}
}

func TestRunSkillCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	custom := filepath.Join("custom", "SKILL.md")
	if err := runSkill([]string{"--path=" + custom}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(custom, []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runSkill([]string{"--path=" + custom}); err == nil {
		t.Fatal("expected error without --force when skill already exists")
	}
	if err := runSkill([]string{"--path=" + custom, "--force"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(custom)
	if !strings.Contains(string(got), "Asaka") {
		t.Fatalf("expected overwritten skill content, got %q", string(got))
	}
}

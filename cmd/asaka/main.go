package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/asaka/stubs"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "install":
		if err := runInstall(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka install: %v\n", err)
			os.Exit(1)
		}
	case "skill":
		if err := runSkill(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka skill: %v\n", err)
			os.Exit(1)
		}
	case "make:resource":
		if err := runMakeResource(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka make:resource: %v\n", err)
			os.Exit(1)
		}
	case "make:page":
		if err := runMakePage(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka make:page: %v\n", err)
			os.Exit(1)
		}
	case "make:widget":
		if err := runMakeWidget(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka make:widget: %v\n", err)
			os.Exit(1)
		}
	case "make:relation-manager":
		if err := runMakeRelationManager(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka make:relation-manager: %v\n", err)
			os.Exit(1)
		}
	case "from-csv":
		if err := runFromCSV(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka from-csv: %v\n", err)
			os.Exit(1)
		}
	case "serve":
		if err := runServe(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "asaka serve: %v\n", err)
			os.Exit(1)
		}
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Asaka CLI — Server-driven admin panel for Laravel Go

Usage:
  asaka <command> [arguments] [flags]

Commands:
  install [--publish-ui] [--extensions] [--mount]
                                               Set up Asaka with WithBundledUI(), install the version-matched
                                               .agents/skills/asaka/SKILL.md, and scaffold admin/panel.go +
                                               contract test when go.mod is present (copies no UI TSX files).
                                               Pass --publish-ui to copy the 20 Core React/TypeScript UI files,
                                               or --extensions to scaffold vite.asaka.ts + asaka-extensions.ts.
  skill [--path=.agents/skills/asaka/SKILL.md] [--force]
                                               Write/update the version-matched Asaka AI agent skill
  make:resource <Name> [--from-model] [--model-dir=models] [--from-db] [--table=...] [--dsn=...] [--dir=admin]
                                               Generate a new asaka.Resource Go file (from Go model or DB schema)
  make:page <Name>                             Generate a new custom asaka.Page Go file
  make:widget <Name> [--type=stats|chart|table] [--chart=line|bar|area|pie|doughnut|scatter|bubble|radar|polarArea]
                                               Generate a new asaka.Widget Go file
  make:relation-manager <Resource> <Relation>  Generate a new CRUD asaka.RelationTab Go file
  from-csv <table> <file.csv> [--out=.] [--force]
                                               Generate Migration, Model, Resource, and Seeder from a client CSV
  serve --sqlite=<path> [--port=8090]          Start a zero-config SQLite admin UI in one command

Flags:
  --force, -f    Overwrite existing files
  --publish-ui   Copy Asaka's 20 Core React/TypeScript UI files into resources/js/
  --from-model   Introspect Go model struct in models/ for make:resource
  --from-db      Introspect PostgreSQL, MySQL, or SQLite table schema for make:resource
  --dsn=...      Database connection URL (defaults to DATABASE_URL or .env)`)
}

func runSkill(args []string) error {
	fsFlags := flag.NewFlagSet("skill", flag.ContinueOnError)
	var dst string
	var force bool
	fsFlags.StringVar(&dst, "path", asaka.DefaultSkillPath, "destination SKILL.md path")
	fsFlags.BoolVar(&force, "force", false, "overwrite existing SKILL.md")
	fsFlags.BoolVar(&force, "f", false, "overwrite existing SKILL.md (shorthand)")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	created, err := asaka.WriteConsumerSkill(dst, force)
	if err != nil {
		return err
	}
	if created {
		fmt.Printf("Created Asaka agent skill %s\n", dst)
	} else {
		fmt.Printf("Updated Asaka agent skill %s\n", dst)
	}
	return nil
}

func installSkillIfNeeded(force, noSkill bool) error {
	if noSkill {
		return nil
	}
	created, err := asaka.WriteConsumerSkill(asaka.DefaultSkillPath, force)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Printf("  skip   %s (already exists; pass --force to update)\n", asaka.DefaultSkillPath)
			return nil
		}
		return err
	}
	if created {
		fmt.Printf("  create %s\n", asaka.DefaultSkillPath)
	} else {
		fmt.Printf("  update %s\n", asaka.DefaultSkillPath)
	}
	return nil
}

func runInstall(args []string) error {
	fsFlags := flag.NewFlagSet("install", flag.ContinueOnError)
	var force, mount, extensions, publishUI, noSkill bool
	fsFlags.BoolVar(&force, "force", false, "overwrite existing files")
	fsFlags.BoolVar(&force, "f", false, "overwrite existing files (shorthand)")
	fsFlags.BoolVar(&mount, "mount", false, "print the older Mount setup (routes/web.go) instead of the package setup")
	fsFlags.BoolVar(&extensions, "extensions", false, "write vite.asaka.ts and resources/js/asaka-extensions.ts for Panel.WithBundledUI, and copy no UI files")
	fsFlags.BoolVar(&publishUI, "publish-ui", false, "copy Asaka's 20 Core React/TypeScript UI files into resources/js/")
	fsFlags.BoolVar(&noSkill, "no-skill", false, "do not write .agents/skills/asaka/SKILL.md")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if extensions {
		if err := installSkillIfNeeded(force, noSkill); err != nil {
			return err
		}
		return installExtensions(force)
	}

	// Automatically preserve published-UI upgrades when resources/js/pages/Admin/Dashboard.tsx already exists.
	_, dashErr := os.Stat(filepath.Join("resources", "js", "pages", "Admin", "Dashboard.tsx"))
	if publishUI || dashErr == nil {
		return installPublishedUI(force, mount, noSkill)
	}

	return installBundledSetup(force, mount, noSkill)
}

func installBundledSetup(force, mount, noSkill bool) error {
	fmt.Println("Setting up Asaka (WithBundledUI — zero copied UI files) ...")
	if err := installSkillIfNeeded(force, noSkill); err != nil {
		return err
	}

	modPath := readGoModulePath("go.mod")
	if modPath != "" {
		if err := scaffoldBundledAdminFiles(modPath, force); err != nil {
			return err
		}
	}

	fmt.Println("\nNext steps:")
	step := 1
	fmt.Print(panelStep(step, mount))
	step++
	if !mount {
		step++
	}
	fmt.Printf("  %d. Generate resources from your Go models and verify:\n       go run github.com/qalainau/asaka/cmd/asaka make:resource Order --from-model\n       go test ./...\n", step)
	return nil
}

func scaffoldBundledAdminFiles(modPath string, force bool) error {
	panelPath := filepath.Join("admin", "panel.go")
	if !dirHasGoFiles("admin") || (force && fileExists(panelPath)) {
		panelSrc := fmt.Sprintf(`package admin

import "github.com/qalainau/asaka/asaka"

// Panel is registered in bootstrap/app.go via asaka.Package(admin.Panel).
var Panel = NewPanel()

func NewPanel() *asaka.Panel {
	return asaka.New("Admin", "/admin").
		WithBundledUI().
		WithStrictModelColumns(true).
		WithoutAuth() // Replace with asaka.WithAccounts[models.User](p, ...) or .WithAuthGuard(...) before production
}
`)
		existed := fileExists(panelPath)
		if err := os.MkdirAll("admin", 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(panelPath, []byte(panelSrc), 0o644); err != nil {
			return err
		}
		if existed {
			fmt.Printf("  update %s\n", panelPath)
		} else {
			fmt.Printf("  create %s\n", panelPath)
		}
	}

	if dirExists(filepath.Join("tests", "feature")) {
		testPath := filepath.Join("tests", "feature", "admin_contract_test.go")
		if !fileExists(testPath) || force {
			existed := fileExists(testPath)
			testSrc := fmt.Sprintf(`package feature_test

import (
	"testing"

	%q
	"github.com/qalainau/asaka/asaka/asakatest"
	%q
)

func TestAdminPanelHoldsItsContract(t *testing.T) {
	client := tests.New(t)
	asakatest.VerifyApp(t, admin.Panel, client, asakatest.ContractWrites())
}
`, modPath+"/admin", modPath+"/tests")
			if err := os.WriteFile(testPath, []byte(testSrc), 0o644); err != nil {
				return err
			}
			if existed {
				fmt.Printf("  update %s\n", testPath)
			} else {
				fmt.Printf("  create %s\n", testPath)
			}
		}
	}
	return nil
}

func installPublishedUI(force, mount, noSkill bool) error {
	var created, updated, skipped int

	fmt.Println("Installing Asaka Core UI files into resources/js/ ...")
	if err := installSkillIfNeeded(force, noSkill); err != nil {
		return err
	}
	for _, rel := range stubs.Paths {
		data, err := fs.ReadFile(stubs.Files, rel)
		if err != nil {
			return fmt.Errorf("read embedded %s: %w", rel, err)
		}

		dst := filepath.Join("resources", "js", filepath.FromSlash(rel))
		_, statErr := os.Stat(dst)
		exists := statErr == nil
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", dst, statErr)
		}

		if exists && !force {
			fmt.Printf("  skip   %s (already exists; pass --force to overwrite)\n", dst)
			skipped++
			continue
		}

		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(dst), err)
		}

		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", dst, err)
		}

		if exists {
			fmt.Printf("  update %s\n", dst)
			updated++
		} else {
			fmt.Printf("  create %s\n", dst)
			created++
		}
	}

	fmt.Printf("\nDone (%d created, %d updated, %d skipped).\n", created, updated, skipped)

	cssUpdated, cssErr := ensureDarkModeCSS(filepath.Join("resources", "css", "app.css"))
	if cssErr != nil {
		fmt.Printf("  warn   could not update resources/css/app.css: %v\n", cssErr)
	} else if cssUpdated {
		fmt.Println("  update resources/css/app.css (added @custom-variant dark)")
	}

	hasLucide := hasPackageDependency("package.json", "lucide-react")
	fmt.Println("\nNext steps:")
	step := 1
	if !hasLucide {
		fmt.Printf("  %d. Install the icon package:\n       npm install lucide-react\n\n", step)
		step++
	}
	if !hasPackageDependency("package.json", "qrcode-generator") {
		fmt.Printf("  %d. Install the authenticator QR package:\n       npm install qrcode-generator\n\n", step)
		step++
	}
	if !cssUpdated && !fileContains(filepath.Join("resources", "css", "app.css"), "@custom-variant dark") {
		fmt.Printf("  %d. Enable class-based dark mode in resources/css/app.css:\n       @custom-variant dark (&:where(.dark, .dark *));\n\n", step)
		step++
	}
	fmt.Print(panelStep(step, mount))
	step++
	if !mount {
		step++
	}
	fmt.Printf("  %d. Build assets and start your app:\n       npm run build\n", step)
	return nil
}

// panelStep is the install step that wires the panel into the app: the package
// form, or the older Mount form with --mount.
func panelStep(step int, mount bool) string {
	if mount {
		return fmt.Sprintf("  %d. Register and mount your panel in routes/web.go:\n       asaka.New(\"Admin\", \"/admin\").WithAuthGuard(requireAuth).Register(...).Mount(route)\n       (or asaka.WithAccounts[models.User](panel, ...); .WithoutAuth() mounts publicly, for demos only)\n\n", step)
	}
	return fmt.Sprintf("  %d. Install Asaka as a package in bootstrap/app.go (no routes/web.go change):\n       Packages: []laravel.Package{asaka.Package(admin.NewPanel())},\n       where admin.NewPanel() is asaka.New(\"Admin\", \"/admin\").WithBundledUI().WithAuthGuard(requireAuth).Register(...)\n       (or asaka.WithAccounts[models.User](panel, ...); .WithoutAuth() serves publicly, for demos only)\n\n  %d. Create Asaka's tables:\n       laravel migrate\n\n", step, step+1)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func dirHasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			return true
		}
	}
	return false
}

const darkVariantDirective = "@custom-variant dark (&:where(.dark, .dark *));"

func ensureDarkModeCSS(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	content := string(b)
	if strings.Contains(content, "@custom-variant dark") {
		return false, nil
	}
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += "\n" + darkVariantDirective + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func hasPackageDependency(pkgJSONPath, pkgName string) bool {
	b, err := os.ReadFile(pkgJSONPath)
	if err != nil {
		return false
	}
	return strings.Contains(string(b), `"`+pkgName+`"`)
}

func fileContains(path, substr string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(b), substr)
}

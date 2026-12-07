package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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
  install [--mount]                            Copy Asaka Core React/TypeScript UI files into resources/js/
                                               (--mount: print the older routes/web.go Mount setup, not the package setup)
  install --extensions                         For Panel.WithBundledUI: write vite.asaka.ts and
                                               resources/js/asaka-extensions.ts (copies no UI files)
  make:resource <Name> [--from-db] [--table=...] [--dsn=...] [--dir=admin]
                                               Generate a new asaka.Resource Go file (optionally from PostgreSQL)
  make:page <Name>                             Generate a new custom asaka.Page Go file
  make:widget <Name> [--type=stats|chart|table] [--chart=line|bar|area|pie|doughnut|scatter|bubble|radar|polarArea] Generate a new asaka.Widget Go file
  make:relation-manager <Resource> <Relation>  Generate a new CRUD asaka.RelationTab Go file
  serve --sqlite=<path> [--port=8090]          Start a zero-config SQLite admin UI in one command

Flags:
  --force, -f    Overwrite existing files
  --from-db      Introspect PostgreSQL table schema for make:resource
  --dsn=...      PostgreSQL connection string (defaults to DATABASE_URL or .env)`)
}

func runInstall(args []string) error {
	fsFlags := flag.NewFlagSet("install", flag.ContinueOnError)
	var force bool
	fsFlags.BoolVar(&force, "force", false, "overwrite existing files")
	fsFlags.BoolVar(&force, "f", false, "overwrite existing files (shorthand)")
	var mount bool
	fsFlags.BoolVar(&mount, "mount", false, "print the older Mount setup (routes/web.go) instead of the package setup")
	var extensions bool
	fsFlags.BoolVar(&extensions, "extensions", false, "write vite.asaka.ts and resources/js/asaka-extensions.ts for Panel.WithBundledUI, and copy no UI files")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if extensions {
		return installExtensions(force)
	}

	var created, updated, skipped int

	fmt.Println("Installing Asaka Core UI files into resources/js/ ...")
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
		return fmt.Sprintf("  %d. Register and mount your panel in routes/web.go:\n       asaka.New(\"Admin\", \"/admin\").WithAuthGuard(requireAuth).Register(...).Mount(route)\n       (or .WithAuth(asaka.AuthConfig{...}); .WithoutAuth() mounts publicly, for demos only)\n\n", step)
	}
	return fmt.Sprintf("  %d. Install Asaka as a package in bootstrap/app.go (no routes/web.go change):\n       Packages: []laravel.Package{asaka.Package(admin.NewPanel())},\n       where admin.NewPanel() is asaka.New(\"Admin\", \"/admin\").WithAuthGuard(requireAuth).Register(...)\n       (or .WithAuth(asaka.AuthConfig{...}); .WithoutAuth() serves publicly, for demos only)\n\n  %d. Create Asaka's tables:\n       laravel migrate\n\n", step, step+1)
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

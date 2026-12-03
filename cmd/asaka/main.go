package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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
  install                                      Copy Asaka Core React/TypeScript UI files into resources/js/
  make:resource <Name> [--from-db] [--table=...] [--dsn=...] [--dir=admin]
                                               Generate a new asaka.Resource Go file (optionally from PostgreSQL)
  make:page <Name>                             Generate a new custom asaka.Page Go file
  make:widget <Name> [--type=stats|chart|table] Generate a new asaka.Widget Go file
  make:relation-manager <Resource> <Relation>  Generate a new CRUD asaka.RelationTab Go file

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

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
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
	fmt.Print(`
Next steps:
  1. Install the icon package:
       npm install lucide-react

  2. Enable class-based dark mode in resources/css/app.css:
       @custom-variant dark (&:where(.dark, .dark *));

  3. Register and mount your panel in routes/web.go:
       asaka.New("Admin", "/admin").Register(...).Mount(route)

  4. Build assets and start your app:
       npm run build
`)
	return nil
}

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qalainau/asaka/asaka"
)

func runFromCSV(args []string) error {
	fsFlags := flag.NewFlagSet("from-csv", flag.ContinueOnError)
	var outDir string
	var force bool
	fsFlags.StringVar(&outDir, "out", ".", "Target project root directory")
	fsFlags.BoolVar(&force, "force", false, "Overwrite existing files")
	fsFlags.BoolVar(&force, "f", false, "Overwrite existing files")

	// Support both `asaka from-csv <table> <file.csv> [flags]` and `asaka from-csv [flags] <table> <file.csv>`.
	var positional []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flagArgs = append(flagArgs, args[i])
			if !strings.Contains(args[i], "=") && args[i] != "--force" && args[i] != "-f" && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			positional = append(positional, args[i])
		}
	}
	if err := fsFlags.Parse(flagArgs); err != nil {
		return err
	}
	if len(positional) < 2 {
		return fmt.Errorf("usage: asaka from-csv <table_name> <file.csv> [--out=.] [--force]")
	}
	tableName := positional[0]
	csvPath := positional[1]

	f, err := os.Open(csvPath)
	if err != nil {
		return fmt.Errorf("open csv %q: %w", csvPath, err)
	}
	defer f.Close()

	sc, err := asaka.ScaffoldFromCSV(tableName, f)
	if err != nil {
		return err
	}

	files := []struct {
		rel     string
		content string
	}{
		{filepath.Join("database", "migrations", fmt.Sprintf("create_%s_table.go", sc.TableName)), sc.MigrationGo},
		{filepath.Join("models", fmt.Sprintf("%s.go", strings.ToLower(sc.StructName))), sc.ModelGo},
		{filepath.Join("admin", fmt.Sprintf("%s_resource.go", sc.TableName)), sc.ResourceGo},
		{filepath.Join("database", "seeders", fmt.Sprintf("%s_seeder.go", sc.TableName)), sc.SeederGo},
	}

	for _, item := range files {
		full := filepath.Join(outDir, item.rel)
		if !force {
			if _, statErr := os.Stat(full); statErr == nil {
				return fmt.Errorf("file already exists: %s (use --force to overwrite)", full)
			}
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(item.content), 0o644); err != nil {
			return err
		}
		fmt.Printf("Created %s\n", full)
	}
	return nil
}

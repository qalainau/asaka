package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/qalainau/asaka/asaka"
)

var validGeneratorNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]*$`)

func validateGeneratorName(name string) error {
	trimmed := strings.TrimSpace(name)
	if !validGeneratorNameRe.MatchString(trimmed) {
		return fmt.Errorf("invalid generator name %q: must start with a letter and contain only letters, digits, spaces, underscores, or hyphens", name)
	}
	return nil
}

func toSnakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.ReplaceAll(b.String(), "-", "_")
}

func toKebabCase(s string) string {
	return strings.ReplaceAll(toSnakeCase(s), "_", "-")
}

func toPascalCase(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

func pluralizeSimple(s string) string {
	if strings.HasSuffix(s, "s") {
		return s
	}
	if strings.HasSuffix(s, "y") && len(s) > 1 {
		return s[:len(s)-1] + "ies"
	}
	return s + "s"
}

func writeGeneratedFile(path, content string, force bool) error {
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("%s already exists (pass --force to overwrite)", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// reorderFlagArgs moves flag tokens before positional arguments so Go's
// standard flag.FlagSet can parse flags regardless of position.
func reorderFlagArgs(args []string, valueFlags map[string]bool) []string {
	var flags, positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") {
				name := strings.TrimLeft(arg, "-")
				if valueFlags[name] && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	return append(flags, positionals...)
}

func runMakeResource(args []string) error {
	fsFlags := flag.NewFlagSet("make:resource", flag.ContinueOnError)
	var table, dir, dsn, modelDir string
	var force, fromDB, fromModel bool
	fsFlags.StringVar(&table, "table", "", "database table name (defaults to plural snake_case)")
	fsFlags.StringVar(&dir, "dir", "admin", "target package directory")
	fsFlags.BoolVar(&force, "force", false, "overwrite existing file")
	fsFlags.BoolVar(&fromModel, "from-model", false, "introspect a Go model struct in models/ to generate a Model[T]() resource")
	fsFlags.StringVar(&modelDir, "model-dir", "models", "Go models package directory")
	fsFlags.BoolVar(&fromDB, "from-db", false, "introspect a live PostgreSQL, MySQL, or SQLite table to generate Columns, Filters, FormSchema, and InfolistSchema")
	fsFlags.StringVar(&dsn, "dsn", "", "database connection URL (defaults to DATABASE_URL env or .env)")

	reordered := reorderFlagArgs(args, map[string]bool{
		"table":     true,
		"dir":       true,
		"dsn":       true,
		"model-dir": true,
	})
	if err := fsFlags.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fsFlags.NArg() < 1 {
		return fmt.Errorf("usage: asaka make:resource <Name> [--from-model] [--model-dir=models] [--from-db] [--table=...] [--dsn=...] [--dir=admin] [--force]")
	}

	rawName := fsFlags.Arg(0)
	if err := validateGeneratorName(rawName); err != nil {
		return err
	}
	pascal := toPascalCase(rawName)
	singular := pascal
	plural := pluralizeSimple(pascal)
	slug := toKebabCase(plural)
	explicitTable := table != ""
	if table == "" {
		table = toSnakeCase(plural)
	}
	pkg := filepath.Base(dir)

	var content string
	switch {
	case fromModel:
		parsed, err := introspectGoModelDir(modelDir, singular)
		if err != nil {
			return err
		}
		importPath := resolveModelImportPath(modelDir)
		modelExpr := parsed.Name
		if importPath != "" && parsed.PkgName != sanitizePackageName(pkg) {
			modelExpr = parsed.PkgName + "." + parsed.Name
		} else {
			importPath = ""
		}
		content = renderResourceFromSchema(pkg, parsed.Name, pluralizeSimple(parsed.Name), toKebabCase(pluralizeSimple(parsed.Name)), parsed.TableName, importPath, modelExpr, parsed.Columns, parsed.FKs)

	case fromDB:
		resolvedDSN := resolveDSN(dsn)
		if resolvedDSN == "" {
			return fmt.Errorf("no database DSN found: pass --dsn, set DATABASE_URL, or configure DATABASE_URL / DB_CONNECTION in .env")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		cols, fks, err := introspectDatabaseTable(ctx, resolvedDSN, table)
		if err != nil {
			return err
		}
		var importPath, modelExpr string
		if parsed, mErr := introspectGoModelDir(modelDir, singular); mErr == nil && parsed.TableName == table {
			if ip := resolveModelImportPath(modelDir); ip != "" && parsed.PkgName != sanitizePackageName(pkg) {
				importPath = ip
				modelExpr = parsed.PkgName + "." + parsed.Name
			}
		}
		content = renderResourceFromSchema(pkg, singular, plural, slug, table, importPath, modelExpr, cols, fks)

	default:
		// Auto-detect matching Go model in models/ when --table was not explicitly overridden.
		if !explicitTable {
			if parsed, err := introspectGoModelDir(modelDir, singular); err == nil {
				if importPath := resolveModelImportPath(modelDir); importPath != "" && parsed.PkgName != sanitizePackageName(pkg) {
					content = renderResourceFromSchema(pkg, parsed.Name, pluralizeSimple(parsed.Name), toKebabCase(pluralizeSimple(parsed.Name)), parsed.TableName, importPath, parsed.PkgName+"."+parsed.Name, parsed.Columns, parsed.FKs)
				}
			}
		}
		if content == "" {
			content = fmt.Sprintf(`package %s

import (
	"context"

	"github.com/qalainau/asaka/asaka"
)

func %sResource() *asaka.Resource {
	return &asaka.Resource{
		Slug:          %q,
		Table:         %q, // Tip: replace Table with Model: asaka.Model[models.%s]() when a Go model exists
		Label:         %q,
		SingularLabel: %q,
		Icon:          "file-text",
		Group:         "Management",
		PerPage:       25,
		HasViewPage:   true,
		Columns: []asaka.Column{
			asaka.TextColumn("name", "Name").MakeSortable().MakeSearchable(),
			asaka.DateColumn("created_at", "Created At").MakeSortable(),
		},
		Filters: []asaka.Filter{},
		FormSchema: asaka.Schema(
			asaka.Section("%s Details",
				asaka.TextInput("name", "Name").MakeRequired().Node(),
			).WithColumns(2),
		),
		InfolistSchema: asaka.Infolist(
			asaka.InfoSection("%s Details",
				asaka.TextEntry("name", "Name").MakeCopyable().Node(),
				asaka.DateEntry("created_at", "Created At").Node(),
			).WithColumns(2),
		),
		HeaderActions: []asaka.Action{
			asaka.NewAction("refresh", "Refresh").WithRun(func(ctx context.Context, _ []int64) (string, error) {
				return "Refreshed %s.", nil
			}),
		},
	}
}
`, pkg, plural, slug, table, singular, plural, singular, singular, singular, plural)
		}
	}

	outPath := filepath.Join(dir, toSnakeCase(plural)+"_resource.go")
	if err := writeGeneratedFile(outPath, content, force); err != nil {
		return err
	}
	fmt.Printf("Created resource %s\n", outPath)
	return nil
}

func runMakePage(args []string) error {
	fsFlags := flag.NewFlagSet("make:page", flag.ContinueOnError)
	var dir string
	var force bool
	fsFlags.StringVar(&dir, "dir", "admin", "target package directory")
	fsFlags.BoolVar(&force, "force", false, "overwrite existing file")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fsFlags.NArg() < 1 {
		return fmt.Errorf("usage: asaka make:page <Name> [--dir=admin]")
	}

	rawName := fsFlags.Arg(0)
	if err := validateGeneratorName(rawName); err != nil {
		return err
	}
	pascal := toPascalCase(rawName)
	slug := toKebabCase(pascal)
	pkg := filepath.Base(dir)

	content := fmt.Sprintf(`package %s

import (
	"context"

	"github.com/qalainau/asaka/asaka"
)

func %sPage() *asaka.Page {
	return &asaka.Page{
		Slug:        %q,
		Title:       %q,
		Description: "Custom admin page",
		Icon:        "settings",
		Group:       "System",
		FormSchema: asaka.Schema(
			asaka.Section("Settings",
				asaka.TextInput("site_name", "Site Name").MakeRequired().Node(),
				asaka.ToggleInput("maintenance_mode", "Maintenance Mode").Node(),
			).WithColumns(2),
		),
		LoadState: func(ctx context.Context) (map[string]any, error) {
			return map[string]any{
				"site_name":        "Asaka",
				"maintenance_mode": false,
			}, nil
		},
		OnSubmit: func(ctx context.Context, data map[string]any) (string, error) {
			return "Saved %s settings.", nil
		},
	}
}
`, pkg, pascal, slug, pascal, pascal)

	outPath := filepath.Join(dir, toSnakeCase(pascal)+"_page.go")
	if err := writeGeneratedFile(outPath, content, force); err != nil {
		return err
	}
	fmt.Printf("Created page %s\n", outPath)
	return nil
}

func runMakeWidget(args []string) error {
	fsFlags := flag.NewFlagSet("make:widget", flag.ContinueOnError)
	var kind, dir, chart string
	var force bool
	fsFlags.StringVar(&kind, "type", "stats", "widget type: stats, chart, or table")
	fsFlags.StringVar(&chart, "chart", asaka.ChartLine, "chart type: line, bar, area, pie, doughnut, scatter, bubble, radar, or polarArea")
	fsFlags.StringVar(&dir, "dir", "admin", "target package directory")
	fsFlags.BoolVar(&force, "force", false, "overwrite existing file")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fsFlags.NArg() < 1 {
		return fmt.Errorf("usage: asaka make:widget <Name> [--type=stats|chart|table] [--chart=line|bar|area|pie|doughnut|scatter|bubble|radar|polarArea] [--dir=admin]")
	}

	rawName := fsFlags.Arg(0)
	if err := validateGeneratorName(rawName); err != nil {
		return err
	}
	pascal := toPascalCase(rawName)
	id := toKebabCase(pascal)
	pkg := filepath.Base(dir)

	var body string
	switch kind {
	case "chart":
		if chart == "" || !asaka.IsChartType(chart) {
			return fmt.Errorf("unknown chart type %q (want line, bar, area, pie, doughnut, scatter, bubble, radar or polarArea)", chart)
		}
		sample := `{Label: "Volume", Data: []float64{12, 19, 15, 27, 34}}`
		if chart == asaka.ChartScatter || chart == asaka.ChartBubble {
			sample = `{Label: "Volume", Points: []asaka.ChartPoint{{X: 1, Y: 12, R: 4, Label: "Mon"}, {X: 2, Y: 19, R: 9, Label: "Tue"}}}`
		}
		body = fmt.Sprintf(`func %sWidget() asaka.Widget {
	return asaka.ChartWidget(%q, %q, %q, func(ctx context.Context, filters map[string]string) (asaka.ChartData, error) {
		return asaka.ChartData{
			Labels: []string{"Mon", "Tue", "Wed", "Thu", "Fri"},
			Datasets: []asaka.ChartDataset{
				%s,
			},
		}, nil
	})
}`, pascal, id, pascal, chart, sample)
	case "table":
		body = fmt.Sprintf(`func %sWidget() asaka.Widget {
	cols := []asaka.Column{
		asaka.TextColumn("name", "Name"),
		asaka.TextColumn("status", "Status"),
	}
	return asaka.TableWidget(%q, %q, cols, func(ctx context.Context, filters map[string]string) ([]map[string]any, error) {
		return []map[string]any{
			{"name": "Example Item", "status": "Active"},
		}, nil
	})
}`, pascal, id, pascal)
	default:
		body = fmt.Sprintf(`func %sWidget() asaka.Widget {
	return asaka.StatsWidget(%q, %q, func(ctx context.Context, filters map[string]string) ([]asaka.WidgetStat, error) {
		up := true
		return []asaka.WidgetStat{
			{Label: "Total", Value: "1,248", Trend: "+12.4%%", TrendUp: &up, Tone: "emerald", Sparkline: []float64{10, 14, 13, 19, 24}},
		}, nil
	})
}`, pascal, id, pascal)
	}

	content := fmt.Sprintf(`package %s

import (
	"context"

	"github.com/qalainau/asaka/asaka"
)

%s
`, pkg, body)

	outPath := filepath.Join(dir, toSnakeCase(pascal)+"_widget.go")
	if err := writeGeneratedFile(outPath, content, force); err != nil {
		return err
	}
	fmt.Printf("Created widget %s\n", outPath)
	return nil
}

func runMakeRelationManager(args []string) error {
	fsFlags := flag.NewFlagSet("make:relation-manager", flag.ContinueOnError)
	var fk, dir string
	var force bool
	fsFlags.StringVar(&fk, "fk", "", "foreign key column name")
	fsFlags.StringVar(&dir, "dir", "admin", "target package directory")
	fsFlags.BoolVar(&force, "force", false, "overwrite existing file")

	if err := fsFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fsFlags.NArg() < 2 {
		return fmt.Errorf("usage: asaka make:relation-manager <Resource> <Relation> [--fk=...] [--dir=admin]")
	}
	if err := validateGeneratorName(fsFlags.Arg(0)); err != nil {
		return err
	}
	if err := validateGeneratorName(fsFlags.Arg(1)); err != nil {
		return err
	}

	resName := toPascalCase(fsFlags.Arg(0))
	relName := toPascalCase(fsFlags.Arg(1))
	relSlug := toKebabCase(relName)
	relTable := toSnakeCase(pluralizeSimple(relName))
	if fk == "" {
		fk = toSnakeCase(resName) + "_id"
	}
	pkg := filepath.Base(dir)

	content := fmt.Sprintf(`package %s

import "github.com/qalainau/asaka/asaka"

func %s%sRelation() asaka.RelationTab {
	return asaka.RelationTab{
		Slug:       %q,
		Label:      %q,
		Type:       asaka.RelationHasMany,
		Table:      %q,
		ForeignKey: %q,
		CanCreate:  true,
		CanUpdate:  true,
		CanDelete:  true,
		Columns: []asaka.Column{
			asaka.TextColumn("name", "Name").MakeSearchable(),
		},
		Fields: []asaka.Field{
			asaka.TextInput("name", "Name").MakeRequired(),
		},
	}
}
`, pkg, resName, relName, relSlug, relName, relTable, fk)

	outPath := filepath.Join(dir, toSnakeCase(resName)+"_"+toSnakeCase(relName)+"_relation.go")
	if err := writeGeneratedFile(outPath, content, force); err != nil {
		return err
	}
	fmt.Printf("Created relation manager %s\n", outPath)
	return nil
}

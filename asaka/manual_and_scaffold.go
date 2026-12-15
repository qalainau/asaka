package asaka

import (
	"encoding/csv"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// GenerateManualMarkdown builds a client-ready operations manual in Markdown
// directly from the Panel's registered Resources, Form Fields, HelperTexts,
// ApprovalFlows, PeriodLocks, DocumentNumbering, Relations, and Custom Pages.
func (p *Panel) GenerateManualMarkdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s Operations Manual\n\n", p.Title)
	b.WriteString("## Overview\n\n")
	fmt.Fprintf(&b, "- Panel Prefix: `%s`\n", p.Prefix)
	fmt.Fprintf(&b, "- Resources: %d\n", len(p.Resources))
	fmt.Fprintf(&b, "- Custom / Settings Pages: %d\n\n", len(p.Pages))

	if len(p.Resources) > 0 {
		b.WriteString("## Resources\n\n")
		for _, res := range p.Resources {
			if res == nil {
				continue
			}
			label := res.Label
			if label == "" {
				label = res.Slug
			}
			fmt.Fprintf(&b, "### %s (`%s/%s`)\n\n", label, p.Prefix, res.Slug)
			if res.Group != "" {
				fmt.Fprintf(&b, "- Navigation Group: %s\n", res.Group)
			}
			if res.Numbering != nil {
				fmt.Fprintf(&b, "- Automatic Numbering: field `%s`, prefix `%s`, reset `%s`\n",
					res.Numbering.Field, res.Numbering.Prefix, res.Numbering.Reset)
			}
			if res.PeriodLock != nil {
				fmt.Fprintf(&b, "- Period Closing Lock: date field `%s`\n", res.PeriodLock.DateField)
			}
			if res.MagicLink != nil && res.MagicLink.Enabled {
				fmt.Fprintf(&b, "- External Magic Link: enabled (PDF: %v, actions: %s)\n",
					res.MagicLink.AllowPDF, strings.Join(res.MagicLink.AllowActions, ", "))
			}
			if res.Approval != nil && len(res.Approval.Steps) > 0 {
				b.WriteString("\n#### Approval Flow\n\n")
				for i, step := range res.Approval.Steps {
					fmt.Fprintf(&b, "%d. **%s** (`%s`)\n", i+1, step.Label, step.Key)
				}
			}
			fields := res.EffectiveFields()
			if len(fields) > 0 {
				b.WriteString("\n#### Form Fields\n\n")
				b.WriteString("| Field | Label | Type | Required | Notes |\n")
				b.WriteString("| --- | --- | --- | :---: | --- |\n")
				for _, f := range fields {
					req := "-"
					if f.Required {
						req = "Yes"
					}
					notes := strings.TrimSpace(f.HelperText)
					if f.Sensitive {
						if notes != "" {
							notes += " "
						}
						notes += "(PII masked in staging dumps)"
					}
					fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s | %s |\n", f.Name, f.Label, f.Type, req, notes)
				}
			}
			if len(res.Relations) > 0 {
				b.WriteString("\n#### Related Tabs\n\n")
				for _, rel := range res.Relations {
					fmt.Fprintf(&b, "- **%s** (`%s`, type: `%s`)\n", rel.Label, rel.Slug, rel.Type)
				}
			}
			b.WriteString("\n")
		}
	}

	if len(p.Pages) > 0 {
		b.WriteString("## Settings & Custom Pages\n\n")
		for _, pg := range p.Pages {
			if pg == nil {
				continue
			}
			fmt.Fprintf(&b, "- **%s** (`%s/pages/%s`)", pg.Title, p.Prefix, pg.Slug)
			if pg.Description != "" {
				fmt.Fprintf(&b, ": %s", pg.Description)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (p *Panel) handleManualMarkdown(r *web.Request) *web.Response {
	return web.Text(p.GenerateManualMarkdown()).
		WithHeader("Content-Type", "text/markdown; charset=utf-8").
		WithHeader("Content-Disposition", `attachment; filename="operations-manual.md"`)
}

// --- CSV / Spreadsheet -> Prototype Scaffold Generator ---

// CSVColumnSpec describes one inferred column from a client's CSV/Excel export.
type CSVColumnSpec struct {
	OriginalHeader string
	Name           string // snake_case DB column
	GoName         string // PascalCase struct field
	GoType         string // int64, float64, bool, string
	FieldKind      string // number, toggle, date, email, text
}

// CSVScaffold holds generated Go source files for a rapid client prototype.
type CSVScaffold struct {
	TableName   string
	StructName  string
	Columns     []CSVColumnSpec
	SampleCount int
	MigrationGo string
	ModelGo     string
	ResourceGo  string
	SeederGo    string
}

// ScaffoldFromCSV inspects a UTF-8 CSV (with optional BOM) and generates
// ready-to-compile Laravel Go Migration, Model, Asaka Resource, and Seeder code.
func ScaffoldFromCSV(tableName string, r io.Reader) (*CSVScaffold, error) {
	tableName = sanitizeSnakeIdent(tableName)
	if tableName == "" {
		return nil, fmt.Errorf("asaka scaffold: tableName is required")
	}
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("asaka scaffold: read csv: %w", err)
	}
	if len(rows) == 0 || len(rows[0]) == 0 {
		return nil, fmt.Errorf("asaka scaffold: csv has no header row")
	}

	headers := rows[0]
	headers[0] = strings.TrimPrefix(headers[0], "\uFEFF") // strip UTF-8 BOM
	samples := rows[1:]
	if len(samples) > 100 {
		samples = samples[:100]
	}

	used := map[string]int{}
	cols := make([]CSVColumnSpec, 0, len(headers))
	for idx, h := range headers {
		name := sanitizeSnakeIdent(h)
		if name == "" || name == "id" || name == "created_at" || name == "updated_at" {
			name = fmt.Sprintf("col_%d", idx+1)
		}
		if c := used[name]; c > 0 {
			used[name] = c + 1
			name = fmt.Sprintf("%s_%d", name, c+1)
		} else {
			used[name] = 1
		}
		var colSamples []string
		for _, row := range samples {
			if idx < len(row) {
				if v := strings.TrimSpace(row[idx]); v != "" {
					colSamples = append(colSamples, v)
				}
			}
		}
		goType, fieldKind := inferCSVColumnType(name, colSamples)
		cols = append(cols, CSVColumnSpec{
			OriginalHeader: strings.TrimSpace(h),
			Name:           name,
			GoName:         snakeToPascal(name),
			GoType:         goType,
			FieldKind:      fieldKind,
		})
	}

	structName := snakeToPascal(strings.TrimSuffix(tableName, "s"))
	if structName == "" {
		structName = snakeToPascal(tableName)
	}

	out := &CSVScaffold{
		TableName:   tableName,
		StructName:  structName,
		Columns:     cols,
		SampleCount: len(samples),
		MigrationGo: buildScaffoldMigration(tableName, cols),
		ModelGo:     buildScaffoldModel(tableName, structName, cols),
		ResourceGo:  buildScaffoldResource(tableName, structName, cols),
		SeederGo:    buildScaffoldSeeder(tableName, structName, cols, samples),
	}
	return out, nil
}

var nonIdentRe = regexp.MustCompile(`[^a-z0-9]+`)

func sanitizeSnakeIdent(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonIdentRe.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		s = "c_" + s
	}
	return s
}

func snakeToPascal(s string) string {
	parts := strings.Split(s, "_")
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return b.String()
}

func inferCSVColumnType(name string, samples []string) (goType, fieldKind string) {
	if len(samples) == 0 {
		return "string", "text"
	}
	allInt, allFloat, allBool, allDate, allEmail := true, true, true, true, true
	for _, s := range samples {
		cleanNum := strings.ReplaceAll(s, ",", "")
		if _, err := strconv.ParseInt(cleanNum, 10, 64); err != nil {
			allInt = false
		}
		if _, err := strconv.ParseFloat(cleanNum, 64); err != nil {
			allFloat = false
		}
		low := strings.ToLower(s)
		if low != "true" && low != "false" && low != "1" && low != "0" && low != "yes" && low != "no" {
			allBool = false
		}
		if _, ok := parseDateString(s); !ok {
			allDate = false
		}
		if !strings.Contains(s, "@") || !strings.Contains(s, ".") {
			allEmail = false
		}
	}
	switch {
	case allBool && (strings.HasPrefix(name, "is_") || strings.HasPrefix(name, "has_") || !allInt):
		return "bool", "toggle"
	case allInt:
		return "int64", "number"
	case allFloat:
		return "float64", "number"
	case allDate:
		return "string", "date"
	case allEmail:
		return "string", "email"
	default:
		return "string", "text"
	}
}

func buildScaffoldMigration(tableName string, cols []CSVColumnSpec) string {
	var b strings.Builder
	b.WriteString("package migrations\n\nimport (\n\t\"context\"\n\t\"go.laravel.com/db/schema\"\n)\n\n")
	fmt.Fprintf(&b, "func Create%sTable(ctx context.Context) error {\n", snakeToPascal(tableName))
	fmt.Fprintf(&b, "\treturn schema.Create(ctx, %q, func(t *schema.Blueprint) {\n", tableName)
	b.WriteString("\t\tt.ID()\n")
	for _, c := range cols {
		switch c.GoType {
		case "int64":
			fmt.Fprintf(&b, "\t\tt.BigInteger(%q).Default(0)\n", c.Name)
		case "float64":
			fmt.Fprintf(&b, "\t\tt.Float(%q).Default(0)\n", c.Name)
		case "bool":
			fmt.Fprintf(&b, "\t\tt.Boolean(%q).Default(false)\n", c.Name)
		default:
			fmt.Fprintf(&b, "\t\tt.String(%q).Default(\"\")\n", c.Name)
		}
	}
	b.WriteString("\t\tt.Timestamps()\n\t})\n}\n")
	return b.String()
}

func buildScaffoldModel(tableName, structName string, cols []CSVColumnSpec) string {
	var b strings.Builder
	b.WriteString("package models\n\nimport \"time\"\n\n")
	fmt.Fprintf(&b, "type %s struct {\n", structName)
	b.WriteString("\tID int64\n")
	for _, c := range cols {
		fmt.Fprintf(&b, "\t%s %s\n", c.GoName, c.GoType)
	}
	b.WriteString("\tCreatedAt time.Time\n\tUpdatedAt time.Time\n}\n\n")
	fmt.Fprintf(&b, "func (%s) TableName() string { return %q }\n", structName, tableName)
	return b.String()
}

func buildScaffoldResource(tableName, structName string, cols []CSVColumnSpec) string {
	var b strings.Builder
	b.WriteString("package admin\n\nimport (\n\t\"github.com/qalainau/asaka/asaka\"\n)\n\n")
	fmt.Fprintf(&b, "func %sResource() *asaka.Resource {\n", snakeToPascal(tableName))
	fmt.Fprintf(&b, "\treturn &asaka.Resource{\n\t\tSlug: %q,\n\t\tTable: %q,\n\t\tLabel: %q,\n\t\tSingularLabel: %q,\n",
		strings.ReplaceAll(tableName, "_", "-"), tableName, snakeToPascal(tableName), structName)
	b.WriteString("\t\tColumns: []asaka.Column{\n")
	for _, c := range cols {
		label := c.OriginalHeader
		if label == "" {
			label = c.GoName
		}
		switch c.FieldKind {
		case "toggle":
			fmt.Fprintf(&b, "\t\t\tasaka.BooleanColumn(%q, %q),\n", c.Name, label)
		case "date":
			fmt.Fprintf(&b, "\t\t\tasaka.DateColumn(%q, %q).MakeSortable(),\n", c.Name, label)
		default:
			fmt.Fprintf(&b, "\t\t\tasaka.TextColumn(%q, %q).MakeSortable().MakeSearchable(),\n", c.Name, label)
		}
	}
	b.WriteString("\t\t},\n\t\tFields: []asaka.Field{\n")
	for _, c := range cols {
		label := c.OriginalHeader
		if label == "" {
			label = c.GoName
		}
		switch c.FieldKind {
		case "number":
			fmt.Fprintf(&b, "\t\t\tasaka.NumberInput(%q, %q),\n", c.Name, label)
		case "toggle":
			fmt.Fprintf(&b, "\t\t\tasaka.ToggleInput(%q, %q),\n", c.Name, label)
		case "date":
			fmt.Fprintf(&b, "\t\t\tasaka.DateInput(%q, %q),\n", c.Name, label)
		case "email":
			fmt.Fprintf(&b, "\t\t\tasaka.EmailInput(%q, %q),\n", c.Name, label)
		default:
			fmt.Fprintf(&b, "\t\t\tasaka.TextInput(%q, %q),\n", c.Name, label)
		}
	}
	b.WriteString("\t\t},\n\t}\n}\n")
	return b.String()
}

func buildScaffoldSeeder(tableName, structName string, cols []CSVColumnSpec, samples [][]string) string {
	var b strings.Builder
	b.WriteString("package seeders\n\nimport (\n\t\"context\"\n\t\"go.laravel.com/model\"\n)\n\n")
	fmt.Fprintf(&b, "func Seed%s(ctx context.Context) error {\n", snakeToPascal(tableName))
	fmt.Fprintf(&b, "\trows := []models.%s{\n", structName)
	limit := min(len(samples), 20)
	for i := 0; i < limit; i++ {
		row := samples[i]
		b.WriteString("\t\t{")
		for idx, c := range cols {
			val := ""
			if idx < len(row) {
				val = strings.TrimSpace(row[idx])
			}
			if idx > 0 {
				b.WriteString(", ")
			}
			switch c.GoType {
			case "int64":
				n, _ := strconv.ParseInt(strings.ReplaceAll(val, ",", ""), 10, 64)
				fmt.Fprintf(&b, "%s: %d", c.GoName, n)
			case "float64":
				f, _ := strconv.ParseFloat(strings.ReplaceAll(val, ",", ""), 64)
				fmt.Fprintf(&b, "%s: %v", c.GoName, f)
			case "bool":
				low := strings.ToLower(val)
				bv := low == "true" || low == "1" || low == "yes"
				fmt.Fprintf(&b, "%s: %v", c.GoName, bv)
			default:
				fmt.Fprintf(&b, "%s: %q", c.GoName, val)
			}
		}
		b.WriteString("},\n")
	}
	b.WriteString("\t}\n\tfor i := range rows {\n\t\tif err := model.Create(ctx, &rows[i]); err != nil {\n\t\t\treturn err\n\t\t}\n\t}\n\treturn nil\n}\n")
	return b.String()
}

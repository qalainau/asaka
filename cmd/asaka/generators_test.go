package main

import (
	"context"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func TestGenerators(t *testing.T) {
	tmp := t.TempDir()

	if err := runMakeResource([]string{"--dir=" + tmp, "Invoice"}); err != nil {
		t.Fatalf("make:resource failed: %v", err)
	}
	resBytes, err := os.ReadFile(filepath.Join(tmp, "invoices_resource.go"))
	if err != nil {
		t.Fatalf("read generated resource: %v", err)
	}
	if !strings.Contains(string(resBytes), "func InvoicesResource() *asaka.Resource") {
		t.Fatalf("unexpected resource output: %s", string(resBytes))
	}

	if err := runMakePage([]string{"--dir=" + tmp, "GeneralSettings"}); err != nil {
		t.Fatalf("make:page failed: %v", err)
	}
	pageBytes, err := os.ReadFile(filepath.Join(tmp, "general_settings_page.go"))
	if err != nil {
		t.Fatalf("read generated page: %v", err)
	}
	if !strings.Contains(string(pageBytes), "func GeneralSettingsPage() *asaka.Page") {
		t.Fatalf("unexpected page output: %s", string(pageBytes))
	}

	if err := runMakeWidget([]string{"--dir=" + tmp, "--type=chart", "RevenueTrend"}); err != nil {
		t.Fatalf("make:widget failed: %v", err)
	}
	widBytes, err := os.ReadFile(filepath.Join(tmp, "revenue_trend_widget.go"))
	if err != nil {
		t.Fatalf("read generated widget: %v", err)
	}
	if !strings.Contains(string(widBytes), `asaka.ChartWidget("revenue-trend", "RevenueTrend", "line"`) {
		t.Fatalf("unexpected widget output: %s", string(widBytes))
	}

	if err := runMakeRelationManager([]string{"--dir=" + tmp, "Customer", "Order"}); err != nil {
		t.Fatalf("make:relation-manager failed: %v", err)
	}
	relBytes, err := os.ReadFile(filepath.Join(tmp, "customer_order_relation.go"))
	if err != nil {
		t.Fatalf("read generated relation: %v", err)
	}
	if !strings.Contains(string(relBytes), "func CustomerOrderRelation() asaka.RelationTab") {
		t.Fatalf("unexpected relation output: %s", string(relBytes))
	}
}

func TestRenderResourceFromDBSchema(t *testing.T) {
	cols := []dbColumnInfo{
		{Name: "id", DataType: "bigint", Nullable: false, HasDefault: true},
		{Name: "customer_id", DataType: "bigint", Nullable: false, HasDefault: false},
		{Name: "order_number", DataType: "character varying", Nullable: false, HasDefault: false},
		{Name: "contact_email", DataType: "character varying", Nullable: true, HasDefault: false},
		{Name: "total_amount", DataType: "numeric", Nullable: false, HasDefault: false},
		{Name: "quantity", DataType: "integer", Nullable: false, HasDefault: true},
		{Name: "is_priority", DataType: "boolean", Nullable: false, HasDefault: true},
		{Name: "due_date", DataType: "date", Nullable: true, HasDefault: false},
		{Name: "shipped_at", DataType: "timestamp with time zone", Nullable: true, HasDefault: false},
		{Name: "metadata", DataType: "jsonb", Nullable: true, HasDefault: false},
		{Name: "delivery_notes", DataType: "text", Nullable: true, HasDefault: false},
		{Name: "created_at", DataType: "timestamp with time zone", Nullable: false, HasDefault: true},
		{Name: "updated_at", DataType: "timestamp with time zone", Nullable: false, HasDefault: true},
		{Name: "deleted_at", DataType: "timestamp with time zone", Nullable: true, HasDefault: false},
	}

	fks := map[string]dbForeignKey{
		"customer_id": {
			Column:      "customer_id",
			RefTable:    "customers",
			RefColumn:   "id",
			RefLabelCol: "company_name",
		},
	}

	src := renderResourceFromDBSchema("admin", "Order", "Orders", "orders", "orders", cols, fks)

	// Verify valid Go syntax using go/parser.
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "orders_resource.go", src, parser.AllErrors); err != nil {
		t.Fatalf("generated code failed to parse: %v\n\n%s", err, src)
	}

	mustContain := []string{
		`package admin`,
		`func OrdersResource() *asaka.Resource`,
		`SoftDeletes:   true,`,
		`asaka.BelongsToColumn("customer_id", "Customer", "customers", "company_name").MakeSortable().MakeSearchable()`,
		`asaka.BelongsToSelect("customer_id", "Customer", "customers", "company_name").MakeSearchable().MakeRequired().Node()`,
		`asaka.TextColumn("order_number", "Order Number").MakeSortable().MakeSearchable()`,
		`asaka.TextInput("order_number", "Order Number").MakeRequired().Node()`,
		`asaka.TextColumn("contact_email", "Contact Email").MakeSortable().MakeSearchable()`,
		`asaka.EmailInput("contact_email", "Contact Email").Node()`,
		`asaka.MoneyColumn("total_amount", "Total Amount").MakeSortable().SummarizeSum()`,
		`asaka.NumberInput("total_amount", "Total Amount").MakeRequired().Node()`,
		`asaka.NumberRangeFilter("total_amount", "Total Amount")`,
		`asaka.TextColumn("quantity", "Quantity").MakeSortable()`,
		`asaka.NumberInput("quantity", "Quantity").Node()`,
		`asaka.BooleanColumn("is_priority", "Is Priority").MakeSortable()`,
		`asaka.ToggleInput("is_priority", "Is Priority").Node()`,
		`asaka.TernaryFilter("is_priority", "Is Priority", "Yes", "No")`,
		`asaka.DateColumn("due_date", "Due Date").MakeSortable()`,
		`asaka.DateInput("due_date", "Due Date").Node()`,
		`asaka.DateRangeFilter("due_date", "Due Date")`,
		`asaka.DateColumn("shipped_at", "Shipped At").MakeSortable()`,
		`asaka.DateTimeInput("shipped_at", "Shipped At").Node()`,
		`asaka.CodeEditorInput("metadata", "Metadata").Node()`,
		`asaka.CodeEntry("metadata", "Metadata").Node()`,
		`asaka.TextareaInput("delivery_notes", "Delivery Notes").Node()`,
		`asaka.QueryBuilderFilter("qb", "Query Builder"`,
	}

	for _, want := range mustContain {
		if !strings.Contains(src, want) {
			t.Errorf("generated source missing expected snippet %q\n\nFull output:\n%s", want, src)
		}
	}

	// Ensure system columns are excluded from FormSchema inputs.
	mustNotContain := []string{
		`Input("id"`,
		`Input("created_at"`,
		`Input("updated_at"`,
		`Input("deleted_at"`,
	}
	for _, forbidden := range mustNotContain {
		if strings.Contains(src, forbidden) {
			t.Errorf("generated source should not contain %q\n\nFull output:\n%s", forbidden, src)
		}
	}
}

func TestResolveDSN(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://env-host/db")

	if got := resolveDSN("postgres://flag-host/db"); got != "postgres://flag-host/db" {
		t.Fatalf("flag DSN should take precedence, got %q", got)
	}
	if got := resolveDSN(""); got != "postgres://env-host/db" {
		t.Fatalf("env DSN should be used when flag is empty, got %q", got)
	}

	// Test .env fallback when flag and env are empty.
	t.Setenv("DATABASE_URL", "")
	tmp := t.TempDir()
	envPath := filepath.Join(tmp, ".env")
	if err := os.WriteFile(envPath, []byte("# comment\nDATABASE_URL=\"postgres://dotenv-host/db\"\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if got := readEnvKey(envPath, "DATABASE_URL"); got != "postgres://dotenv-host/db" {
		t.Fatalf("expected dotenv DSN, got %q", got)
	}
}

func TestMakeWidgetChartFlag(t *testing.T) {
	for _, kind := range []string{"line", "bar", "area", "pie", "doughnut", "scatter", "bubble", "radar", "polarArea"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "admin")
			if err := runMakeWidget([]string{"--dir=" + dir, "--type=chart", "--chart=" + kind, "Chart"}); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(dir, "chart_widget.go"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), `asaka.ChartWidget("chart", "Chart", "`+kind+`"`) {
				t.Fatal(string(b))
			}
			if (kind == "scatter" || kind == "bubble") && !strings.Contains(string(b), "Points: []asaka.ChartPoint") {
				t.Fatal(string(b))
			}
			if _, err := parser.ParseFile(token.NewFileSet(), "chart_widget.go", b, parser.AllErrors); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := runMakeWidget([]string{"--dir=" + t.TempDir(), "--type=chart", "--chart=invalid", "Broken"}); err == nil || !strings.Contains(err.Error(), `unknown chart type "invalid"`) {
		t.Fatal(err)
	}
}

func TestMakeWidgetChartUsage(t *testing.T) {
	if err := runMakeWidget(nil); err == nil || !strings.Contains(err.Error(), "[--chart=line|bar|area|pie|doughnut|scatter|bubble|radar|polarArea]") {
		t.Fatal(err)
	}
}

func TestMakeResourceFromGoModelAndAutoDetect(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("go.mod", []byte("module example.com/shop\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("models", 0o755); err != nil {
		t.Fatal(err)
	}
	modelsSrc := `package models

import (
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

type Customer struct {
	ID          int64  ` + "`json:\"id\"`" + `
	CompanyName string ` + "`json:\"company_name\"`" + `
}

type Order struct {
	model.Model
	ID          int64            ` + "`json:\"id\"`" + `
	CustomerID  int64            ` + "`json:\"customer_id\"`" + `
	OrderNumber string           ` + "`json:\"order_number\"`" + `
	Status      string           ` + "`json:\"status\" db:\",default\"`" + `
	TotalAmount int64            ` + "`json:\"total_amount\"`" + `
	IsPaid      bool             ` + "`json:\"is_paid\" db:\",default\"`" + `
	DueDate     *date.Date       ` + "`json:\"due_date\"`" + `
	Payload     db.JSON[[]int64] ` + "`json:\"payload\" db:\",default\"`" + `
	InternalPin string           ` + "`db:\"-\"`" + `
	SecretHash  string           ` + "`json:\"-\"`" + `
	CreatedAt   time.Time        ` + "`json:\"created_at\"`" + `
	UpdatedAt   time.Time        ` + "`json:\"updated_at\"`" + `
	DeletedAt   *time.Time       ` + "`json:\"deleted_at\"`" + `
}
`
	if err := os.WriteFile(filepath.Join("models", "order.go"), []byte(modelsSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// Auto-detects models/order.go even without --from-model!
	if err := runMakeResource([]string{"Order"}); err != nil {
		t.Fatalf("make:resource Order failed: %v", err)
	}
	b, err := os.ReadFile(filepath.Join("admin", "orders_resource.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if _, err := parser.ParseFile(token.NewFileSet(), "orders_resource.go", b, parser.AllErrors); err != nil {
		t.Fatalf("parse generated resource: %v\n%s", err, src)
	}

	for _, want := range []string{
		`"example.com/shop/models"`,
		`Model:         asaka.Model[models.Order](),`,
		`SoftDeletes:   true,`,
		`asaka.BelongsToColumn("customer_id", "Customer", "customers", "company_name")`,
		`asaka.BelongsToSelect("customer_id", "Customer", "customers", "company_name").MakeSearchable().MakeRequired().Node()`,
		`asaka.TextInput("order_number", "Order Number").MakeRequired().Node()`,
		`asaka.TextInput("status", "Status").Node()`, // db:",default" -> not required
		`asaka.MoneyColumn("total_amount", "Total Amount")`,
		`asaka.DateInput("due_date", "Due Date").Node()`, // pointer -> nullable -> not required
		`asaka.CodeEditorInput("payload", "Payload").Node()`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated resource missing %q:\n%s", want, src)
		}
	}
	for _, forbidden := range []string{"\n\t\tTable:", `internal_pin`, `secret_hash`} {
		if strings.Contains(src, forbidden) {
			t.Errorf("generated resource should omit %q:\n%s", forbidden, src)
		}
	}
}

func TestMakeResourceFromSQLiteDB(t *testing.T) {
	t.Chdir(t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "test.sqlite")
	dsn := "sqlite:" + dbPath

	sqlDB, _, err := sqlite.Driver.Open(db.Config{URL: dsn})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, ddl := range []string{
		`CREATE TABLE customers (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL)`,
		`CREATE TABLE invoices (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			customer_id INTEGER NOT NULL REFERENCES customers(id),
			invoice_code TEXT NOT NULL,
			total_cents INTEGER NOT NULL DEFAULT 0,
			is_sent BOOLEAN NOT NULL DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
	} {
		if _, err := sqlDB.ExecContext(ctx, ddl); err != nil {
			sqlDB.Close()
			t.Fatal(err)
		}
	}
	sqlDB.Close()

	if err := runMakeResource([]string{"Invoice", "--from-db", "--dsn=" + dsn}); err != nil {
		t.Fatalf("make:resource --from-db sqlite failed: %v", err)
	}
	b, err := os.ReadFile(filepath.Join("admin", "invoices_resource.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if _, err := parser.ParseFile(token.NewFileSet(), "invoices_resource.go", b, parser.AllErrors); err != nil {
		t.Fatalf("parse generated sqlite resource: %v\n%s", err, src)
	}
	for _, want := range []string{
		`asaka.BelongsToColumn("customer_id", "Customer", "customers", "name")`,
		`asaka.TextInput("invoice_code", "Invoice Code").MakeRequired().Node()`,
		`asaka.MoneyColumn("total_cents", "Total Cents")`,
		`asaka.BooleanColumn("is_sent", "Is Sent")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("sqlite --from-db missing %q:\n%s", want, src)
		}
	}
}

package asaka

import (
	"bytes"
	"encoding/csv"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/routing"
)

func TestValidateExportFilename(t *testing.T) {
	valid := []string{
		"orders-20261203-132136-a1b2c3d4.csv",
		"export.csv",
		"USERS_2026.CSV",
	}
	for _, name := range valid {
		got, ok := validateExportFilename(name)
		if !ok || got != name {
			t.Errorf("validateExportFilename(%q) = (%q, %v), want (%q, true)", name, got, ok, name)
		}
	}

	invalid := []string{
		"",
		"   ",
		".csv",
		"orders.txt",
		"orders.csv.exe",
		"../orders.csv",
		"../../etc/passwd.csv",
		"sub/orders.csv",
		`sub\orders.csv`,
		"a..b.csv",
		"orders\x00.csv",
	}
	for _, name := range invalid {
		if got, ok := validateExportFilename(name); ok {
			t.Errorf("validateExportFilename(%q) unexpectedly accepted as %q", name, got)
		}
	}
}

func TestGenerateExportFilename(t *testing.T) {
	fixed := time.Date(2026, 12, 3, 13, 21, 36, 0, time.UTC)
	got := generateExportFilename("Sales Orders!!", fixed)
	re := regexp.MustCompile(`^salesorders-20261203-132136-[0-9a-f]{32}\.csv$`)
	if !re.MatchString(got) {
		t.Fatalf("generateExportFilename() = %q, want match %s", got, re.String())
	}
	if _, ok := validateExportFilename(got); !ok {
		t.Fatalf("generated filename %q failed validation", got)
	}
}

func TestAsyncExportRouteMounting(t *testing.T) {
	panel := New("Admin", "/admin").Register(
		&Resource{
			Slug:  "orders",
			Label: "Orders",
			Table: "orders",
		},
		&Resource{
			Slug:  "customers",
			Label: "Customers",
			Table: "customers",
		},
	)

	router := routing.New()
	panel.WithoutAuth().Mount(router)

	// Calling Handler() compiles all routes into Go's ServeMux and reports any conflict.
	h, err := router.Handler()
	if err != nil {
		t.Fatalf("router.Handler() returned error: %v", err)
	}
	if h == nil {
		t.Fatal("expected non-nil http.Handler from router.Handler()")
	}

	var foundServe, foundOrdersAsync, foundCustomersAsync bool
	for _, rt := range router.Routes() {
		for _, m := range rt.Methods {
			switch m + " " + rt.URI {
			case "GET /admin/exports/{filename}":
				foundServe = true
			case "POST /admin/orders/export-async":
				foundOrdersAsync = true
			case "POST /admin/customers/export-async":
				foundCustomersAsync = true
			}
		}
	}
	if !foundServe {
		t.Error("expected GET /admin/exports/{filename} route to be mounted")
	}
	if !foundOrdersAsync {
		t.Error("expected POST /admin/orders/export-async route to be mounted")
	}
	if !foundCustomersAsync {
		t.Error("expected POST /admin/customers/export-async route to be mounted")
	}
}

func TestWriteCSVExportFileWithNeutralization(t *testing.T) {
	res := &Resource{
		Slug:  "orders",
		Label: "Orders",
		Table: "orders",
		Columns: []Column{
			{Name: "code", Label: "=Code"},
			{Name: "customer_id", Label: "Customer", RelationTable: "customers", RelationLabelCol: "name"},
			{Name: "note", Label: "Note"},
			{Name: "created_at", Label: "Created At"},
		},
	}

	destPath := filepath.Join(t.TempDir(), "nested", "orders-20261203-132136-deadbeef.csv")
	sampleRows := []map[string]any{
		{
			"id":                 int64(1),
			"code":               "=CMD|' /C calc'!A0",
			"customer_id__label": "+Acme Corp",
			"note":               []byte("-2+3"),
			"created_at":         time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
		},
		{
			"id":                 int64(2),
			"code":               "ORD-002",
			"customer_id__label": "@SUM(A1:A2)",
			"note":               nil,
			"created_at":         time.Date(2026, 12, 3, 14, 30, 5, 0, time.UTC),
		},
	}

	count, err := writeCSVExportFile(destPath, res, func(emit func(row map[string]any) error) error {
		for _, row := range sampleRows {
			if err := emit(row); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("writeCSVExportFile failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected rowCount=2, got %d", count)
	}

	raw, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	bom := []byte("\xEF\xBB\xBF")
	if !bytes.HasPrefix(raw, bom) {
		t.Fatal("expected CSV file to start with UTF-8 BOM")
	}

	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, bom))).ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll failed: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("expected 3 CSV rows (header + 2 data), got %d", len(records))
	}

	wantHeader := []string{"ID", "'=Code", "Customer", "Note", "Created At"}
	for i, w := range wantHeader {
		if records[0][i] != w {
			t.Errorf("header[%d] = %q, want %q", i, records[0][i], w)
		}
	}

	wantRow1 := []string{"1", "'=CMD|' /C calc'!A0", "'+Acme Corp", "'-2+3", "2026-12-03"}
	for i, w := range wantRow1 {
		if records[1][i] != w {
			t.Errorf("row1[%d] = %q, want %q", i, records[1][i], w)
		}
	}

	wantRow2 := []string{"2", "ORD-002", "'@SUM(A1:A2)", "", "2026-12-03 14:30:05"}
	for i, w := range wantRow2 {
		if records[2][i] != w {
			t.Errorf("row2[%d] = %q, want %q", i, records[2][i], w)
		}
	}
}

func TestBuildAsyncExportQuery(t *testing.T) {
	res := &Resource{
		Slug:  "orders",
		Label: "Orders",
		Table: "orders",
		Columns: []Column{
			{Name: "code", Label: "Code", Searchable: true},
			{Name: "customer_id", Label: "Customer", RelationTable: "customers", RelationLabelCol: "name", Searchable: true},
		},
		Filters: []Filter{
			{Name: "status", Type: "select"},
		},
	}

	sqlStr, args := buildAsyncExportQuery(res, asyncExportJob{
		res:       res,
		query:     url.Values{"filter_status": {"paid"}},
		search:    "acme",
		tenantCol: "tenant_id",
		tenantVal: "tenant-42",
		hasTenant: true,
	})

	if !strings.Contains(sqlStr, `base."tenant_id" = $1`) {
		t.Errorf("expected tenant filter in SQL, got: %s", sqlStr)
	}
	if !strings.Contains(sqlStr, `LIMIT 100000`) {
		t.Errorf("expected LIMIT 100000 in SQL, got: %s", sqlStr)
	}
	if !strings.Contains(sqlStr, `LEFT JOIN "customers"`) {
		t.Errorf("expected relation LEFT JOIN in SQL, got: %s", sqlStr)
	}
	if len(args) != 3 {
		t.Fatalf("expected 3 args (tenant, filter, search), got %d: %#v", len(args), args)
	}
	if args[0] != "tenant-42" || args[1] != "paid" || args[2] != "%acme%" {
		t.Errorf("unexpected args: %#v", args)
	}
}

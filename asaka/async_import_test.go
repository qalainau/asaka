package asaka

import (
	"bytes"
	"encoding/csv"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestParseMappedCSVExplicitMappingAndBOM(t *testing.T) {
	res := &Resource{
		Slug:  "customers",
		Label: "Customers",
		Table: "customers",
		Fields: []Field{
			TextInput("name", "Customer Name").MakeRequired(),
			TextInput("email", "Email Address"),
			TextInput("status", "Status").WithDefault("active"),
		},
	}

	csvData := "\xEF\xBB\xBFFull Name,Contact Email,Ignore Me,State\n" +
		"Alice,alice@example.com,secret-1,vip\n" +
		"   ,   ,   ,   \n" +
		"Bob,bob@example.com,secret-2,\n"

	mapping := map[string]string{
		"Full Name":     "name",
		"Contact Email": "email",
		"Ignore Me":     "",
		"State":         "status",
	}

	rows, err := parseMappedCSV(res, strings.NewReader(csvData), mapping, 100)
	if err != nil {
		t.Fatalf("parseMappedCSV failed: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}

	if rows[0].Line != 2 {
		t.Errorf("row[0].Line = %d, want 2", rows[0].Line)
	}
	if rows[0].Payload["name"] != "Alice" || rows[0].Payload["email"] != "alice@example.com" || rows[0].Payload["status"] != "vip" {
		t.Errorf("unexpected row[0].Payload: %#v", rows[0].Payload)
	}
	if _, hasIgnored := rows[0].Payload["Ignore Me"]; hasIgnored {
		t.Errorf("skipped column should not appear in payload: %#v", rows[0].Payload)
	}

	// Blank line at line 3 is skipped, so Bob is on line 4 and gets default status "active".
	if rows[1].Line != 4 {
		t.Errorf("row[1].Line = %d, want 4", rows[1].Line)
	}
	if rows[1].Payload["name"] != "Bob" || rows[1].Payload["email"] != "bob@example.com" || rows[1].Payload["status"] != "active" {
		t.Errorf("unexpected row[1].Payload: %#v", rows[1].Payload)
	}
}

func TestParseMappedCSVFallbackAutoMatchAndMaxRows(t *testing.T) {
	res := &Resource{
		Slug:  "customers",
		Label: "Customers",
		Table: "customers",
		Fields: []Field{
			TextInput("name", "Customer Name").MakeRequired(),
			TextInput("email", "Email Address"),
		},
	}

	csvData := "customer name,EMAIL,Unmatched\n" +
		"Jane,jane@example.com,foo\n" +
		"John,john@example.com,bar\n" +
		"Extra,extra@example.com,baz\n"

	rows, err := parseMappedCSV(res, strings.NewReader(csvData), nil, 2)
	if err != nil {
		t.Fatalf("parseMappedCSV fallback failed: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected maxRows=2 to cap at 2 rows, got %d", len(rows))
	}
	if rows[0].Payload["name"] != "Jane" || rows[0].Payload["email"] != "jane@example.com" {
		t.Errorf("unexpected row[0].Payload: %#v", rows[0].Payload)
	}
	if rows[1].Payload["name"] != "John" || rows[1].Payload["email"] != "john@example.com" {
		t.Errorf("unexpected row[1].Payload: %#v", rows[1].Payload)
	}
}

func TestWriteImportErrorsCSVWithNeutralization(t *testing.T) {
	fixed := time.Date(2026, 12, 3, 13, 45, 0, 0, time.UTC)
	filename := generateImportErrorFilename("Sales Orders", fixed)
	re := regexp.MustCompile(`^salesorders-import-errors-20261203-134500-[0-9a-f]{32}\.csv$`)
	if !re.MatchString(filename) {
		t.Fatalf("generateImportErrorFilename() = %q, want match %s", filename, re.String())
	}
	if _, ok := validateExportFilename(filename); !ok {
		t.Fatalf("generated error filename %q failed validateExportFilename", filename)
	}

	destPath := filepath.Join(t.TempDir(), "nested", filename)
	headers := []string{"=Code", "Name", "Note"}
	failed := []failedImportRow{
		{
			Line:  2,
			Error: "=validation error",
			Raw:   []string{"=CMD|' /C calc'!A0", "+Acme", "-2+3"},
		},
		{
			Line:  5,
			Error: "email: must be unique",
			Raw:   []string{"ORD-5", "@SUM(A1:A2)"},
		},
	}

	if err := writeImportErrorsCSV(destPath, headers, failed); err != nil {
		t.Fatalf("writeImportErrorsCSV failed: %v", err)
	}

	raw, err := os.ReadFile(destPath)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	bom := []byte("\xEF\xBB\xBF")
	if !bytes.HasPrefix(raw, bom) {
		t.Fatal("expected error CSV to start with UTF-8 BOM")
	}

	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, bom))).ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll failed: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("expected 3 CSV rows (header + 2 failed), got %d", len(records))
	}

	wantHeader := []string{"Line", "Error", "'=Code", "Name", "Note"}
	for i, w := range wantHeader {
		if records[0][i] != w {
			t.Errorf("header[%d] = %q, want %q", i, records[0][i], w)
		}
	}

	wantRow1 := []string{"2", "'=validation error", "'=CMD|' /C calc'!A0", "'+Acme", "'-2+3"}
	for i, w := range wantRow1 {
		if records[1][i] != w {
			t.Errorf("row1[%d] = %q, want %q", i, records[1][i], w)
		}
	}

	wantRow2 := []string{"5", "email: must be unique", "ORD-5", "'@SUM(A1:A2)", ""}
	for i, w := range wantRow2 {
		if records[2][i] != w {
			t.Errorf("row2[%d] = %q, want %q", i, records[2][i], w)
		}
	}
}

func TestPanelWithRBACDialectAndMountRoutes(t *testing.T) {
	ordersRes := &Resource{
		Slug:  "orders",
		Label: "Orders",
		Table: "orders",
	}
	customersRes := &Resource{
		Slug:  "customers",
		Label: "Customers",
		Table: "customers",
	}

	panel := New("Admin", "/admin").
		WithDialect(Dialect("sqlite3")).
		Register(ordersRes).
		WithRBAC(RBACConfig{
			RegisterRolesResource: true,
			ResolveUserID:         func(_ *web.Request) string { return "" },
		}).
		Register(customersRes)

	if panel.Dialect != DialectSQLite {
		t.Fatalf("panel.Dialect = %q, want %q", panel.Dialect, DialectSQLite)
	}
	if panel.RBAC == nil || !panel.RBAC.Enabled {
		t.Fatal("expected panel.RBAC to be enabled")
	}
	if panel.RBAC.SuperAdminRole != "super_admin" {
		t.Fatalf("panel.RBAC.SuperAdminRole = %q, want %q", panel.RBAC.SuperAdminRole, "super_admin")
	}

	// Both resources registered before and after WithRBAC should have RBAC policy wrapped.
	if ordersRes.Policy.CanView == nil || ordersRes.Policy.CanCreate == nil {
		t.Error("expected RBAC policy to be applied to resource registered before WithRBAC")
	}
	if customersRes.Policy.CanView == nil || customersRes.Policy.CanCreate == nil {
		t.Error("expected RBAC policy to be applied to resource registered after WithRBAC")
	}

	// Unauthenticated / empty user ID should be denied by RBAC policy.
	req := &web.Request{Request: httptest.NewRequest("GET", "/admin/orders", nil)}
	if ordersRes.Policy.AllowsView(req) {
		t.Error("expected RBAC policy to deny view when ResolveUserID returns empty string")
	}
	if customersRes.Policy.AllowsCreate(req) {
		t.Error("expected RBAC policy to deny create when ResolveUserID returns empty string")
	}

	router := routing.New()
	panel.WithoutAuth().Mount(router)

	h, err := router.Handler()
	if err != nil {
		t.Fatalf("router.Handler() returned conflict/error: %v", err)
	}
	if h == nil {
		t.Fatal("expected non-nil http.Handler from router.Handler()")
	}

	var foundStream, foundOrdersImport, foundCustomersImport, foundRolesIndex, foundRolesImport bool
	for _, rt := range router.Routes() {
		for _, m := range rt.Methods {
			switch m + " " + rt.URI {
			case "GET /admin/notifications/stream":
				foundStream = true
			case "POST /admin/orders/import-async":
				foundOrdersImport = true
			case "POST /admin/customers/import-async":
				foundCustomersImport = true
			case "GET /admin/roles":
				foundRolesIndex = true
			case "POST /admin/roles/import-async":
				foundRolesImport = true
			}
		}
	}

	if !foundStream {
		t.Error("expected GET /admin/notifications/stream route to be mounted")
	}
	if !foundOrdersImport {
		t.Error("expected POST /admin/orders/import-async route to be mounted")
	}
	if !foundCustomersImport {
		t.Error("expected POST /admin/customers/import-async route to be mounted")
	}
	if !foundRolesIndex {
		t.Error("expected GET /admin/roles route to be mounted when RegisterRolesResource is true")
	}
	if !foundRolesImport {
		t.Error("expected POST /admin/roles/import-async route to be mounted")
	}
}

package feature_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/qalainau/asaka/admin"
	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/tests"
)

func cleanupExportArtifact(t testing.TB, filename string) {
	t.Helper()
	t.Cleanup(func() {
		if filename != "" {
			_ = os.Remove(filepath.Join("storage", "app", "private", "asaka-exports", filename))
		}
		// Remove empty storage directories created under tests/feature during test runs.
		_ = os.Remove(filepath.Join("storage", "app", "private", "asaka-exports"))
		_ = os.Remove(filepath.Join("storage", "app", "private"))
		_ = os.Remove(filepath.Join("storage", "app"))
		_ = os.Remove("storage")
	})
}

type notificationsResponse struct {
	Notifications []asaka.Notification `json:"notifications"`
	UnreadCount   int                  `json:"unread_count"`
}

func TestSyncCSVExportOrders(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "Export Corp", "Emi", "emi@export.test", "vip", 90000)
	seedOrder(t, ctx, "ORD-EXP-001", custID, "Laser Cutter L1", "shipped", 12500, "2026-11-10")
	seedOrder(t, ctx, "ORD-EXP-002", custID, "Hydraulic Press H2", "pending", 8400, "2026-11-20")

	resp := client.Get("/admin/orders/export.csv").
		AssertOK().
		AssertHeaderContains("Content-Type", "text/csv").
		AssertHeaderContains("Content-Disposition", "orders.csv")

	body := strings.TrimPrefix(resp.Body, "\xEF\xBB\xBF")
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse exported CSV: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("expected header + 2 rows, got %d rows: %+v", len(records), records)
	}
	wantHeaders := []string{"ID", "Order #", "Customer", "Line Item", "Status", "Amount", "Due Date"}
	for i, h := range wantHeaders {
		if records[0][i] != h {
			t.Fatalf("header[%d] = %q, want %q", i, records[0][i], h)
		}
	}
	if !strings.Contains(body, "ORD-EXP-001") || !strings.Contains(body, "Export Corp") || !strings.Contains(body, "ORD-EXP-002") {
		t.Fatalf("exported CSV missing expected rows:\n%s", body)
	}

	// Filtered sync export
	filtered := client.Get("/admin/orders/export.csv?filter_status=shipped").
		AssertOK().
		AssertHeaderContains("Content-Type", "text/csv")
	filteredBody := strings.TrimPrefix(filtered.Body, "\xEF\xBB\xBF")
	if !strings.Contains(filteredBody, "ORD-EXP-001") || strings.Contains(filteredBody, "ORD-EXP-002") {
		t.Fatalf("filtered CSV unexpected contents:\n%s", filteredBody)
	}
}

func TestAsyncCSVExportDownloadAndNotification(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "Async Export LLC", "Ken", "ken@asyncexport.test", "standard", 15000)
	seedOrder(t, ctx, "ORD-AEXP-001", custID, "Pneumatic Valve V9", "completed", 3300, "2026-10-15")

	res := client.PostJSON("/admin/orders/export-async", map[string]any{}).
		AssertAccepted().
		AssertJSONPath("ok", true)

	var queued struct {
		OK       bool   `json:"ok"`
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal([]byte(res.Body), &queued); err != nil {
		t.Fatalf("decode export-async response: %v", err)
	}
	if queued.Filename == "" || !strings.HasSuffix(queued.Filename, ".csv") {
		t.Fatalf("expected .csv filename, got %q", queued.Filename)
	}
	cleanupExportArtifact(t, queued.Filename)

	// Poll notifications endpoint until the async export goroutine completes and writes the DB notification.
	deadline := time.Now().Add(5 * time.Second)
	var readyNotif *asaka.Notification
	for time.Now().Before(deadline) {
		nRes := client.Get("/admin/notifications").AssertOK()
		var payload notificationsResponse
		if err := json.Unmarshal([]byte(nRes.Body), &payload); err == nil {
			for i := range payload.Notifications {
				if payload.Notifications[i].Title == "Orders Export Ready" {
					n := payload.Notifications[i]
					readyNotif = &n
					break
				}
			}
		}
		if readyNotif != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if readyNotif == nil {
		t.Fatal("timed out waiting for Orders Export Ready notification in DB")
	}

	wantDownloadURL := "/admin/exports/" + queued.Filename
	if len(readyNotif.Actions) == 0 || readyNotif.Actions[0].URL != wantDownloadURL {
		t.Fatalf("expected notification action URL %q, got %+v", wantDownloadURL, readyNotif.Actions)
	}

	// Verify DB entry exists in asaka_notifications
	var notifCount int
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM "asaka_notifications" WHERE "title" = $1`, "Orders Export Ready").Scan(&notifCount); err != nil {
		t.Fatalf("query asaka_notifications: %v", err)
	}
	if notifCount < 1 {
		t.Fatalf("expected at least 1 notification row in DB, got %d", notifCount)
	}

	// Download the generated CSV and verify contents
	dl := client.Get(wantDownloadURL).
		AssertOK().
		AssertHeaderContains("Content-Type", "text/csv").
		AssertHeaderContains("Content-Disposition", queued.Filename)

	dlBody := strings.TrimPrefix(dl.Body, "\xEF\xBB\xBF")
	if !strings.Contains(dlBody, "ORD-AEXP-001") || !strings.Contains(dlBody, "Async Export LLC") {
		t.Fatalf("downloaded async CSV missing expected data:\n%s", dlBody)
	}
}

func TestAsyncCSVImportWithMappingAndErrorRowReport(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "Import Industries", "Mika", "mika@import.test", "vip", 40000)

	csvContent := fmt.Sprintf(
		"Order Code,Cust,Desc,State,Total,Due\n"+
			"ORD-IMP-001,%d,Valid Widget Alpha,pending,1200,2026-12-10\n"+
			",%d,Missing Order Number Row,pending,500,2026-12-11\n"+
			"ORD-IMP-002,%d,Valid Widget Beta,shipped,2400,2026-12-12\n",
		custID, custID, custID,
	)

	client.PostJSON("/admin/orders/import-async", map[string]any{
		"csv": csvContent,
		"mapping": map[string]string{
			"Order Code": "order_number",
			"Cust":       "customer_id",
			"Desc":       "item_summary",
			"State":      "status",
			"Total":      "amount",
			"Due":        "due_date",
		},
	}).AssertAccepted().AssertJSONPath("ok", true)

	// Poll until the async import completes and records the summary notification.
	deadline := time.Now().Add(5 * time.Second)
	var importNotif *asaka.Notification
	for time.Now().Before(deadline) {
		nRes := client.Get("/admin/notifications").AssertOK()
		var payload notificationsResponse
		if err := json.Unmarshal([]byte(nRes.Body), &payload); err == nil {
			for i := range payload.Notifications {
				if payload.Notifications[i].Title == "Orders Import Complete" {
					n := payload.Notifications[i]
					importNotif = &n
					break
				}
			}
		}
		if importNotif != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if importNotif == nil {
		t.Fatal("timed out waiting for Orders Import Complete notification")
	}

	if !strings.Contains(importNotif.Body, "Imported 2 row(s), 1 failed.") {
		t.Fatalf("unexpected import notification body: %q", importNotif.Body)
	}
	if len(importNotif.Actions) == 0 || !strings.HasPrefix(importNotif.Actions[0].URL, "/admin/exports/") {
		t.Fatalf("expected error CSV download action, got %+v", importNotif.Actions)
	}

	errURL := importNotif.Actions[0].URL
	errFilename := strings.TrimPrefix(errURL, "/admin/exports/")
	cleanupExportArtifact(t, errFilename)

	// Verify both valid rows were inserted into PostgreSQL
	client.AssertDatabaseHas("orders", db.Values{"order_number": "ORD-IMP-001", "amount": 1200})
	client.AssertDatabaseHas("orders", db.Values{"order_number": "ORD-IMP-002", "amount": 2400})

	// Download the error-row CSV and verify it captures the invalid row
	errCSV := client.Get(errURL).
		AssertOK().
		AssertHeaderContains("Content-Type", "text/csv")

	errBody := strings.TrimPrefix(errCSV.Body, "\xEF\xBB\xBF")
	if !strings.Contains(errBody, "Line,Error") || !strings.Contains(errBody, "Missing Order Number Row") {
		t.Fatalf("unexpected error CSV contents:\n%s", errBody)
	}
}

func TestNotificationsSSEStreamHeadersAndHandshake(t *testing.T) {
	client := tests.New(t)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/admin/notifications/stream", nil)
	if err != nil {
		t.Fatalf("build SSE request: %v", err)
	}

	resp := client.Do(req).
		AssertOK().
		AssertHeader("Content-Type", "text/event-stream").
		AssertHeader("X-Accel-Buffering", "no").
		AssertHeader("Cache-Control", "no-cache")

	if !strings.Contains(resp.Body, ": connected\n\n") {
		t.Fatalf("expected SSE connected comment in body, got %q", resp.Body)
	}
}

func TestGlobalSearchAndDoctorAgainstPostgreSQL(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "Zephyr Quantum Labs", "Sora", "sora@zephyr-quantum.test", "vip", 75000)
	seedOrder(t, ctx, "ORD-ZQL-900", custID, "Quantum Cryostat Unit", "processing", 19500, "2026-12-30")

	// 1. Global search matches both customers and orders
	searchResp := client.Get("/admin/search?q=Zephyr+Quantum").
		AssertOK().
		AssertJSONPath("query", "Zephyr Quantum")

	var searchPayload struct {
		Query  string              `json:"query"`
		Groups []asaka.SearchGroup `json:"groups"`
	}
	if err := json.Unmarshal([]byte(searchResp.Body), &searchPayload); err != nil {
		t.Fatalf("decode global search response: %v", err)
	}

	foundOrders, foundCustomers := false, false
	for _, g := range searchPayload.Groups {
		if g.Slug == "orders" && len(g.Items) > 0 {
			foundOrders = true
		}
		if g.Slug == "customers" && len(g.Items) > 0 {
			foundCustomers = true
		}
	}
	if !foundOrders || !foundCustomers {
		t.Fatalf("expected matches in both orders and customers, got groups: %+v", searchPayload.Groups)
	}

	// 2. asaka.Doctor verifies the real admin panel against live PostgreSQL schema
	issues, err := admin.NewPanel().Doctor(ctx)
	if err != nil {
		t.Fatalf("Doctor() error: %v", err)
	}
	if len(issues) != 0 {
		t.Fatalf("expected 0 Doctor issues for admin.NewPanel(), got:\n%s", asaka.FormatDoctorReport(issues))
	}

	// 3. asaka.Doctor catches missing table and missing column
	brokenPanel := asaka.New("Broken", "/broken").Register(
		&asaka.Resource{
			Slug:  "ghosts",
			Table: "nonexistent_ghosts_table",
		},
		&asaka.Resource{
			Slug:  "orders",
			Table: "orders",
			Columns: []asaka.Column{
				asaka.TextColumn("no_such_column", "Missing Col"),
			},
		},
	)
	brokenIssues, err := brokenPanel.Doctor(ctx)
	if err != nil {
		t.Fatalf("brokenPanel.Doctor() error: %v", err)
	}
	if len(brokenIssues) < 2 {
		t.Fatalf("expected at least 2 Doctor issues, got %+v", brokenIssues)
	}
}

func TestExportPDFOrders(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "PDF Export Corp", "Hana", "hana@pdf.test", "vip", 120000)
	seedOrder(t, ctx, "ORD-PDF-001", custID, "Laser Welder L9", "shipped", 14500, "2026-12-10")
	seedOrder(t, ctx, "ORD-PDF-002", custID, "Hydraulic Pump P4", "pending", 6200, "2026-12-18")

	resp := client.Get("/admin/orders/export.pdf").
		AssertOK().
		AssertHeader("Content-Type", "application/pdf").
		AssertHeader("X-Content-Type-Options", "nosniff").
		AssertHeaderContains("Content-Disposition", `inline; filename="orders.pdf"`)

	if !strings.HasPrefix(resp.Body, "%PDF-1.4") {
		t.Fatalf("expected %%PDF-1.4 magic header, got %q", resp.Body[:min(24, len(resp.Body))])
	}
	if !strings.HasSuffix(strings.TrimSpace(resp.Body), "%%EOF") {
		t.Fatal("expected EOF trailer in exported PDF")
	}
	if !strings.Contains(resp.Body, "ORD-PDF-001") || !strings.Contains(resp.Body, "ORD-PDF-002") || !strings.Contains(resp.Body, "PDF Export Corp") {
		t.Fatal("exported PDF missing expected order/customer data")
	}

	// Filtered search + attachment download
	filtered := client.Get("/admin/orders/export.pdf?search=Laser&download=1").
		AssertOK().
		AssertHeader("Content-Type", "application/pdf").
		AssertHeaderContains("Content-Disposition", `attachment; filename="orders.pdf"`)

	if !strings.HasPrefix(filtered.Body, "%PDF-1.4") || !strings.HasSuffix(strings.TrimSpace(filtered.Body), "%%EOF") {
		t.Fatal("filtered PDF missing valid PDF 1.4 framing")
	}
	if !strings.Contains(filtered.Body, "ORD-PDF-001") || strings.Contains(filtered.Body, "ORD-PDF-002") {
		t.Fatal("filtered PDF did not respect search query parameter")
	}
}

func TestSingleRecordPDFOrder(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	custID := seedCustomer(t, ctx, "Single Record PDF Ltd", "Ren", "ren@singlepdf.test", "vip", 85000)
	orderID := seedOrder(t, ctx, "ORD-REC-777", custID, "Precision Optical Stage with Dual Encoders", "completed", 23400, "2026-12-22")

	resp := client.Get(fmt.Sprintf("/admin/orders/%d/pdf", orderID)).
		AssertOK().
		AssertHeader("Content-Type", "application/pdf").
		AssertHeader("X-Content-Type-Options", "nosniff").
		AssertHeaderContains("Content-Disposition", fmt.Sprintf(`inline; filename="orders-%d.pdf"`, orderID))

	if !strings.HasPrefix(resp.Body, "%PDF-1.4") {
		t.Fatalf("expected %%PDF-1.4 magic header, got %q", resp.Body[:min(24, len(resp.Body))])
	}
	if !strings.HasSuffix(strings.TrimSpace(resp.Body), "%%EOF") {
		t.Fatal("expected EOF trailer in single-record PDF")
	}
	if !strings.Contains(resp.Body, "ORD-REC-777") || !strings.Contains(resp.Body, "Single Record PDF Ltd") {
		t.Fatal("single-record PDF missing expected order or customer data")
	}

	// Attachment download mode
	client.Get(fmt.Sprintf("/admin/orders/%d/pdf?download=1", orderID)).
		AssertOK().
		AssertHeader("Content-Type", "application/pdf").
		AssertHeaderContains("Content-Disposition", fmt.Sprintf(`attachment; filename="orders-%d.pdf"`, orderID))

	// Nonexistent record ID returns 404
	client.Get("/admin/orders/99999999/pdf").AssertNotFound()
}

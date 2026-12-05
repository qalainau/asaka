package asaka

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// scopedPanel returns a mounted panel that tells users apart by the X-User
// header and tenants by the X-Tenant header, plus a way to send requests.
func scopedPanel(t *testing.T) (*Panel, func(method, path, user, tenant string) *httptest.ResponseRecorder) {
	t.Helper()

	prev := exportStorageRoot
	exportStorageRoot = filepath.Join(t.TempDir(), "exports")
	t.Cleanup(func() { exportStorageRoot = prev })

	p := New("Admin", "/admin").Register(&Resource{Slug: "orders", Label: "Orders", Table: "orders"})
	p.NotificationRecipient = func(r *web.Request) string { return r.Header.Get("X-User") }
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(ctx context.Context) (any, bool) {
		if r, ok := ctx.(*web.Request); ok {
			if v := r.Header.Get("X-Tenant"); v != "" {
				return v, true
			}
		}
		return nil, false
	}
	p.AsyncRunner = func(context.Context, func(context.Context)) {}
	p.WithAuthGuard(func(*web.Request) *web.Response { return nil })

	router := routing.New()
	p.Mount(router)
	h, err := router.Handler()
	if err != nil {
		t.Fatalf("router.Handler(): %v", err)
	}
	handler := &web.Kernel{Handler: h}

	return p, func(method, path, user, tenant string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if user != "" {
			req.Header.Set("X-User", user)
		}
		if tenant != "" {
			req.Header.Set("X-Tenant", tenant)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
}

// queueExport queues an export as the given user and tenant (the handler's db.From
// needs a running app, so the queueing step is called directly with no connection)
// and writes the CSV the faked runner would have produced.
func queueExport(t *testing.T, p *Panel, user, tenant string) string {
	t.Helper()
	req := &web.Request{Request: httptest.NewRequest(http.MethodPost, "/admin/orders/export-async", nil)}
	if user != "" {
		req.Header.Set("X-User", user)
	}
	if tenant != "" {
		req.Header.Set("X-Tenant", tenant)
	}
	name, err := p.queueAsyncExport(req, &Resource{Slug: "orders", Label: "Orders", Table: "orders"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exportStorageDir(), name), []byte("id\n1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestServeExportRestrictedToOwner(t *testing.T) {
	p, send := scopedPanel(t)
	name := queueExport(t, p, "alice", "")

	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id") {
		t.Fatalf("owner download = %d %q, want 200 with CSV", rec.Code, rec.Body.String())
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name, "bob", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("other user download = %d, want 404", rec.Code)
	}
}

func TestServeExportRestrictedToTenant(t *testing.T) {
	p, send := scopedPanel(t)
	name := queueExport(t, p, "alice", "t1")

	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", "t1"); rec.Code != http.StatusOK {
		t.Fatalf("same tenant download = %d, want 200", rec.Code)
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", "t2"); rec.Code != http.StatusNotFound {
		t.Fatalf("other tenant download = %d, want 404", rec.Code)
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("no tenant download = %d, want 404", rec.Code)
	}
}

func TestServeExportWithoutSidecarIs404(t *testing.T) {
	p, send := scopedPanel(t)
	name := queueExport(t, p, "alice", "")
	if err := os.Remove(filepath.Join(exportStorageDir(), name+exportOwnerSuffix)); err != nil {
		t.Fatal(err)
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("download without sidecar = %d, want 404", rec.Code)
	}
}

func TestExportSidecarIsPrivate(t *testing.T) {
	p, send := scopedPanel(t)
	name := queueExport(t, p, "alice", "")
	info, err := os.Stat(filepath.Join(exportStorageDir(), name+exportOwnerSuffix))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("sidecar mode = %v, want 0600", info.Mode().Perm())
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name+exportOwnerSuffix, "alice", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("sidecar must not be downloadable, got %d", rec.Code)
	}
}

func TestImportErrorRowsDownloadRestrictedToOwner(t *testing.T) {
	_, send := scopedPanel(t)
	job := asyncImportJob{res: &Resource{Slug: "orders"}, owner: "alice", hasTenant: true, tenantVal: "t1"}
	name := saveImportErrors(exportStorageDir(), job, []string{"order_number"}, []failedImportRow{{Line: 2, Error: "required", Raw: []string{""}}})
	if name == "" {
		t.Fatal("saveImportErrors returned no file")
	}

	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", "t1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "required") {
		t.Fatalf("owner download = %d %q, want 200 with error rows", rec.Code, rec.Body.String())
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name, "bob", "t1"); rec.Code != http.StatusNotFound {
		t.Fatalf("other user download = %d, want 404", rec.Code)
	}
	if rec := send(http.MethodGet, "/admin/exports/"+name, "alice", "t2"); rec.Code != http.StatusNotFound {
		t.Fatalf("other tenant download = %d, want 404", rec.Code)
	}
}

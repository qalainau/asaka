package asaka

import (
	"context"
	"net/http"
	"testing"

	"go.laravel.com/web"
)

func TestWithAuthGuardMountsAndBlocks(t *testing.T) {
	p := New("Admin", "/admin").WithAuthGuard(func(r *web.Request) *web.Response {
		if r.Header.Get("X-Token") != "ok" {
			return web.Text("denied").WithStatus(http.StatusForbidden)
		}
		return nil
	})
	h := mountTestKernel(t, p)
	rec := doReq(h, http.MethodGet, "/admin/search", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected guard to block with 403, got %d", rec.Code)
	}
}

func TestAccessAndTenantBuildersSetFields(t *testing.T) {
	p := New("Admin", "/admin")
	if p.WithAuthGuard(func(*web.Request) *web.Response { return nil }) != p || p.Guard == nil {
		t.Fatal("WithAuthGuard did not set Guard")
	}
	resolver := func(context.Context) (any, bool) { return "t1", true }
	if p.WithTenantScope("tenant_id", resolver) != p || p.TenantColumn != "tenant_id" || p.TenantResolver == nil {
		t.Fatal("WithTenantScope did not set column/resolver")
	}
	render := func(*web.Request, *Resource, []map[string]any, bool) ([]byte, error) { return nil, nil }
	if p.WithPDFRenderer(render) != p || p.PDFRenderer == nil {
		t.Fatal("WithPDFRenderer did not set PDFRenderer")
	}
	if p.WithNotificationRecipient(func(*web.Request) string { return "u1" }) != p || p.NotificationRecipient == nil {
		t.Fatal("WithNotificationRecipient did not set NotificationRecipient")
	}
}

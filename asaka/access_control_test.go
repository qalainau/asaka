package asaka

import (
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func mustPanicOnMount(t *testing.T, p *Panel) string {
	t.Helper()
	var msg string
	func() {
		defer func() {
			if v := recover(); v != nil {
				msg, _ = v.(string)
			}
		}()
		p.Mount(routing.New())
	}()
	return msg
}

func TestMountPanicsWithoutAccessControl(t *testing.T) {
	msg := mustPanicOnMount(t, New("Admin", "/admin-x").Register(&Resource{Slug: "orders", Table: "orders", Label: "Orders"}))
	if msg == "" {
		t.Fatal("expected Mount to panic without Guard/Auth")
	}
	if !strings.Contains(msg, `"/admin-x"`) || !strings.Contains(msg, "WithoutAuth()") {
		t.Fatalf("unexpected panic message: %s", msg)
	}
}

func TestMountPanicsWhenAuthConfiguredButDisabled(t *testing.T) {
	p := New("Admin", "/admin")
	p.Auth = &AuthConfig{}
	if mustPanicOnMount(t, p) == "" {
		t.Fatal("expected panic for Auth with Enabled=false")
	}
}

func TestWithoutAuthMounts(t *testing.T) {
	if msg := mustPanicOnMount(t, New("Admin", "/admin").WithoutAuth()); msg != "" {
		t.Fatalf("unexpected panic: %s", msg)
	}
}

func TestWithAuthMounts(t *testing.T) {
	if msg := mustPanicOnMount(t, New("Admin", "/admin").WithAuth(AuthConfig{})); msg != "" {
		t.Fatalf("unexpected panic: %s", msg)
	}
}

func TestMountedGuardBlocksRequest(t *testing.T) {
	p := New("Admin", "/admin")
	p.Guard = func(r *web.Request) *web.Response {
		if r.Header.Get("X-Token") != "ok" {
			return web.Text("denied").WithStatus(http.StatusForbidden)
		}
		return nil
	}
	rec := doReq(mountTestKernel(t, p), http.MethodGet, "/admin/search", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected guard to block with 403, got %d", rec.Code)
	}
}

func TestCustomGuardLogoutURL(t *testing.T) {
	p := New("Admin", "/admin").WithAuthGuard(func(*web.Request) *web.Response { return nil })
	if got := p.panelMeta(nil)["logout_url"]; got != "" {
		t.Fatalf("custom guard invented a logout route: %v", got)
	}
	p.WithLogoutURL("/logout")
	if got := p.panelMeta(nil)["logout_url"]; got != "/logout" {
		t.Fatalf("logout URL = %v", got)
	}
}

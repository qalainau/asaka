package asakatest

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/routing"
)

// Harness provides a Filament-style fluent test helper for asserting against mounted Asaka panels.
type Harness struct {
	t      *testing.T
	panel  *asaka.Panel
	router *routing.Router
}

// New mounts panel onto an isolated router and verifies all routes compile cleanly without conflicts.
func New(t *testing.T, panel *asaka.Panel) *Harness {
	t.Helper()
	r := routing.New()
	panel.Mount(r)
	if _, err := r.Handler(); err != nil {
		t.Fatalf("asakatest: panel %q failed to mount routes: %v", panel.Title, err)
	}
	return &Harness{t: t, panel: panel, router: r}
}

// Panel returns the underlying Panel.
func (h *Harness) Panel() *asaka.Panel {
	return h.panel
}

// Router returns the mounted Laravel Go router.
func (h *Harness) Router() *routing.Router {
	return h.router
}

// AssertResourceRegistered verifies that a resource with the given slug is registered on the panel.
func (h *Harness) AssertResourceRegistered(slug string) *asaka.Resource {
	h.t.Helper()
	for _, res := range h.panel.Resources {
		if res.Slug == slug {
			return res
		}
	}
	h.t.Fatalf("expected resource %q to be registered on panel %q", slug, h.panel.Title)
	return nil
}

// AssertPageRegistered verifies that a custom page with the given slug is registered on the panel.
func (h *Harness) AssertPageRegistered(slug string) *asaka.Page {
	h.t.Helper()
	for _, p := range h.panel.Pages {
		if p.Slug == slug {
			return p
		}
	}
	h.t.Fatalf("expected custom page %q to be registered on panel %q", slug, h.panel.Title)
	return nil
}

// AssertWidgetRegistered verifies that a widget with the given ID is registered on the panel.
func (h *Harness) AssertWidgetRegistered(id string) *asaka.Widget {
	h.t.Helper()
	for i := range h.panel.Widgets {
		if h.panel.Widgets[i].ID == id {
			return &h.panel.Widgets[i]
		}
	}
	h.t.Fatalf("expected widget %q to be registered on panel %q", id, h.panel.Title)
	return nil
}

// AssertRouteRegistered verifies that a route matching method and path is registered on the panel.
func (h *Harness) AssertRouteRegistered(method, path string) {
	h.t.Helper()
	for _, rt := range h.router.Routes() {
		if rt.URI != path {
			continue
		}
		if len(rt.Methods) == 0 {
			return
		}
		for _, m := range rt.Methods {
			if m == method {
				return
			}
		}
	}
	h.t.Fatalf("expected route %s %s to be registered on panel %q", method, path, h.panel.Title)
}

// AssertStatus asserts the response HTTP status code.
func (h *Harness) AssertStatus(rec *httptest.ResponseRecorder, want int) {
	h.t.Helper()
	if rec.Code != want {
		h.t.Fatalf("expected HTTP %d, got %d (body: %s)", want, rec.Code, rec.Body.String())
	}
}

// AssertForbidden asserts HTTP 403.
func (h *Harness) AssertForbidden(rec *httptest.ResponseRecorder) {
	h.AssertStatus(rec, http.StatusForbidden)
}

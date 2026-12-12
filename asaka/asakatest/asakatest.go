package asakatest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// Harness provides a Filament-style fluent test helper for asserting against mounted Asaka panels.
type Harness struct {
	t       *testing.T
	panel   *asaka.Panel
	router  *routing.Router
	handler http.Handler
}

// New mounts panel onto an isolated router with an in-memory session store and verifies all routes compile cleanly.
// If the panel has no Guard and no enabled Auth, New calls WithoutAuth on it so tests can mount it without access control.
func New(t *testing.T, panel *asaka.Panel) *Harness {
	t.Helper()
	if panel.Guard == nil && (panel.Auth == nil || !panel.Auth.Enabled) {
		panel.WithoutAuth()
	}
	if panel.Contract == nil {
		panel.WithContract(asaka.ContractConfig{Enabled: true})
	}
	app, err := laravel.New(laravel.Options{Config: config.Default()})
	if err != nil {
		t.Fatalf("asakatest: initialize app scope: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	r := routing.New()
	panel.Mount(r)
	h, err := r.Handler()
	if err != nil {
		t.Fatalf("asakatest: panel %q failed to mount routes: %v", panel.Title, err)
	}
	wrapped := h.Through(middleware.StartSession{Store: session.NewMemoryStore(time.Hour)}, inertia.Middleware{})
	return &Harness{t: t, panel: panel, router: r, handler: &web.Kernel{Handler: wrapped, Scope: func(req *web.Request) context.Context { return app.Context(req.Context()) }}}
}

// Panel returns the underlying Panel.
func (h *Harness) Panel() *asaka.Panel {
	return h.panel
}

// Router returns the mounted Laravel Go router.
func (h *Harness) Router() *routing.Router {
	return h.router
}

// Serve dispatches an HTTP request against the mounted panel router and returns the recorder.
func (h *Harness) Serve(req *http.Request) *httptest.ResponseRecorder {
	h.t.Helper()
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

// Get dispatches a GET request for path against the mounted panel router.
func (h *Harness) Get(path string) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	return h.Serve(req)
}

// PostJSON dispatches a POST request with a JSON-encoded body against the mounted panel router.
func (h *Harness) PostJSON(path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			h.t.Fatalf("asakatest: failed to encode JSON body for %s: %v", path, err)
		}
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	return h.Serve(req)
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

// AssertResourceHasColumn verifies that the named resource defines a table column with colName.
func (h *Harness) AssertResourceHasColumn(slug, colName string) *asaka.Column {
	h.t.Helper()
	res := h.AssertResourceRegistered(slug)
	for i := range res.Columns {
		if res.Columns[i].Name == colName {
			return &res.Columns[i]
		}
	}
	h.t.Fatalf("expected resource %q to have column %q", slug, colName)
	return nil
}

// AssertResourceHasField verifies that the named resource defines a form field (in FormSchema or Fields) with fieldName.
func (h *Harness) AssertResourceHasField(slug, fieldName string) *asaka.Field {
	h.t.Helper()
	res := h.AssertResourceRegistered(slug)
	fields := res.EffectiveFields()
	for i := range fields {
		if fields[i].Name == fieldName {
			f := fields[i]
			return &f
		}
	}
	h.t.Fatalf("expected resource %q to have field %q", slug, fieldName)
	return nil
}

// AssertResourceHasFilter verifies that the named resource defines a filter (including auto-trashed) with filterName.
func (h *Harness) AssertResourceHasFilter(slug, filterName string) *asaka.Filter {
	h.t.Helper()
	res := h.AssertResourceRegistered(slug)
	filters := res.EffectiveFilters()
	for i := range filters {
		if filters[i].Name == filterName {
			f := filters[i]
			return &f
		}
	}
	h.t.Fatalf("expected resource %q to have filter %q", slug, filterName)
	return nil
}

// AssertResourceHasAction verifies that the named resource defines a header, row, or bulk action with actionName.
func (h *Harness) AssertResourceHasAction(slug, actionName string) *asaka.Action {
	h.t.Helper()
	res := h.AssertResourceRegistered(slug)
	for i := range res.HeaderActions {
		if res.HeaderActions[i].Name == actionName {
			return &res.HeaderActions[i]
		}
	}
	for i := range res.RowActions {
		if res.RowActions[i].Name == actionName {
			return &res.RowActions[i]
		}
	}
	for i := range res.BulkActions {
		if res.BulkActions[i].Name == actionName {
			return &res.BulkActions[i]
		}
	}
	h.t.Fatalf("expected resource %q to have action %q", slug, actionName)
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

// AssertTenancyEnabled verifies that multi-tenancy is configured on the panel.
func (h *Harness) AssertTenancyEnabled() *Harness {
	h.t.Helper()
	if h.panel.Tenancy == nil && h.panel.TenantColumn == "" {
		h.t.Fatalf("expected tenancy to be enabled on panel %q", h.panel.Title)
	}
	return h
}

// AssertRBACEnabled verifies that RBAC is enabled on the panel.
func (h *Harness) AssertRBACEnabled() *Harness {
	h.t.Helper()
	if h.panel.RBAC == nil || !h.panel.RBAC.Enabled {
		h.t.Fatalf("expected RBAC to be enabled on panel %q", h.panel.Title)
	}
	return h
}

// AssertAuthEnabled verifies that built-in authentication is enabled on the panel.
func (h *Harness) AssertAuthEnabled() *Harness {
	h.t.Helper()
	if h.panel.Auth == nil || !h.panel.Auth.Enabled {
		h.t.Fatalf("expected auth to be enabled on panel %q", h.panel.Title)
	}
	return h
}

// AssertStatus asserts the response HTTP status code.
func (h *Harness) AssertStatus(rec *httptest.ResponseRecorder, want int) {
	h.t.Helper()
	if rec.Code != want {
		h.t.Fatalf("expected HTTP %d, got %d (body: %s)", want, rec.Code, rec.Body.String())
	}
}

// AssertOK asserts HTTP 200 OK.
func (h *Harness) AssertOK(rec *httptest.ResponseRecorder) *Harness {
	h.t.Helper()
	h.AssertStatus(rec, http.StatusOK)
	return h
}

// AssertForbidden asserts HTTP 403 Forbidden.
func (h *Harness) AssertForbidden(rec *httptest.ResponseRecorder) {
	h.t.Helper()
	h.AssertStatus(rec, http.StatusForbidden)
}

// AssertNotFound asserts HTTP 404 Not Found.
func (h *Harness) AssertNotFound(rec *httptest.ResponseRecorder) *Harness {
	h.t.Helper()
	h.AssertStatus(rec, http.StatusNotFound)
	return h
}

// AssertRedirect asserts a 3xx redirect response whose Location header contains locationSubstr.
func (h *Harness) AssertRedirect(rec *httptest.ResponseRecorder, locationSubstr string) *Harness {
	h.t.Helper()
	if rec.Code < 300 || rec.Code >= 400 {
		h.t.Fatalf("expected 3xx redirect, got HTTP %d (body: %s)", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if locationSubstr != "" && !strings.Contains(loc, locationSubstr) {
		h.t.Fatalf("expected redirect Location %q to contain %q", loc, locationSubstr)
	}
	return h
}

// AssertJSONContains decodes the response body as a JSON object and asserts that key is present.
func (h *Harness) AssertJSONContains(rec *httptest.ResponseRecorder, key string) *Harness {
	h.t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		h.t.Fatalf("expected valid JSON object body, got error %v (body: %s)", err, rec.Body.String())
	}
	if _, ok := payload[key]; !ok {
		h.t.Fatalf("expected JSON response to contain key %q (body: %s)", key, rec.Body.String())
	}
	return h
}

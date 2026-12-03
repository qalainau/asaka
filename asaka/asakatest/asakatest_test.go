package asakatest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/asaka/asakatest"
	"go.laravel.com/web"
)

func buildTestPanel() *asaka.Panel {
	p := asaka.New("Test Admin", "/admin").
		WithAuth(asaka.AuthConfig{EnableRegistration: true, EnableProfile: true}).
		WithTenancy("tenant_id", asaka.TenantConfig{Label: "Workspace"}).
		WithRBAC(asaka.RBACConfig{RegisterRolesResource: true})

	p.Register(&asaka.Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		SoftDeletes:   true,
		Columns: []asaka.Column{
			asaka.TextColumn("order_number", "Order #").MakeSortable().MakeSearchable(),
			asaka.MoneyColumn("amount", "Amount"),
		},
		FormSchema: asaka.Schema(
			asaka.Section("Details",
				asaka.TextInput("order_number", "Order #").MakeRequired().Node(),
				asaka.NumberInput("amount", "Amount").Node(),
			),
		),
		Filters: []asaka.Filter{
			asaka.SelectFilter("status", "Status", []asaka.Option{{Value: "open", Label: "Open"}}),
		},
		HeaderActions: []asaka.Action{
			asaka.NewAction("sync", "Sync Orders"),
		},
		RowActions: []asaka.Action{
			asaka.NewAction("approve", "Approve"),
		},
		BulkActions: []asaka.Action{
			asaka.NewAction("archive", "Archive"),
		},
	})

	p.RegisterPages(&asaka.Page{
		Slug:  "settings",
		Title: "Settings",
	})

	p.RegisterWidgets(
		asaka.StatsWidget("kpi_overview", "Overview", func(context.Context, map[string]string) ([]asaka.WidgetStat, error) {
			return []asaka.WidgetStat{{Label: "Total", Value: "10"}}, nil
		}),
	)

	return p
}

func expectFatal(t *testing.T, fn func(subT *testing.T)) {
	t.Helper()
	subT := &testing.T{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(subT)
	}()
	<-done
	if !subT.Failed() {
		t.Fatalf("expected assertion to fail, but it passed")
	}
}

func TestHarnessRegistrationAndFeatureAssertions(t *testing.T) {
	panel := buildTestPanel()
	h := asakatest.New(t, panel)

	if h.Panel() != panel {
		t.Fatal("Panel() did not return mounted panel")
	}
	if h.Router() == nil {
		t.Fatal("Router() returned nil")
	}

	res := h.AssertResourceRegistered("orders")
	if res.Table != "orders" {
		t.Fatalf("unexpected table %q", res.Table)
	}
	h.AssertResourceRegistered("roles")

	col := h.AssertResourceHasColumn("orders", "order_number")
	if col.Label != "Order #" {
		t.Fatalf("unexpected column label %q", col.Label)
	}

	field := h.AssertResourceHasField("orders", "amount")
	if field.Type != "number" {
		t.Fatalf("unexpected field type %q", field.Type)
	}

	filter := h.AssertResourceHasFilter("orders", "status")
	if filter.Type != "select" {
		t.Fatalf("unexpected filter type %q", filter.Type)
	}
	// SoftDeletes automatically adds the trashed filter.
	trashed := h.AssertResourceHasFilter("orders", "trashed")
	if trashed.Type != "trashed" {
		t.Fatalf("unexpected trashed filter type %q", trashed.Type)
	}

	if a := h.AssertResourceHasAction("orders", "sync"); a.Label != "Sync Orders" {
		t.Fatalf("unexpected header action %+v", a)
	}
	if a := h.AssertResourceHasAction("orders", "approve"); a.Label != "Approve" {
		t.Fatalf("unexpected row action %+v", a)
	}
	if a := h.AssertResourceHasAction("orders", "archive"); a.Label != "Archive" {
		t.Fatalf("unexpected bulk action %+v", a)
	}

	page := h.AssertPageRegistered("settings")
	if page.Title != "Settings" {
		t.Fatalf("unexpected page title %q", page.Title)
	}

	w := h.AssertWidgetRegistered("kpi_overview")
	if w.Heading != "Overview" {
		t.Fatalf("unexpected widget heading %q", w.Heading)
	}

	h.AssertRouteRegistered(http.MethodGet, "/admin/orders")
	h.AssertRouteRegistered(http.MethodPost, "/admin/orders/live")
	h.AssertRouteRegistered(http.MethodGet, "/admin/pages/settings")

	h.AssertTenancyEnabled().AssertRBACEnabled().AssertAuthEnabled()
}

func TestHarnessHTTPHelpersAndAssertions(t *testing.T) {
	// Panel without auth so unauthenticated JSON endpoints can be tested directly.
	panel := asaka.New("Public Admin", "/admin")
	panel.Register(&asaka.Resource{
		Slug:          "items",
		Table:         "items",
		Label:         "Items",
		SingularLabel: "Item",
		Policy: asaka.Policy{
			CanCreate: func(*web.Request) bool { return false },
		},
		Fields: []asaka.Field{
			asaka.TextInput("name", "Name").MakeRequired().WithAfterStateUpdated(func(_ context.Context, state map[string]any, set func(string, any)) {
				set("slug", "auto-slug")
			}),
			asaka.TextInput("slug", "Slug"),
		},
	})

	h := asakatest.New(t, panel)

	// PostJSON -> 200 OK + AssertJSONContains
	rec := h.PostJSON("/admin/items/live", map[string]any{
		"changed_field": "name",
		"state":         map[string]any{"name": "Widget"},
	})
	h.AssertOK(rec).AssertJSONContains(rec, "updates").AssertJSONContains(rec, "options")

	// Forbidden route
	recForbidden := h.PostJSON("/admin/items", map[string]any{"name": "Blocked"})
	h.AssertForbidden(recForbidden)

	// NotFound route
	recNotFound := h.Get("/admin/does-not-exist")
	h.AssertNotFound(recNotFound)

	// Redirect via auth-enabled panel
	authPanel := asaka.New("Auth Admin", "/secure").WithAuth(asaka.AuthConfig{})
	authHarness := asakatest.New(t, authPanel)
	recRedirect := authHarness.Get("/secure")
	authHarness.AssertRedirect(recRedirect, "/secure/login")
}

func TestHarnessFailurePaths(t *testing.T) {
	plainPanel := asaka.New("Plain", "/plain")
	plainPanel.Register(&asaka.Resource{
		Slug:  "posts",
		Table: "posts",
		Label: "Posts",
	})

	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertResourceRegistered("missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertResourceHasColumn("posts", "missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertResourceHasField("posts", "missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertResourceHasFilter("posts", "missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertResourceHasAction("posts", "missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertPageRegistered("missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertWidgetRegistered("missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertRouteRegistered(http.MethodGet, "/plain/missing")
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertTenancyEnabled()
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertRBACEnabled()
	})
	expectFatal(t, func(subT *testing.T) {
		asakatest.New(subT, plainPanel).AssertAuthEnabled()
	})
	expectFatal(t, func(subT *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusInternalServerError)
		asakatest.New(subT, plainPanel).AssertOK(rec)
	})
	expectFatal(t, func(subT *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusOK)
		asakatest.New(subT, plainPanel).AssertRedirect(rec, "/login")
	})
	expectFatal(t, func(subT *testing.T) {
		rec := httptest.NewRecorder()
		rec.Header().Set("Location", "/other")
		rec.WriteHeader(http.StatusFound)
		asakatest.New(subT, plainPanel).AssertRedirect(rec, "/login")
	})
	expectFatal(t, func(subT *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteString("not-json")
		asakatest.New(subT, plainPanel).AssertJSONContains(rec, "ok")
	})
	expectFatal(t, func(subT *testing.T) {
		rec := httptest.NewRecorder()
		rec.WriteString(`{"foo":"bar"}`)
		asakatest.New(subT, plainPanel).AssertJSONContains(rec, "missing_key")
	})
}

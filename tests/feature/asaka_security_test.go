package feature_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"golang.org/x/crypto/bcrypt"

	"github.com/qalainau/asaka/admin"
	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/bootstrap"
	"github.com/qalainau/asaka/tests"
)

func seedAuthUser(t testing.TB, ctx context.Context, name, email, password string) int64 {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 4)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	var id int64
	now := time.Now()
	err = db.From(ctx).QueryRowContext(ctx, `
		INSERT INTO "users" ("name", "email", "password", "created_at", "updated_at")
		VALUES ($1, $2, $3, $4, $4)
		RETURNING "id"
	`, name, email, string(hash), now).Scan(&id)
	if err != nil {
		t.Fatalf("seed user %q: %v", email, err)
	}
	return id
}

func newSecurityTestClient(t testing.TB, panel *asaka.Panel) *laraveltest.Client {
	t.Helper()
	opts := bootstrap.Options()
	opts.Routes.Web = func(route *routing.Router, cfg *config.Config) {
		panel.Mount(route)
	}
	return laraveltest.New(t, opts,
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"BCRYPT_ROUNDS":        "4",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SESSION_DRIVER":       "memory",
		}),
		laraveltest.RefreshDatabase,
	)
}

func TestPanelWithAuthRBACAndTenancyEnforcement(t *testing.T) {
	var tenantA, tenantB int64

	var panel *asaka.Panel
	panel = asaka.New("Secure Panel", "/sec-admin").
		WithAuth(asaka.AuthConfig{
			EnableProfile: true,
		}).
		WithTenancy("customer_id", asaka.TenantConfig{
			Label: "Customer Workspace",
			ListTenants: func(ctx context.Context) ([]asaka.TenantOption, error) {
				return []asaka.TenantOption{
					{ID: strconv.FormatInt(tenantA, 10), Name: "Tenant A"},
					{ID: strconv.FormatInt(tenantB, 10), Name: "Tenant B"},
				}, nil
			},
		}).
		Register(admin.OrdersResource()).
		WithRBAC(asaka.RBACConfig{
			RegisterRolesResource: false,
		})

	// Convert the session-selected tenant string to int64 for orders.customer_id (BIGINT).
	panel.TenantResolver = func(ctx context.Context) (any, bool) {
		req, ok := ctx.(*web.Request)
		if !ok {
			return nil, false
		}
		if raw, ok := panel.SelectedTenantID(req); ok {
			if id, err := strconv.ParseInt(raw, 10, 64); err == nil {
				return id, true
			}
		}
		if tenantA > 0 {
			return tenantA, true
		}
		return nil, false
	}

	client := newSecurityTestClient(t, panel)
	ctx := client.Context()

	// Seed two tenants (customers) and one order per tenant.
	tenantA = seedCustomer(t, ctx, "Tenant A Corp", "Aki", "aki@tenanta.test", "vip", 50000)
	tenantB = seedCustomer(t, ctx, "Tenant B Corp", "Ben", "ben@tenantb.test", "vip", 60000)
	orderA := seedOrder(t, ctx, "ORD-TENA-001", tenantA, "Tenant A Item", "pending", 1000, "2026-12-01")
	orderB := seedOrder(t, ctx, "ORD-TENB-001", tenantB, "Tenant B Secret Item", "pending", 2000, "2026-12-02")

	// Seed three users with distinct RBAC roles.
	viewerID := seedAuthUser(t, ctx, "Viewer User", "viewer@asaka.test", "secret123")
	editorID := seedAuthUser(t, ctx, "Editor User", "editor@asaka.test", "secret123")
	adminID := seedAuthUser(t, ctx, "Super Admin", "super@asaka.test", "secret123")

	viewerRoleID, err := asaka.EnsureRole(ctx, "viewer", "Viewer", asaka.RolePermissions{
		"orders": {"view": true, "create": false, "update": false, "delete": false},
	})
	if err != nil {
		t.Fatalf("EnsureRole viewer: %v", err)
	}
	editorRoleID, err := asaka.EnsureRole(ctx, "editor", "Editor", asaka.RolePermissions{
		"orders": {"view": true, "create": true, "update": true, "delete": false},
	})
	if err != nil {
		t.Fatalf("EnsureRole editor: %v", err)
	}
	superRoleID, err := asaka.EnsureRole(ctx, "super_admin", "Super Admin", asaka.RolePermissions{})
	if err != nil {
		t.Fatalf("EnsureRole super_admin: %v", err)
	}

	if err := asaka.AssignRole(ctx, strconv.FormatInt(viewerID, 10), viewerRoleID); err != nil {
		t.Fatalf("AssignRole viewer: %v", err)
	}
	if err := asaka.AssignRole(ctx, strconv.FormatInt(editorID, 10), editorRoleID); err != nil {
		t.Fatalf("AssignRole editor: %v", err)
	}
	if err := asaka.AssignRole(ctx, strconv.FormatInt(adminID, 10), superRoleID); err != nil {
		t.Fatalf("AssignRole super_admin: %v", err)
	}

	// --- 1. Auth checks ---
	// Unauthenticated access redirects to login.
	client.WithoutRedirects().Get("/sec-admin/orders").
		AssertRedirect("/sec-admin/login")

	// Invalid login returns 422.
	client.PostJSON("/sec-admin/login", map[string]any{
		"email":    "viewer@asaka.test",
		"password": "wrong-password",
	}).AssertUnprocessable()

	// --- 2. RBAC: Viewer role ---
	viewerClient := client.NewBrowser()
	viewerClient.WithoutRedirects().PostJSON("/sec-admin/login", map[string]any{
		"email":    "viewer@asaka.test",
		"password": "secret123",
	}).AssertRedirect("/sec-admin")

	viewerClient.Get("/sec-admin/orders").
		AssertOK().
		AssertInertia("Admin/ResourceIndex").
		AssertProp("meta.total", float64(1)).
		AssertProp("permissions.create", false).
		AssertProp("permissions.update", false).
		AssertProp("permissions.delete", false)

	// Viewer cannot create, update, inline-update, or delete.
	viewerClient.PostJSON("/sec-admin/orders", map[string]any{
		"order_number": "ORD-DENIED-1",
		"customer_id":  tenantA,
		"item_summary": "Denied",
		"status":       "pending",
		"amount":       100,
	}).AssertForbidden()

	viewerClient.PutJSON(fmt.Sprintf("/sec-admin/orders/%d", orderA), map[string]any{
		"order_number": "ORD-TENA-001",
		"customer_id":  tenantA,
		"item_summary": "Hacked",
		"status":       "pending",
		"amount":       999,
	}).AssertForbidden()

	viewerClient.PatchJSON(fmt.Sprintf("/sec-admin/orders/%d/inline", orderA), map[string]any{
		"field": "amount",
		"value": 999,
	}).AssertForbidden()

	viewerClient.Delete(fmt.Sprintf("/sec-admin/orders/%d", orderA)).
		AssertForbidden()

	// Logout clears session.
	viewerClient.WithoutRedirects().PostJSON("/sec-admin/logout", map[string]any{}).
		AssertRedirect("/sec-admin/login")
	viewerClient.WithoutRedirects().Get("/sec-admin/orders").
		AssertRedirect("/sec-admin/login")

	// --- 3. RBAC: Editor role + Cross-tenant IDOR protection ---
	editorClient := client.NewBrowser()
	editorClient.WithoutRedirects().PostJSON("/sec-admin/login", map[string]any{
		"email":    "editor@asaka.test",
		"password": "secret123",
	}).AssertRedirect("/sec-admin")

	// Explicitly switch to Tenant A.
	editorClient.WithoutRedirects().PostJSON("/sec-admin/tenant/switch", map[string]any{
		"tenant_id": strconv.FormatInt(tenantA, 10),
	}).AssertRedirect("/sec-admin")

	// Switching to an unlisted tenant is blocked with 403.
	editorClient.PostJSON("/sec-admin/tenant/switch", map[string]any{
		"tenant_id": "999999",
	}).AssertForbidden()

	// Editor can create in Tenant A.
	editorClient.WithoutRedirects().PostJSON("/sec-admin/orders", map[string]any{
		"order_number": "ORD-TENA-002",
		"customer_id":  tenantA,
		"item_summary": "Editor Created Item",
		"status":       "pending",
		"amount":       1500,
	}).AssertRedirect("/sec-admin/orders")

	client.AssertDatabaseHas("orders", db.Values{"order_number": "ORD-TENA-002", "customer_id": tenantA})

	// Editor cannot delete (RBAC delete=false).
	editorClient.Delete(fmt.Sprintf("/sec-admin/orders/%d", orderA)).
		AssertForbidden()

	// Cross-tenant IDOR checks while scoped to Tenant A:
	// View & Edit of Tenant B's order return 404.
	editorClient.Get(fmt.Sprintf("/sec-admin/orders/%d", orderB)).AssertNotFound()
	editorClient.Get(fmt.Sprintf("/sec-admin/orders/%d/edit", orderB)).AssertNotFound()

	// PUT to Tenant B's order must NOT modify Tenant B's record in PostgreSQL.
	editorClient.WithoutRedirects().PutJSON(fmt.Sprintf("/sec-admin/orders/%d", orderB), map[string]any{
		"order_number": "ORD-TENB-001",
		"customer_id":  tenantB,
		"item_summary": "IDOR Tampered",
		"status":       "cancelled",
		"amount":       1,
	})
	client.AssertDatabaseHas("orders", db.Values{
		"id":           orderB,
		"item_summary": "Tenant B Secret Item",
		"status":       "pending",
		"amount":       2000,
	})

	// Row action on Tenant B's order is blocked with 403.
	editorClient.PostJSON("/sec-admin/orders/actions/mark_shipped", map[string]any{
		"ids": []int64{orderB},
	}).AssertForbidden()

	// Switch to Tenant B -> now Tenant B's order IS accessible and Tenant A's is 404.
	editorClient.WithoutRedirects().PostJSON("/sec-admin/tenant/switch", map[string]any{
		"tenant_id": strconv.FormatInt(tenantB, 10),
	}).AssertRedirect("/sec-admin")

	editorClient.Get(fmt.Sprintf("/sec-admin/orders/%d", orderB)).
		AssertOK().
		AssertInertia("Admin/ResourceView").
		AssertProp("record.order_number", "ORD-TENB-001")
	editorClient.Get(fmt.Sprintf("/sec-admin/orders/%d", orderA)).
		AssertNotFound()

	// --- 4. RBAC: Super Admin can delete within tenant, and cannot delete cross-tenant ---
	adminClient := client.NewBrowser()
	adminClient.WithoutRedirects().PostJSON("/sec-admin/login", map[string]any{
		"email":    "super@asaka.test",
		"password": "secret123",
	}).AssertRedirect("/sec-admin")

	// Scoped to Tenant A by default: deleting Tenant B's order must NOT delete it in DB.
	adminClient.WithoutRedirects().Delete(fmt.Sprintf("/sec-admin/orders/%d", orderB))
	client.AssertDatabaseHas("orders", db.Values{"id": orderB})

	// Deleting Tenant A's order succeeds.
	adminClient.WithoutRedirects().Delete(fmt.Sprintf("/sec-admin/orders/%d", orderA)).
		AssertRedirect("/sec-admin/orders")
	client.AssertDatabaseMissing("orders", db.Values{"id": orderA})
}

func TestReadOnlyResourcePolicyBlocksWrites(t *testing.T) {
	client := tests.New(t)

	client.Get("/admin/activity-logs").
		AssertOK().
		AssertInertia("Admin/ResourceIndex").
		AssertProp("permissions.create", false).
		AssertProp("permissions.update", false).
		AssertProp("permissions.delete", false)

	client.PostJSON("/admin/activity-logs", map[string]any{
		"resource_slug": "orders",
		"action":        "created",
		"summary":       "Should be blocked",
	}).AssertForbidden()
}

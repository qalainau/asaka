package asaka

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestEvaluateRBACPermissions(t *testing.T) {
	tests := []struct {
		name           string
		roleNames      []string
		permMaps       []RolePermissions
		superAdminRole string
		resourceSlug   string
		ability        string
		want           bool
	}{
		{
			name:           "super_admin bypasses with empty permissions",
			roleNames:      []string{"super_admin"},
			permMaps:       nil,
			superAdminRole: "",
			resourceSlug:   "orders",
			ability:        "delete",
			want:           true,
		},
		{
			name:           "custom super admin role bypasses",
			roleNames:      []string{"viewer", "owner"},
			permMaps:       []RolePermissions{{"orders": {"view": true}}},
			superAdminRole: "owner",
			resourceSlug:   "users",
			ability:        "delete",
			want:           true,
		},
		{
			name:           "default super_admin does not bypass when custom super admin role is configured",
			roleNames:      []string{"super_admin"},
			permMaps:       nil,
			superAdminRole: "root",
			resourceSlug:   "orders",
			ability:        "view",
			want:           false,
		},
		{
			name:      "exact resource and ability grant",
			roleNames: []string{"editor"},
			permMaps: []RolePermissions{
				{"orders": {"view": true, "create": true, "update": false, "delete": false}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "create",
			want:           true,
		},
		{
			name:      "explicit false denies access",
			roleNames: []string{"editor"},
			permMaps: []RolePermissions{
				{"orders": {"view": true, "delete": false}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "delete",
			want:           false,
		},
		{
			name:      "wildcard resource grants ability across all resources",
			roleNames: []string{"auditor"},
			permMaps: []RolePermissions{
				{"*": {"view": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "invoices",
			ability:        "view",
			want:           true,
		},
		{
			name:      "wildcard resource does not grant unlisted ability",
			roleNames: []string{"auditor"},
			permMaps: []RolePermissions{
				{"*": {"view": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "invoices",
			ability:        "delete",
			want:           false,
		},
		{
			name:      "wildcard ability grants all abilities on specific resource",
			roleNames: []string{"order_manager"},
			permMaps: []RolePermissions{
				{"orders": {"*": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "delete",
			want:           true,
		},
		{
			name:      "wildcard ability does not leak to other resources",
			roleNames: []string{"order_manager"},
			permMaps: []RolePermissions{
				{"orders": {"*": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "customers",
			ability:        "view",
			want:           false,
		},
		{
			name:      "full wildcard grants any resource and ability",
			roleNames: []string{"power_user"},
			permMaps: []RolePermissions{
				{"*": {"*": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "anything",
			ability:        "update",
			want:           true,
		},
		{
			name:           "denied by default when no roles assigned",
			roleNames:      nil,
			permMaps:       nil,
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "view",
			want:           false,
		},
		{
			name:           "denied by default when role has empty permission map",
			roleNames:      []string{"guest"},
			permMaps:       []RolePermissions{{}},
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "view",
			want:           false,
		},
		{
			name:      "multiple roles union grants permission from second role",
			roleNames: []string{"viewer", "order_deleter"},
			permMaps: []RolePermissions{
				{"orders": {"view": true, "delete": false}},
				{"orders": {"delete": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "delete",
			want:           true,
		},
		{
			name:      "multiple roles union still denies ungranted ability",
			roleNames: []string{"viewer", "order_deleter"},
			permMaps: []RolePermissions{
				{"orders": {"view": true}},
				{"orders": {"delete": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "orders",
			ability:        "update",
			want:           false,
		},
		{
			name:      "empty resource or ability is denied for non-super-admin",
			roleNames: []string{"editor"},
			permMaps: []RolePermissions{
				{"*": {"*": true}},
			},
			superAdminRole: "super_admin",
			resourceSlug:   "",
			ability:        "view",
			want:           false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateRBACPermissions(tc.roleNames, tc.permMaps, tc.superAdminRole, tc.resourceSlug, tc.ability)
			if got != tc.want {
				t.Fatalf("evaluateRBACPermissions() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildRolesResourceSchemaValidity(t *testing.T) {
	res := BuildRolesResource()
	if res == nil {
		t.Fatal("BuildRolesResource() returned nil")
	}

	if res.Slug != "roles" {
		t.Errorf("Slug = %q, want %q", res.Slug, "roles")
	}
	if res.Table != "asaka_roles" {
		t.Errorf("Table = %q, want %q", res.Table, "asaka_roles")
	}
	if res.Label != "Roles" {
		t.Errorf("Label = %q, want %q", res.Label, "Roles")
	}
	if res.SingularLabel != "Role" {
		t.Errorf("SingularLabel = %q, want %q", res.SingularLabel, "Role")
	}
	if res.Group != "Access Control" {
		t.Errorf("Group = %q, want %q", res.Group, "Access Control")
	}
	if res.Icon != "shield" {
		t.Errorf("Icon = %q, want %q", res.Icon, "shield")
	}
	if !res.SkipTenant {
		t.Errorf("SkipTenant = false, want true")
	}

	fieldByName := make(map[string]Field, len(res.Fields))
	for _, f := range res.Fields {
		fieldByName[f.Name] = f
	}

	nameField, ok := fieldByName["name"]
	if !ok {
		t.Fatal("missing required field 'name'")
	}
	if !nameField.Required || !nameField.Unique {
		t.Errorf("field 'name' should be required and unique, got required=%v unique=%v", nameField.Required, nameField.Unique)
	}

	labelField, ok := fieldByName["label"]
	if !ok {
		t.Fatal("missing required field 'label'")
	}
	if !labelField.Required {
		t.Errorf("field 'label' should be required")
	}

	permsField, ok := fieldByName["permissions_json"]
	if !ok {
		t.Fatal("missing field 'permissions_json'")
	}
	if permsField.Type != "permission_matrix" {
		t.Errorf("permissions_json.Type = %q, want %q", permsField.Type, "permission_matrix")
	}
	if permsField.Label != "Permissions" {
		t.Errorf("permissions_json.Label = %q, want %q", permsField.Label, "Permissions")
	}
	if permsField.Validator == nil {
		t.Fatal("permissions_json.Validator should not be nil")
	}
	if msg := permsField.Validator(`{"orders":{"view":true,"delete":false}}`); msg != "" {
		t.Errorf("valid permissions JSON rejected: %s", msg)
	}
	if msg := permsField.Validator(`not-json`); msg == "" {
		t.Errorf("invalid permissions JSON should be rejected")
	}
	if msg := permsField.Validator(`{"orders":"invalid"}`); msg == "" {
		t.Errorf("non-matrix permissions JSON should be rejected")
	}

	// Verify resource columns and fields match the asaka_roles table schema via Doctor validator.
	panel := New("Admin", "/admin").Register(res)
	schema := map[string]map[string]bool{
		"asaka_roles": {
			"id":               true,
			"name":             true,
			"label":            true,
			"permissions_json": true,
			"created_at":       true,
			"updated_at":       true,
		},
	}
	if issues := validatePanelAgainstSchema(panel, schema); len(issues) != 0 {
		t.Fatalf("BuildRolesResource() failed schema validation: %+v", issues)
	}

	// Verify BeforeCreate normalizes empty permissions_json to "{}".
	normalized, err := res.Hooks.BeforeCreate(context.Background(), map[string]any{
		"name":             "editor",
		"label":            "Editor",
		"permissions_json": "   ",
	})
	if err != nil {
		t.Fatalf("BeforeCreate returned unexpected error: %v", err)
	}
	if normalized["permissions_json"] != "{}" {
		t.Errorf("normalized permissions_json = %v, want %q", normalized["permissions_json"], "{}")
	}
}

func TestRBACDisabledZeroOverheadAllow(t *testing.T) {
	panel := New("Admin", "/admin")
	if !checkRBACPermission(panel, nil, nil, "orders", "delete") {
		t.Fatal("nil RBACConfig should allow access")
	}
	if !checkRBACPermission(panel, &RBACConfig{Enabled: false}, nil, "orders", "delete") {
		t.Fatal("disabled RBACConfig should allow access")
	}
}

func TestUserRolesTabRequiresRBAC(t *testing.T) {
	p := New("Admin", "/admin").WithoutAuth().Register(&Resource{Slug: "members", Table: "users", Relations: []RelationTab{UserRolesTab()}})
	if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err == nil || !strings.Contains(err.Error(), `resource "members" uses UserRolesTab`) {
		t.Fatalf("package validation = %v", err)
	}
	t.Run("Mount", func(t *testing.T) {
		defer func() {
			if got := recover(); got == nil || !strings.Contains(fmt.Sprint(got), `resource "members" uses UserRolesTab`) {
				t.Fatalf("Mount panic = %v", got)
			}
		}()
		p.Mount(nil)
	})
	p.WithRBAC(RBACConfig{})
	if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err != nil {
		t.Fatal(err)
	}
}

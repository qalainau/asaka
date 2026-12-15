package asaka_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func userRolesApp(t *testing.T, superRole string, configure ...func(*asaka.Panel)) (*laraveltest.Client, context.Context, map[string]int64) {
	t.Helper()
	panel := asaka.New("Admin", "/admin").WithoutAuth().WithDialect(asaka.DialectSQLite).
		WithAvailableLocales("en", "ja", "ar").
		WithRBAC(asaka.RBACConfig{SuperAdminRole: superRole, ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User-ID") }}).
		Register(&asaka.Resource{
			Slug: "users", Table: "p4_customers", Label: "Users", SingularLabel: "User",
			Columns:   []asaka.Column{asaka.TextColumn("full_name", "Name")},
			Relations: []asaka.RelationTab{asaka.UserRolesTab()},
			Policy: asaka.Policy{
				CanViewRecord:   func(r *web.Request, _ map[string]any) bool { return r.Header.Get("X-Deny-View") == "" },
				CanUpdateRecord: func(r *web.Request, _ map[string]any) bool { return r.Header.Get("X-Deny-Update") == "" },
			},
		})
	for _, apply := range configure {
		apply(panel)
	}
	c, ctx := phase4App(t, panel)
	conn := db.From(ctx)
	for _, q := range []string{
		`ALTER TABLE asaka_user_roles ADD COLUMN created_at DATETIME`,
		`INSERT INTO p4_customers (id, full_name, email, phone, created_at, updated_at) VALUES (42, 'Target', 'target@example.com', '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO p4_customers (id, full_name, email, phone, created_at, updated_at) VALUES (43, 'Other', 'other@example.com', '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]int64{}
	for _, role := range []struct {
		name  string
		perms asaka.RolePermissions
	}{
		{superRole, nil},
		{"editor", asaka.RolePermissions{"users": {"view": true, "update": true}}},
		{"wildcard", asaka.RolePermissions{"*": {"*": true}}},
		{"manager", asaka.RolePermissions{"users": {"view": true, "update": true}, "roles": {"update": true}}},
		{"viewer", asaka.RolePermissions{"users": {"view": true}}},
	} {
		id, err := asaka.EnsureRole(ctx, role.name, role.name, role.perms)
		if err != nil {
			t.Fatal(err)
		}
		ids[role.name] = id
		if err := asaka.AssignRole(ctx, role.name, id); err != nil {
			t.Fatal(err)
		}
	}
	return c, ctx, ids
}

func userRoleCount(t *testing.T, ctx context.Context, user string, role int64) int {
	t.Helper()
	var count int
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM asaka_user_roles WHERE user_id = $1 AND role_id = $2`, user, role).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestUserRolesAttachListDetachIntegerParent(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin")
	c = c.WithHeader("X-User-ID", "super_admin")
	base := "/admin/users/42/related/roles"
	c.PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertCreated()
	if userRoleCount(t, ctx, "42", roles["editor"]) != 1 {
		t.Fatal("missing assignment")
	}
	var storageType string
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT typeof(user_id) FROM asaka_user_roles WHERE user_id = '42'`).Scan(&storageType); err != nil {
		t.Fatal(err)
	}
	if storageType != "text" {
		t.Fatalf("user_id storage type = %s", storageType)
	}
	c.Get(base).AssertOK().AssertJSONPath("total", float64(1)).AssertJSONPath("records.0.name", "editor")
	c.DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles["editor"]), nil).AssertOK()
	if userRoleCount(t, ctx, "42", roles["editor"]) != 0 {
		t.Fatal("assignment was not removed")
	}
}

func TestUserRolesManagementPermissions(t *testing.T) {
	for _, actor := range []string{"editor", "wildcard", "viewer", ""} {
		t.Run(actor, func(t *testing.T) {
			c, ctx, roles := userRolesApp(t, "super_admin")
			if err := asaka.AssignRole(ctx, "42", roles["editor"]); err != nil {
				t.Fatal(err)
			}
			c = c.WithHeader("X-User-ID", actor)
			base := "/admin/users/42/related/roles"
			c.PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertForbidden()
			c.DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles["editor"]), nil).AssertForbidden()
			c.Get(base + "/attachable").AssertForbidden()
			if actor != "" {
				c.Get(base).AssertOK()
			}
			if userRoleCount(t, ctx, "42", roles["editor"]) != 1 {
				t.Fatal("forbidden write changed assignment")
			}
		})
	}
}

func TestUserRolesManagerCannotChangeSuperAdmin(t *testing.T) {
	for _, superRole := range []string{"super_admin", "owner"} {
		t.Run(superRole, func(t *testing.T) {
			c, ctx, roles := userRolesApp(t, superRole)
			if err := asaka.AssignRole(ctx, "42", roles[superRole]); err != nil {
				t.Fatal(err)
			}
			c = c.WithHeader("X-User-ID", "manager")
			base := "/admin/users/42/related/roles"
			c.Get(base + "/attachable").AssertOK().AssertDontSee(superRole).AssertSee("editor")
			c.PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertCreated()
			c.Get(base + "/attachable").AssertOK().AssertDontSee("editor")
			c.PostJSON(base+"/attach", map[string]any{"related_id": roles[superRole]}).AssertForbidden()
			c.DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles[superRole]), nil).AssertForbidden()
			c.DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles["editor"]), nil).AssertOK()
			if userRoleCount(t, ctx, "42", roles[superRole]) != 1 {
				t.Fatal("super admin assignment changed")
			}
		})
	}
}

func TestUserRolesLastSuperAdmin(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin")
	conn := db.From(ctx)
	if _, err := conn.ExecContext(ctx, `DELETE FROM asaka_user_roles WHERE user_id = 'super_admin'`); err != nil {
		t.Fatal(err)
	}
	if err := asaka.AssignRole(ctx, "42", roles["super_admin"]); err != nil {
		t.Fatal(err)
	}
	c = c.WithHeader("X-User-ID", "42")
	path := fmt.Sprintf("/admin/users/42/related/roles/detach/%d", roles["super_admin"])
	for _, locale := range []struct{ lang, message string }{
		{"en", "At least one user must keep the super admin role."},
		{"ja", "super admin の role を持つユーザーを 1 人は残してください。"},
		{"ar", "يجب أن يحتفظ مستخدم واحد على الأقل بدور المشرف الأعلى."},
	} {
		c.WithCookie("asaka_lang", locale.lang).DeleteJSON(path, nil).AssertUnprocessable().AssertJSONPath("error", locale.message)
	}
	if userRoleCount(t, ctx, "42", roles["super_admin"]) != 1 {
		t.Fatal("last super admin removed")
	}
	c.PostJSON("/admin/users/43/related/roles/attach", map[string]any{"related_id": roles["super_admin"]}).AssertCreated()
	c.DeleteJSON(path, nil).AssertOK()
	if userRoleCount(t, ctx, "42", roles["super_admin"]) != 0 || userRoleCount(t, ctx, "43", roles["super_admin"]) != 1 {
		t.Fatal("wrong remaining assignments")
	}
}

func TestUserRolesParentRecordPolicy(t *testing.T) {
	c, _, roles := userRolesApp(t, "super_admin")
	c = c.WithHeader("X-User-ID", "super_admin")
	base := "/admin/users/42/related/roles"
	c.WithHeader("X-Deny-Update", "1").PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertForbidden()
	c.WithHeader("X-Deny-Update", "1").DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles["editor"]), nil).AssertForbidden()
	c.WithHeader("X-Deny-View", "1").Get(base).AssertForbidden()
	c.WithHeader("X-Deny-View", "1").Get(base + "/attachable").AssertForbidden()
}

func TestUserRolesTenantIsolationAndGlobalOptions(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
		p.WithTenantScope("tenant_id", func(context.Context) (any, bool) { return int64(7), true })
	})
	for _, q := range []string{
		`ALTER TABLE p4_customers ADD COLUMN tenant_id INTEGER NOT NULL DEFAULT 7`,
		`UPDATE p4_customers SET tenant_id = 8 WHERE id = 43`,
	} {
		if _, err := db.From(ctx).ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	c = c.WithHeader("X-User-ID", "super_admin")
	c.Get("/admin/users/42/related/roles/attachable?q=editor").AssertOK().AssertJSONPath("options.0.label", "editor")
	base := "/admin/users/43/related/roles"
	c.Get(base).AssertNotFound()
	c.Get(base + "/attachable").AssertNotFound()
	c.PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertNotFound()
	c.DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles["editor"]), nil).AssertNotFound()
}

type UserRolesUUIDMember struct {
	ID   string `db:",uuid"`
	Name string
}

func (UserRolesUUIDMember) TableName() string { return "user_roles_uuid_members" }

func TestUserRolesUUIDParent(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
		p.Resources[0].Model = asaka.Model[UserRolesUUIDMember]()
		p.Resources[0].Table = "user_roles_uuid_members"
		p.Resources[0].Columns = []asaka.Column{asaka.TextColumn("name", "Name")}
	})
	id := "019b1a00-0000-7000-8000-000000000042"
	conn := db.From(ctx)
	if _, err := conn.ExecContext(ctx, `CREATE TABLE user_roles_uuid_members (id TEXT PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO user_roles_uuid_members (id, name) VALUES ($1, 'UUID member')`, id); err != nil {
		t.Fatal(err)
	}
	c = c.WithHeader("X-User-ID", "super_admin")
	base := "/admin/users/" + id + "/related/roles"
	c.PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertCreated()
	c.Get(base).AssertOK().AssertJSONPath("total", 1).AssertJSONPath("records.0.name", "editor")
	if userRoleCount(t, ctx, id, roles["editor"]) != 1 {
		t.Fatal("missing UUID assignment")
	}
	c.DeleteJSON(fmt.Sprintf("%s/detach/%d", base, roles["editor"]), nil).AssertOK()
	if userRoleCount(t, ctx, id, roles["editor"]) != 0 {
		t.Fatal("UUID assignment was not removed")
	}
}

func TestUserRolesResourceProtectsSuperAdmin(t *testing.T) {
	for _, superRole := range []string{"super_admin", "owner"} {
		t.Run(superRole, func(t *testing.T) {
			c, ctx, roles := userRolesApp(t, superRole, func(p *asaka.Panel) {
				p.WithRBAC(asaka.RBACConfig{
					SuperAdminRole: superRole, RegisterRolesResource: true,
					ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User-ID") },
				})
			})
			c = c.WithoutRedirects().WithHeader("X-User-ID", superRole)
			base := fmt.Sprintf("/admin/roles/%d", roles[superRole])
			c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/roles").AssertOK().AssertInertia("Admin/ResourceIndex").
				AssertProp(fmt.Sprintf("record_meta.%d.can_delete", roles[superRole]), false)
			c.DeleteJSON(base, nil).AssertForbidden()
			c.PostJSON("/admin/roles/bulk-delete", map[string]any{"ids": []int64{roles["editor"], roles[superRole]}}).AssertStatus(302)
			var count int
			if err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM asaka_roles WHERE id IN ($1, $2)`, roles["editor"], roles[superRole]).Scan(&count); err != nil || count != 2 {
				t.Fatalf("bulk deleted protected roles: count=%d err=%v", count, err)
			}
			for _, locale := range []struct{ lang, message string }{
				{"en", "The super admin role key cannot be changed."},
				{"ja", "super admin の role key は変えられません。"},
				{"ar", "لا يمكن تغيير مفتاح دور المشرف الأعلى."},
			} {
				c.WithCookie("asaka_lang", locale.lang).PutJSON(base, map[string]any{
					"name": "renamed", "label": "Owner", "permissions_json": "{}",
				}).AssertUnprocessable().AssertInvalidMessage("name", locale.message)
			}
			c.PutJSON(base, map[string]any{"name": superRole, "label": "Owner", "permissions_json": `{"users":{"view":true}}`}).AssertStatus(302)
			var name, label, permissions string
			if err := db.From(ctx).QueryRowContext(ctx, `SELECT name, label, permissions_json FROM asaka_roles WHERE id = $1`, roles[superRole]).Scan(&name, &label, &permissions); err != nil {
				t.Fatal(err)
			}
			if name != superRole || label != "Owner" || permissions != `{"users":{"view":true}}` {
				t.Fatalf("unexpected saved role: %s %s %s", name, label, permissions)
			}
			c.DeleteJSON(fmt.Sprintf("/admin/roles/%d", roles["editor"]), nil).AssertStatus(302)
			c.PostJSON("/admin/roles/bulk-delete", map[string]any{"ids": []int64{roles["viewer"]}}).AssertStatus(302)
			if err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM asaka_roles WHERE id IN ($1, $2)`, roles["editor"], roles["viewer"]).Scan(&count); err != nil || count != 0 {
				t.Fatalf("ordinary roles were not deleted: count=%d err=%v", count, err)
			}
		})
	}
}

func TestUserRolesDuplicateAndOptionsUpdatePolicy(t *testing.T) {
	c, _, roles := userRolesApp(t, "super_admin")
	c = c.WithHeader("X-User-ID", "super_admin")
	base := "/admin/users/42/related/roles"
	c.PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertCreated()
	for _, locale := range []struct{ lang, message string }{
		{"en", "This role is already assigned."},
		{"ja", "この role はすでに付いています。"},
		{"ar", "هذا الدور معيّن بالفعل."},
	} {
		c.WithCookie("asaka_lang", locale.lang).PostJSON(base+"/attach", map[string]any{"related_id": roles["editor"]}).AssertUnprocessable().AssertJSONPath("error", locale.message)
	}
	c.WithHeader("X-Deny-Update", "1").Get(base + "/attachable").AssertForbidden()
}

func TestUserRolesDeletedUsersDoNotCount(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin")
	for _, id := range []string{"42", "43"} {
		if err := asaka.AssignRole(ctx, id, roles["super_admin"]); err != nil {
			t.Fatal(err)
		}
	}
	c = c.WithoutRedirects().WithHeader("X-User-ID", "42")
	c.DeleteJSON("/admin/users/43", nil).AssertStatus(302)
	if userRoleCount(t, ctx, "43", roles["super_admin"]) != 0 {
		t.Fatal("deleted user's pivot remains")
	}
	c.DeleteJSON(fmt.Sprintf("/admin/users/42/related/roles/detach/%d", roles["super_admin"]), nil).AssertUnprocessable()
	c.DeleteJSON("/admin/users/42", nil).AssertUnprocessable()
	c.PostJSON("/admin/users/bulk-delete", map[string]any{"ids": []int64{42}}).AssertStatus(302)
	var count int
	if err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM p4_customers WHERE id = 42`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("last user deleted: %d, %v", count, err)
	}
}

func TestUserRolesBulkCannotDeleteAllSuperAdmins(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin")
	for _, id := range []string{"42", "43"} {
		if err := asaka.AssignRole(ctx, id, roles["super_admin"]); err != nil {
			t.Fatal(err)
		}
	}
	c.WithoutRedirects().WithHeader("X-User-ID", "42").PostJSON("/admin/users/bulk-delete", map[string]any{"ids": []int64{42, 43}}).AssertStatus(302)
	for _, id := range []string{"42", "43"} {
		if userRoleCount(t, ctx, id, roles["super_admin"]) != 1 {
			t.Fatal("bulk removed an assignment")
		}
	}
}

func TestUserRolesManualRolesResourceProtection(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			c, _, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
				res := asaka.BuildRolesResource()
				if before {
					p.Register(res)
				}
				p.WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User-ID") }})
				if !before {
					p.Register(res)
				}
			})
			c.WithHeader("X-User-ID", "super_admin").DeleteJSON(fmt.Sprintf("/admin/roles/%d", roles["super_admin"]), nil).AssertForbidden()
		})
	}
}

func TestUserRolesCannotPromoteRoleKey(t *testing.T) {
	c, ctx, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
		p.Register(asaka.BuildRolesResource())
	})
	conn := db.From(ctx)
	// Keep authentication on an ordinary role after removing the reserved row.
	if _, err := conn.ExecContext(ctx, `UPDATE asaka_roles SET permissions_json = '{"roles":{"view":true,"update":true,"create":true}}' WHERE id = $1`, roles["manager"]); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM asaka_user_roles WHERE role_id = $1`, roles["super_admin"]); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM asaka_roles WHERE id = $1`, roles["super_admin"]); err != nil {
		t.Fatal(err)
	}
	c = c.WithHeader("X-User-ID", "manager")
	for _, name := range []string{"super_admin", "super_admin "} {
		data := map[string]any{"name": name, "label": "Owner", "permissions_json": "{}"}
		c.PostJSON("/admin/roles", data).AssertUnprocessable().AssertInvalidMessage("name", "Only a super admin can create or rename a role to the super admin role key.")
		c.PutJSON(fmt.Sprintf("/admin/roles/%d", roles["manager"]), data).AssertUnprocessable().AssertInvalidMessage("name", "Only a super admin can create or rename a role to the super admin role key.")
		c.PatchJSON(fmt.Sprintf("/admin/roles/%d/inline", roles["manager"]), map[string]any{"field": "name", "value": name}).AssertUnprocessable().AssertInvalidMessage("name", "Only a super admin can create or rename a role to the super admin role key.")
	}
}

type UserRolesSoftMember struct {
	ID        string `db:",uuid"`
	Name      string
	DeletedAt *time.Time
	UpdatedAt *time.Time
}

func (UserRolesSoftMember) TableName() string { return "user_roles_uuid_members" }

func TestUserRolesSoftDeleteAndForceDelete(t *testing.T) {
	for _, modelBacked := range []bool{false, true} {
		t.Run(fmt.Sprint(modelBacked), func(t *testing.T) {
			c, ctx, roles := userRolesApp(t, "super_admin", func(p *asaka.Panel) {
				p.Resources[0].SoftDeletes = true
				if modelBacked {
					p.Resources[0].Model = asaka.Model[UserRolesSoftMember]()
					p.Resources[0].Table = "user_roles_uuid_members"
					p.Resources[0].Columns = []asaka.Column{asaka.TextColumn("name", "Name")}
				}
			})
			table := "p4_customers"
			if modelBacked {
				table = "user_roles_uuid_members"
				if _, err := db.From(ctx).ExecContext(ctx, `CREATE TABLE user_roles_uuid_members (id TEXT PRIMARY KEY, name TEXT, deleted_at DATETIME, updated_at DATETIME)`); err != nil {
					t.Fatal(err)
				}
				if _, err := db.From(ctx).ExecContext(ctx, `INSERT INTO user_roles_uuid_members (id, name) VALUES ('42', 'A'), ('43', 'B')`); err != nil {
					t.Fatal(err)
				}
			} else if _, err := db.From(ctx).ExecContext(ctx, `ALTER TABLE p4_customers ADD COLUMN deleted_at DATETIME`); err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"42", "43"} {
				if err := asaka.AssignRole(ctx, id, roles["super_admin"]); err != nil {
					t.Fatal(err)
				}
			}
			c = c.WithoutRedirects().WithHeader("X-User-ID", "super_admin")
			c.DeleteJSON("/admin/users/43", nil).AssertStatus(302)
			if userRoleCount(t, ctx, "43", roles["super_admin"]) != 1 {
				t.Fatal("soft delete removed pivot")
			}
			c.DeleteJSON("/admin/users/_api/force-delete/43", nil).AssertStatus(302)
			if userRoleCount(t, ctx, "43", roles["super_admin"]) != 0 {
				t.Fatal("force delete left pivot")
			}
			c.DeleteJSON("/admin/users/42", nil).AssertStatus(302)
			c.DeleteJSON("/admin/users/_api/force-delete/42", nil).AssertUnprocessable()
			var count int
			if err := db.From(ctx).QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id = '42'`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("last super admin removed: %d, %v", count, err)
			}
		})
	}
}

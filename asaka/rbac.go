package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"go.laravel.com/db"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

const defaultSuperAdminRole = "super_admin"

// RBACConfig configures opt-in Filament Shield-style role-based access control.
// When Enabled is false (the default), RBAC performs zero database queries and
// imposes zero overhead on panel requests.
type RBACConfig struct {
	Enabled               bool
	SuperAdminRole        string                    // defaults to "super_admin"
	RegisterRolesResource bool                      // true registers Access Control › Roles; defaults to false
	ResolveUserID         func(*web.Request) string // falls back to Auth CurrentUser ID if nil
}

func (c *RBACConfig) superAdminRole() string {
	if c != nil && strings.TrimSpace(c.SuperAdminRole) != "" {
		return strings.TrimSpace(c.SuperAdminRole)
	}
	return defaultSuperAdminRole
}

// RolePermissions maps resource slugs (or "*") to ability flags ("view", "create",
// "update", "delete", or "*").
// Example: {"orders": {"view": true, "create": true, "update": false, "delete": false}}
type RolePermissions map[string]map[string]bool

var rbacTablesMu sync.Mutex

func rbacTablesExist(ctx context.Context, conn *db.DB) bool {
	if dialectOf(conn) != DialectPostgres {
		// to_regclass is PostgreSQL's. A probe on the other databases never runs
		// DDL, which on MySQL would commit the caller's transaction.
		for _, table := range []string{"asaka_roles", "asaka_user_roles"} {
			rows, err := conn.QueryContext(ctx, `SELECT 1 FROM `+dialectOf(conn).QuoteIdent(table)+` WHERE 1=0`)
			if err != nil {
				return false
			}
			_ = rows.Close()
		}
		return true
	}
	var rolesReg, userRolesReg *string
	err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_roles'), to_regclass('asaka_user_roles')`).Scan(&rolesReg, &userRolesReg)
	return err == nil && rolesReg != nil && *rolesReg != "" && userRolesReg != nil && *userRolesReg != ""
}

func ensureRBACTables(ctx context.Context, conn *db.DB) error {
	if conn == nil {
		return fmt.Errorf("asaka rbac: database connection is nil")
	}
	if rbacTablesExist(ctx, conn) {
		return nil
	}

	rbacTablesMu.Lock()
	defer rbacTablesMu.Unlock()
	if rbacTablesExist(ctx, conn) {
		return nil
	}

	// Use the same dialect-specific DDL as the package migration.
	labels := []string{"create asaka_roles table", "create asaka_user_roles table", "create asaka_user_roles index"}
	for i, stmt := range rbacDDL(dialectOf(conn)) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("asaka rbac: %s: %w", labels[i], err)
		}
	}
	return nil
}

// rbacDDL defines the opt-in role tables for runtime setup and migrations.
func rbacDDL(d Dialect) []string {
	if d == DialectMySQL {
		return []string{`
			CREATE TABLE IF NOT EXISTS ` + "`asaka_roles`" + ` (
				` + "`id`" + ` BIGINT AUTO_INCREMENT PRIMARY KEY,
				` + "`name`" + ` VARCHAR(191) NOT NULL UNIQUE,
				` + "`label`" + ` VARCHAR(255) NOT NULL,
				` + "`permissions_json`" + ` JSON NOT NULL,
				` + "`created_at`" + ` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				` + "`updated_at`" + ` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6)
			)
		`, `
			CREATE TABLE IF NOT EXISTS ` + "`asaka_user_roles`" + ` (
				` + "`id`" + ` BIGINT AUTO_INCREMENT PRIMARY KEY,
				` + "`user_id`" + ` VARCHAR(191) NOT NULL,
				` + "`role_id`" + ` BIGINT NOT NULL,
				` + "`created_at`" + ` DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
				UNIQUE KEY ` + "`asaka_user_roles_user_id_role_id`" + ` (` + "`user_id`, `role_id`" + `),
				INDEX ` + "`idx_asaka_user_roles_user_id`" + ` (` + "`user_id`" + `),
				FOREIGN KEY (` + "`role_id`" + `) REFERENCES ` + "`asaka_roles`(`id`)" + ` ON DELETE CASCADE
			)
		`}
	}
	stmts := []string{`
		CREATE TABLE IF NOT EXISTS "asaka_roles" (
			"id" BIGSERIAL PRIMARY KEY,
			"name" TEXT UNIQUE NOT NULL,
			"label" TEXT NOT NULL,
			"permissions_json" JSONB NOT NULL DEFAULT '{}'::jsonb,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			"updated_at" TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`, `
		CREATE TABLE IF NOT EXISTS "asaka_user_roles" (
			"id" BIGSERIAL PRIMARY KEY,
			"user_id" TEXT NOT NULL,
			"role_id" BIGINT NOT NULL REFERENCES "asaka_roles"("id") ON DELETE CASCADE,
			"created_at" TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE("user_id", "role_id")
		)
	`, `
		CREATE INDEX IF NOT EXISTS "idx_asaka_user_roles_user_id"
		ON "asaka_user_roles" ("user_id")
	`}
	for i, stmt := range stmts {
		if d.IsSQLite() {
			// SQLite defaults accept a literal without PostgreSQL's JSON cast.
			stmt = strings.ReplaceAll(stmt, "'{}'::jsonb", "'{}'")
		}
		stmts[i] = d.RewriteSQL(stmt)
	}
	return stmts
}

// evaluateRBACPermissions is a pure permission evaluator.
// It returns true if any role matches superAdminRole, or if any role grants the
// requested resourceSlug + ability directly or via "*" wildcards.
func evaluateRBACPermissions(roleNames []string, permMaps []RolePermissions, superAdminRole, resourceSlug, ability string) bool {
	superRole := strings.TrimSpace(superAdminRole)
	if superRole == "" {
		superRole = defaultSuperAdminRole
	}

	for _, name := range roleNames {
		if strings.TrimSpace(name) == superRole {
			return true
		}
	}

	if resourceSlug == "" || ability == "" {
		return false
	}

	for _, perms := range permMaps {
		if perms == nil {
			continue
		}
		if perms[resourceSlug][ability] ||
			perms["*"][ability] ||
			perms[resourceSlug]["*"] ||
			perms["*"]["*"] {
			return true
		}
	}

	return false
}

// EnsureRole creates or updates a named role in asaka_roles and returns its ID.
func EnsureRole(ctx context.Context, name, label string, perms RolePermissions) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, fmt.Errorf("asaka rbac: role name is required")
	}
	label = strings.TrimSpace(label)
	if label == "" {
		label = name
	}

	conn := db.From(ctx)
	if conn == nil {
		return 0, fmt.Errorf("asaka rbac: database connection is nil")
	}
	if err := ensureRBACTables(ctx, conn); err != nil {
		return 0, err
	}

	if perms == nil {
		perms = RolePermissions{}
	}
	rawJSON, err := json.Marshal(perms)
	if err != nil {
		return 0, fmt.Errorf("asaka rbac: marshal permissions: %w", err)
	}

	d := dialectOf(conn)
	q := `INSERT INTO "asaka_roles" ("name", "label", "permissions_json", "created_at", "updated_at")
        VALUES ($1, $2, $3::jsonb, NOW(), NOW())`
	if d.IsMySQL() {
		// LAST_INSERT_ID also returns the existing ID when this is an update.
		q += ` ON DUPLICATE KEY UPDATE "id" = LAST_INSERT_ID("id"),
            "label" = VALUES("label"), "permissions_json" = VALUES("permissions_json"), "updated_at" = NOW()`
	} else {
		q += ` ON CONFLICT ("name") DO UPDATE SET "label" = EXCLUDED."label",
            "permissions_json" = EXCLUDED."permissions_json", "updated_at" = NOW()`
	}
	id, err := insertReturningID(ctx, conn, d, q, name, label, string(rawJSON))
	if err != nil {
		return 0, fmt.Errorf("asaka rbac: upsert role %q: %w", name, err)
	}
	return id, nil
}

// AssignRole attaches a role to a user in asaka_user_roles idempotently.
func AssignRole(ctx context.Context, userID string, roleID int64) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return fmt.Errorf("asaka rbac: userID is required")
	}
	if roleID <= 0 {
		return fmt.Errorf("asaka rbac: roleID must be positive")
	}

	conn := db.From(ctx)
	if conn == nil {
		return fmt.Errorf("asaka rbac: database connection is nil")
	}
	if err := ensureRBACTables(ctx, conn); err != nil {
		return err
	}

	d := dialectOf(conn)
	q := `INSERT INTO "asaka_user_roles" ("user_id", "role_id", "created_at") VALUES ($1, $2, NOW())`
	if d.IsMySQL() {
		q += ` ON DUPLICATE KEY UPDATE "role_id" = VALUES("role_id")`
	} else {
		q += ` ON CONFLICT ("user_id", "role_id") DO NOTHING`
	}
	q, args := d.RewriteSQLWithArgs(q, userID, roleID)
	if _, err := conn.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("asaka rbac: assign role %d to user %q: %w", roleID, userID, err)
	}
	return nil
}

func resolveRBACUserID(p *Panel, cfg *RBACConfig, r *web.Request) string {
	if r == nil {
		return ""
	}
	if cfg != nil && cfg.ResolveUserID != nil {
		return strings.TrimSpace(cfg.ResolveUserID(r))
	}
	if p != nil {
		if p.accounts != nil {
			if u := p.accounts.user(r); u != nil {
				return fmt.Sprint(u["id"])
			}
			return ""
		}
		if u := p.CurrentUser(r); u != nil && u.ID > 0 {
			return strconv.FormatInt(u.ID, 10)
		}
	}
	return ""
}

func loadUserRBACRoles(ctx context.Context, conn *db.DB, userID string) ([]string, []RolePermissions, error) {
	if conn == nil || strings.TrimSpace(userID) == "" {
		return nil, nil, nil
	}
	if err := ensureRBACTables(ctx, conn); err != nil {
		return nil, nil, err
	}

	q, args := dialectOf(conn).RewriteSQLWithArgs(`
        SELECT r."name", r."permissions_json"::text
        FROM "asaka_user_roles" ur
        INNER JOIN "asaka_roles" r ON r."id" = ur."role_id"
        WHERE ur."user_id" = $1`, userID)
	rows, err := conn.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("asaka rbac: query user roles: %w", err)
	}
	defer rows.Close()

	var (
		roleNames []string
		permMaps  []RolePermissions
	)
	for rows.Next() {
		var (
			roleName string
			rawPerms string
		)
		if err := rows.Scan(&roleName, &rawPerms); err != nil {
			return nil, nil, fmt.Errorf("asaka rbac: scan user role: %w", err)
		}
		roleNames = append(roleNames, roleName)

		var perms RolePermissions
		if trimmed := strings.TrimSpace(rawPerms); trimmed != "" {
			if err := json.Unmarshal([]byte(trimmed), &perms); err == nil && perms != nil {
				permMaps = append(permMaps, perms)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("asaka rbac: iterate user roles: %w", err)
	}

	return roleNames, permMaps, nil
}

func checkRBACPermission(p *Panel, cfg *RBACConfig, r *web.Request, resourceSlug, ability string) bool {
	if cfg == nil || !cfg.Enabled {
		return true
	}
	userID := resolveRBACUserID(p, cfg, r)
	if userID == "" {
		return false
	}

	ctx := context.Background()
	if r != nil {
		ctx = r
	}
	qctx, cancel := p.queryCtx(ctx)
	defer cancel()

	roleNames, permMaps, err := loadUserRBACRoles(qctx, db.From(r), userID)
	if err != nil {
		return false
	}
	if resourceSlug == "roles" {
		// Wildcard "*" resource grants must not implicitly grant control over RBAC roles.
		for i, perms := range permMaps {
			if perms == nil || perms["*"] == nil {
				continue
			}
			cloned := make(RolePermissions, len(perms))
			for k, v := range perms {
				if k != "*" {
					cloned[k] = v
				}
			}
			permMaps[i] = cloned
		}
	}
	return evaluateRBACPermissions(roleNames, permMaps, cfg.superAdminRole(), resourceSlug, ability)
}

func applyRBACPolicy(p *Panel, cfg *RBACConfig, res *Resource) {
	if cfg == nil || !cfg.Enabled || res == nil {
		return
	}

	slug := res.Slug
	prevView := res.Policy.CanView
	prevCreate := res.Policy.CanCreate
	prevUpdate := res.Policy.CanUpdate
	prevDelete := res.Policy.CanDelete

	res.Policy.CanView = func(r *web.Request) bool {
		if !checkRBACPermission(p, cfg, r, slug, "view") {
			return false
		}
		if prevView != nil {
			return prevView(r)
		}
		return true
	}
	res.Policy.CanCreate = func(r *web.Request) bool {
		if !checkRBACPermission(p, cfg, r, slug, "create") {
			return false
		}
		if prevCreate != nil {
			return prevCreate(r)
		}
		return true
	}
	res.Policy.CanUpdate = func(r *web.Request) bool {
		if !checkRBACPermission(p, cfg, r, slug, "update") {
			return false
		}
		if prevUpdate != nil {
			return prevUpdate(r)
		}
		return true
	}
	res.Policy.CanDelete = func(r *web.Request) bool {
		if !checkRBACPermission(p, cfg, r, slug, "delete") {
			return false
		}
		if prevDelete != nil {
			return prevDelete(r)
		}
		return true
	}
}

// systemRoleAbilities are the abilities SystemPages checks beyond view (see
// system_pages.go); PermissionMatrixField.tsx keeps the same list.
var systemRoleAbilities = map[string][]string{
	"system.workflows": {"cancel", "retry"},
	"system.jobs":      {"retry", "forget", "payload"},
	"system.features":  {"update"},
	"system.security":  {},
}

func roleAbilityAllowed(slug, ability string) bool {
	if slug == "system.security" {
		return ability == "view" || ability == "*"
	}
	switch ability {
	case "view", "create", "update", "delete", "*":
		return true
	}
	return slices.Contains(systemRoleAbilities[slug], ability)
}

func validateRolePermissionsJSON(val any) string {
	return validateRolePermissionsIn(translator{}, val)
}

func validateRolePermissionsIn(t translator, val any) string {
	if val == nil {
		return ""
	}
	var raw []byte
	if v, ok := val.(string); ok {
		if strings.TrimSpace(v) == "" {
			return ""
		}
		raw = []byte(v)
	} else {
		var err error
		raw, err = json.Marshal(val)
		if err != nil {
			return t.T("permissionJSONInvalid")
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed == nil {
		return t.T("permissionJSONShape")
	}
	for slug, value := range parsed {
		abilities, ok := value.(map[string]any)
		if !ok {
			return t.T("permissionJSONShape")
		}
		for ability, grant := range abilities {
			if !roleAbilityAllowed(slug, ability) {
				if extra := systemRoleAbilities[slug]; len(extra) > 0 {
					return t.T("permissionAbilityUnknownSystem", "ability", ability, "slug", slug, "extra", strings.Join(extra, ", "))
				}
				return t.T("permissionAbilityUnknown", "ability", ability, "slug", slug)
			}
			if _, ok := grant.(bool); !ok {
				return t.T("permissionJSONShape")
			}
		}
	}
	return ""
}

func normalizeRolePermissionsPayload(data map[string]any) map[string]any {
	if data == nil {
		return data
	}
	raw, exists := data["permissions_json"]
	if !exists || raw == nil {
		data["permissions_json"] = "{}"
		return data
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
		data["permissions_json"] = "{}"
	}
	return data
}

// BuildRolesResource returns a ready-to-mount Resource for managing RBAC roles
// and their JSON permission matrices in the admin panel.
func BuildRolesResource() *Resource {
	return &Resource{
		Slug:          "roles",
		Table:         "asaka_roles",
		Label:         "Roles",
		SingularLabel: "Role",
		Group:         "Access Control",
		Icon:          "shield",
		SkipTenant:    true,
		DefaultSort:   "id",
		DefaultDir:    "asc",
		PerPage:       25,
		Columns: []Column{
			TextColumn("name", "Role Key").MakeSortable().MakeSearchable().MakeCopyable(),
			TextColumn("label", "Display Name").MakeSortable().MakeSearchable(),
			DateColumn("updated_at", "Updated At").MakeSortable(),
		},
		Fields: []Field{
			TextInput("name", "Role Key").
				MakeRequired().
				MakeUnique().
				WithPlaceholder("e.g. editor").
				WithHelperText("Unique machine identifier (use super_admin for unrestricted access)."),
			TextInput("label", "Display Name").
				MakeRequired().
				WithPlaceholder("e.g. Content Editor"),
			PermissionMatrixInput("permissions_json", "Permissions").
				WithDefault("{}").
				WithHelperText("Choose resource permissions in the table, or switch to JSON. All resources excludes Roles; permissions for other panels are kept.").
				WithValidator(validateRolePermissionsJSON),
		},
		Hooks: ResourceHooks{
			BeforeCreate: func(_ context.Context, data map[string]any) (map[string]any, error) {
				return normalizeRolePermissionsPayload(data), nil
			},
			BeforeUpdate: func(_ context.Context, _ int64, data map[string]any) (map[string]any, error) {
				return normalizeRolePermissionsPayload(data), nil
			},
		},
	}
}

const superAdminRoleWriteForbidden = "Only a super admin can create or rename a role to the super admin role key."

func (p *Panel) protectSuperAdminRole(res *Resource) {
	if res.superAdminProtected || res.Table != "asaka_roles" {
		return
	}
	res.superAdminProtected = true
	previousDelete := res.Policy.CanDeleteRecord
	res.Policy.CanDeleteRecord = func(r *web.Request, record map[string]any) bool {
		return strings.TrimSpace(fmt.Sprint(record["name"])) != p.RBAC.superAdminRole() && (previousDelete == nil || previousDelete(r, record))
	}
	validate := func(ctx context.Context, data map[string]any) error {
		if name, present := data["name"]; present && strings.TrimSpace(fmt.Sprint(name)) == p.RBAC.superAdminRole() {
			r, ok := ctx.(*web.Request)
			if !ok || !p.isUserRolesSuperAdmin(r) {
				return &web.InputError{Fields: validation.Errors{{Field: "name", Messages: []string{p.tr(ctx).T(superAdminRoleWriteForbidden)}}}}
			}
		}
		return nil
	}
	beforeCreate := res.Hooks.BeforeCreate
	res.Hooks.BeforeCreate = func(ctx context.Context, data map[string]any) (map[string]any, error) {
		var err error
		if beforeCreate != nil {
			data, err = beforeCreate(ctx, data)
			if err != nil {
				return nil, err
			}
		}
		return data, validate(ctx, data)
	}
	beforeUpdate := res.Hooks.BeforeUpdate
	res.Hooks.BeforeUpdate = func(ctx context.Context, id int64, data map[string]any) (map[string]any, error) {
		var err error
		if beforeUpdate != nil {
			data, err = beforeUpdate(ctx, id, data)
			if err != nil {
				return nil, err
			}
		}
		if name, present := data["name"]; present {
			q, args := p.Dialect.RewriteSQLWithArgs(`SELECT "name" FROM "asaka_roles" WHERE "id" = $1`, id)
			var current string
			if err := db.From(ctx).QueryRowContext(ctx, q, args...).Scan(&current); err != nil {
				return nil, err
			}
			if strings.TrimSpace(current) == p.RBAC.superAdminRole() && strings.TrimSpace(fmt.Sprint(name)) != strings.TrimSpace(current) {
				return nil, &web.InputError{Fields: validation.Errors{{Field: "name", Messages: []string{p.tr(ctx).T("superAdminRoleKeyImmutable")}}}}
			}
		}
		return data, validate(ctx, data)
	}
}

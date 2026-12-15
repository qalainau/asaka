package asaka

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// UserRolesTab manages a user's RBAC role assignments on their Resource.
func UserRolesTab() RelationTab {
	return RelationTab{
		Slug: "roles", Label: "Roles", Type: "belongs_to_many",
		Table: "asaka_roles", PivotTable: "asaka_user_roles",
		ParentPivotKey: "user_id", RelatedPivotKey: "role_id", TitleColumn: "label",
		Columns:   []Column{TextColumn("name", "Role Key"), TextColumn("label", "Display Name")},
		CanAttach: true, CanDetach: true, userRoles: true,
	}
}

func (rt RelationTab) pivotParentKey(key any) any {
	if rt.userRoles {
		return fmt.Sprint(sqlKey(key))
	}
	return sqlKey(key)
}

func (p *Panel) userRolesErrors() []error {
	if p.RBAC != nil && p.RBAC.Enabled {
		return nil
	}
	var errs []error
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for _, rel := range res.Relations {
			if rel.userRoles {
				errs = append(errs, fmt.Errorf("asaka: resource %q uses UserRolesTab but the panel has no WithRBAC configuration", res.Slug))
			}
		}
	}
	return errs
}

func (p *Panel) canManageUserRoles(r *web.Request) bool {
	return p.RBAC != nil && p.RBAC.Enabled && checkRBACPermission(p, p.RBAC, r, "roles", "update")
}

func (p *Panel) isUserRolesSuperAdmin(r *web.Request) bool {
	if p.RBAC == nil || !p.RBAC.Enabled {
		return false
	}
	ctx, cancel := p.queryCtx(r)
	defer cancel()
	roles, _, err := loadUserRBACRoles(ctx, db.From(r), resolveRBACUserID(p, p.RBAC, r))
	return err == nil && evaluateRBACPermissions(roles, nil, p.RBAC.superAdminRole(), "", "")
}

func (p *Panel) authorizeUserRole(r *web.Request, roleKey any) *web.Response {
	q, args := p.Dialect.RewriteSQLWithArgs(`SELECT "name" FROM "asaka_roles" WHERE "id" = $1`, sqlKey(roleKey))
	var name string
	if err := db.From(r).QueryRowContext(r, q, args...).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return web.Abort(http.StatusNotFound)
		}
		return web.Fail(err)
	}
	if strings.TrimSpace(name) == p.RBAC.superAdminRole() && !p.isUserRolesSuperAdmin(r) {
		return web.Abort(http.StatusForbidden)
	}
	return nil
}

var errLastSuperAdmin = errors.New("At least one user must keep the super admin role.")
var errSuperAdminForbidden = errors.New("only a super admin may change super admin assignments")

func (p *Panel) detachUserRole(r *web.Request, res *Resource, parentKey, roleKey any) *web.Response {
	superAdmin := p.isUserRolesSuperAdmin(r)
	err := db.Transaction(r, func(ctx context.Context) error {
		conn := db.From(ctx)
		q := `SELECT "name" FROM "asaka_roles" WHERE "id" = $1`
		// Lock the shared role row before reading assignments so concurrent
		// removals of different users serialize. SQLite uses BEGIN IMMEDIATE.
		if !p.Dialect.IsSQLite() {
			q += " FOR UPDATE"
		}
		q, args := p.Dialect.RewriteSQLWithArgs(q, sqlKey(roleKey))
		var name string
		if err := conn.QueryRowContext(ctx, q, args...).Scan(&name); err != nil {
			return err
		}
		if strings.TrimSpace(name) == p.RBAC.superAdminRole() {
			if !superAdmin {
				return errSuperAdminForbidden
			}
			q = `SELECT ur."user_id" FROM "asaka_user_roles" ur WHERE ur."role_id" = $1 AND ` + p.existingRoleUser(res)
			if !p.Dialect.IsSQLite() {
				// A locking read also sees the latest committed rows on MySQL.
				q += " FOR UPDATE"
			}
			q, args = p.Dialect.RewriteSQLWithArgs(q, sqlKey(roleKey))
			rows, err := conn.QueryContext(ctx, q, args...)
			if err != nil {
				return err
			}
			remaining := 0
			for rows.Next() {
				var userID string
				if err := rows.Scan(&userID); err != nil {
					rows.Close()
					return err
				}
				if userID != fmt.Sprint(sqlKey(parentKey)) {
					remaining++
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if remaining == 0 {
				return errLastSuperAdmin
			}
		}
		q, args = p.Dialect.RewriteSQLWithArgs(`DELETE FROM "asaka_user_roles" WHERE "user_id" = $1 AND "role_id" = $2`, fmt.Sprint(sqlKey(parentKey)), sqlKey(roleKey))
		_, err := conn.ExecContext(ctx, q, args...)
		return err
	})
	switch {
	case errors.Is(err, errLastSuperAdmin):
		return web.JSON(map[string]any{"error": p.tr(r).T(errLastSuperAdmin.Error())}).WithStatus(http.StatusUnprocessableEntity)
	case errors.Is(err, errSuperAdminForbidden):
		return web.Abort(http.StatusForbidden)
	case errors.Is(err, sql.ErrNoRows):
		return web.Abort(http.StatusNotFound)
	case err != nil:
		return web.Fail(err)
	default:
		return nil
	}
}

func (p *Panel) existingRoleUser(res *Resource) string {
	match := p.Dialect.CastText(`u."id"`) + ` = ur."user_id"`
	if p.Dialect.IsMySQL() {
		// CAST(... AS CHAR) takes the connection's collation, which may differ
		// from the column's; keys are ASCII, so compare the bytes.
		match = `CAST(u."id" AS BINARY) = CAST(ur."user_id" AS BINARY)`
	}
	return `EXISTS (SELECT 1 FROM ` + p.Dialect.QuoteIdent(res.Table) + ` u WHERE ` + match + `)`
}

func hasUserRoles(res *Resource) bool {
	for _, rel := range res.Relations {
		if rel.userRoles {
			return true
		}
	}
	return false
}

type lastSuperAdminUser struct{ key any }

func (e *lastSuperAdminUser) Error() string   { return errLastSuperAdmin.Error() }
func (e *lastSuperAdminUser) StatusCode() int { return http.StatusUnprocessableEntity }

// Lock the shared role rows before counting users, just as detaching a role does.
func (p *Panel) deleteRoleUsers(ctx context.Context, res *Resource, keys []any, hard bool, remove func(context.Context) error) error {
	if !hard || !hasUserRoles(res) || p.RBAC == nil || !p.RBAC.Enabled {
		return db.Transaction(ctx, remove)
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		q := `SELECT "id" FROM "asaka_roles" WHERE TRIM("name") = $1 ORDER BY "id"`
		if !p.Dialect.IsSQLite() {
			q += " FOR UPDATE"
		}
		q, args := p.Dialect.RewriteSQLWithArgs(q, p.RBAC.superAdminRole())
		rows, err := db.From(ctx).QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		var roles []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			roles = append(roles, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		selected := map[string]any{}
		for _, key := range keys {
			selected[fmt.Sprint(sqlKey(key))] = key
		}
		remaining := false
		var assigned any
		for _, role := range roles {
			q = `SELECT ur."user_id" FROM "asaka_user_roles" ur WHERE ur."role_id" = $1 AND ` + p.existingRoleUser(res)
			if !p.Dialect.IsSQLite() {
				q += " FOR UPDATE"
			}
			q, args = p.Dialect.RewriteSQLWithArgs(q, role)
			rows, err = db.From(ctx).QueryContext(ctx, q, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				if key, ok := selected[id]; ok {
					assigned = key
				} else {
					remaining = true
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		if assigned != nil && !remaining {
			return &lastSuperAdminUser{key: assigned}
		}
		if err := remove(ctx); err != nil {
			return err
		}
		for id := range selected {
			q, args = p.Dialect.RewriteSQLWithArgs(`DELETE FROM "asaka_user_roles" WHERE "user_id" = $1 AND NOT EXISTS (SELECT 1 FROM `+p.Dialect.QuoteIdent(res.Table)+` u WHERE `+p.Dialect.CastText(`u."id"`)+` = $2)`, id, id)
			if _, err := db.From(ctx).ExecContext(ctx, q, args...); err != nil {
				return err
			}
		}
		return nil
	})
}

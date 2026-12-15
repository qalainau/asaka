package asaka

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	sessionImpersonateTarget = "_asaka_impersonate_target"
	sessionImpersonateActor  = "_asaka_impersonate_actor"
)

// ImpersonationConfig configures admin user impersonation with mandatory
// authorization and audit-log attribution.
type ImpersonationConfig struct {
	Enabled bool
	// CanImpersonate decides whether the current authenticated request may
	// impersonate targetUserID. Required when Enabled is true.
	CanImpersonate func(r *web.Request, targetUserID string) bool
	// ResolveActorID returns the current real administrator's user ID.
	// When nil, Asaka falls back to panel notification/auth user ID resolution.
	ResolveActorID func(r *web.Request) string
	// OnStart optionally runs when impersonation begins (e.g. session sync).
	OnStart func(r *web.Request, actorID, targetID string) error
	// OnStop optionally runs when impersonation ends.
	OnStop func(r *web.Request, actorID, targetID string) error
}

// WithImpersonation enables audited user impersonation on the Panel.
func (p *Panel) WithImpersonation(cfg ImpersonationConfig) *Panel {
	copyCfg := cfg
	p.impersonation = &copyCfg
	return p
}

// ImpersonatingActor reports whether the current session is impersonating
// another user, returning (originalActorID, targetUserID, active).
func (p *Panel) ImpersonatingActor(r *web.Request) (string, string, bool) {
	if r == nil || r.Session() == nil {
		return "", "", false
	}
	target, _ := r.Session().Get(sessionImpersonateTarget).(string)
	actor, _ := r.Session().Get(sessionImpersonateActor).(string)
	target = strings.TrimSpace(target)
	actor = strings.TrimSpace(actor)
	if target == "" || actor == "" {
		return "", "", false
	}
	return actor, target, true
}

func (p *Panel) resolveImpersonationActorID(r *web.Request) string {
	if p.impersonation != nil && p.impersonation.ResolveActorID != nil {
		return strings.TrimSpace(p.impersonation.ResolveActorID(r))
	}
	if p.NotificationRecipient != nil {
		if id := strings.TrimSpace(p.NotificationRecipient(r)); id != "" {
			return id
		}
	}
	if p.RBAC.ResolveUserID != nil {
		if id := strings.TrimSpace(p.RBAC.ResolveUserID(r)); id != "" {
			return id
		}
	}
	if u := p.CurrentUser(r); u != nil && u.ID != 0 {
		return fmt.Sprintf("%d", u.ID)
	}
	return ""
}

func (p *Panel) handleImpersonateStart(r *web.Request) *web.Response {
	if p.impersonation == nil || !p.impersonation.Enabled || p.impersonation.CanImpersonate == nil {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	targetID := strings.TrimSpace(fmt.Sprint(payload["user_id"]))
	if payload["user_id"] == nil || targetID == "" {
		return web.JSON(map[string]any{"error": "user_id is required"}).WithStatus(http.StatusBadRequest)
	}
	actorID := p.resolveImpersonationActorID(r)
	if actorID == "" {
		return web.Abort(http.StatusForbidden)
	}
	if actorID == targetID {
		return web.JSON(map[string]any{"error": "cannot impersonate yourself"}).WithStatus(http.StatusUnprocessableEntity)
	}
	if !p.impersonation.CanImpersonate(r, targetID) {
		return web.Abort(http.StatusForbidden)
	}
	if p.impersonation.OnStart != nil {
		if err := p.impersonation.OnStart(r, actorID, targetID); err != nil {
			return web.Fail(err)
		}
	}
	r.Session().Put(sessionImpersonateActor, actorID)
	r.Session().Put(sessionImpersonateTarget, targetID)
	p.recordActivityKey(r, "impersonation", nil, "impersonate_started", fmt.Sprintf("Actor %s started impersonating user %s", actorID, targetID), nil)
	return web.JSON(map[string]any{
		"ok":              true,
		"impersonated_by": actorID,
		"target_user_id":  targetID,
	})
}

func (p *Panel) handleImpersonateStop(r *web.Request) *web.Response {
	if p.impersonation == nil || !p.impersonation.Enabled {
		return web.Abort(http.StatusNotFound)
	}
	actorID, targetID, active := p.ImpersonatingActor(r)
	if !active {
		return web.JSON(map[string]any{"ok": true, "active": false})
	}
	if p.impersonation.OnStop != nil {
		if err := p.impersonation.OnStop(r, actorID, targetID); err != nil {
			return web.Fail(err)
		}
	}
	r.Session().Forget(sessionImpersonateActor, sessionImpersonateTarget)
	p.recordActivityKey(r, "impersonation", nil, "impersonate_stopped", fmt.Sprintf("Actor %s stopped impersonating user %s", actorID, targetID), nil)
	return web.JSON(map[string]any{
		"ok":              true,
		"impersonated_by": actorID,
		"target_user_id":  targetID,
	})
}

// --- Permission Matrix ---

// PermissionMatrixRow describes the effective capabilities of one Role on one Resource.
type PermissionMatrixRow struct {
	Resource     string   `json:"resource"`
	Label        string   `json:"label"`
	Role         string   `json:"role"`
	View         bool     `json:"view"`
	Create       bool     `json:"create"`
	Update       bool     `json:"update"`
	Delete       bool     `json:"delete"`
	HasReadScope bool     `json:"has_read_scope"`
	HasApproval  bool     `json:"has_approval"`
	PeriodLock   bool     `json:"period_lock"`
	HiddenFields []string `json:"hidden_fields,omitempty"`
}

// PermissionMatrix is the full Resource x Role permission report for a Panel.
type PermissionMatrix struct {
	Panel string                `json:"panel"`
	Roles []string              `json:"roles"`
	Rows  []PermissionMatrixRow `json:"rows"`
}

type matrixRoleDef struct {
	Name        string
	Permissions RolePermissions
}

// BuildPermissionMatrix builds a complete Resource x Role permission matrix.
// When RBAC is enabled and roles exist in asaka_roles, every stored role is
// evaluated against every registered Resource. Otherwise a single "default"
// row per Resource summarizes Policy / Scope / Approval / PeriodLock metadata.
func (p *Panel) BuildPermissionMatrix(ctx context.Context) (*PermissionMatrix, error) {
	var roles []matrixRoleDef
	if p.RBAC.Enabled {
		conn := db.From(ctx)
		if conn != nil {
			d := dialectOf(conn)
			q, _ := d.RewriteSQLWithArgs(`SELECT "name", "permissions_json" FROM "asaka_roles" ORDER BY "name" ASC`)
			rows, err := conn.QueryContext(ctx, q)
			if err == nil {
				for rows.Next() {
					var name string
					var raw any
					if scanErr := rows.Scan(&name, &raw); scanErr == nil {
						roles = append(roles, matrixRoleDef{
							Name:        name,
							Permissions: decodeMatrixRolePermissions(raw),
						})
					}
				}
				_ = rows.Close()
			}
		}
	}

	out := &PermissionMatrix{Panel: p.Title}
	if len(roles) == 0 {
		out.Roles = []string{"default"}
		for _, res := range p.Resources {
			if res == nil {
				continue
			}
			out.Rows = append(out.Rows, PermissionMatrixRow{
				Resource:     res.Slug,
				Label:        res.Label,
				Role:         "default",
				View:         true,
				Create:       true,
				Update:       true,
				Delete:       true,
				HasReadScope: res.Policy.model != nil && res.Policy.model.scope != nil,
				HasApproval:  res.Approval != nil,
				PeriodLock:   res.PeriodLock != nil,
				HiddenFields: resourceConditionalFields(res),
			})
		}
		return out, nil
	}

	superRole := p.RBAC.SuperAdminRole
	if superRole == "" {
		superRole = "super_admin"
	}
	for _, rdef := range roles {
		out.Roles = append(out.Roles, rdef.Name)
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		condFields := resourceConditionalFields(res)
		for _, rdef := range roles {
			isSuper := rdef.Name == superRole
			check := func(ability string) bool {
				if isSuper {
					return true
				}
				if perms, ok := rdef.Permissions[res.Slug]; ok {
					if perms["*"] || perms[ability] {
						return true
					}
				}
				if res.Slug != "roles" {
					if wild, ok := rdef.Permissions["*"]; ok && (wild["*"] || wild[ability]) {
						return true
					}
				}
				return false
			}
			out.Rows = append(out.Rows, PermissionMatrixRow{
				Resource:     res.Slug,
				Label:        res.Label,
				Role:         rdef.Name,
				View:         check("view"),
				Create:       check("create"),
				Update:       check("update"),
				Delete:       check("delete"),
				HasReadScope: res.Policy.model != nil && res.Policy.model.scope != nil,
				HasApproval:  res.Approval != nil,
				PeriodLock:   res.PeriodLock != nil,
				HiddenFields: condFields,
			})
		}
	}
	return out, nil
}

func decodeMatrixRolePermissions(raw any) RolePermissions {
	out := RolePermissions{}
	var b []byte
	switch v := raw.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func resourceConditionalFields(res *Resource) []string {
	var names []string
	seen := map[string]bool{}
	for _, f := range res.EffectiveFields() {
		if (f.VisibleIf != nil || f.EditableIf != nil) && !seen[f.Name] {
			seen[f.Name] = true
			names = append(names, f.Name)
		}
	}
	slices.Sort(names)
	return names
}

// RenderPermissionMatrixMarkdown renders the PermissionMatrix as a Markdown
// table suitable for client specifications and acceptance documentation.
func (m *PermissionMatrix) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Permission Matrix: %s\n\n", m.Panel)
	b.WriteString("| Resource | Role | View | Create | Update | Delete | ReadScope | Approval | PeriodLock | Conditional Fields |\n")
	b.WriteString("| --- | --- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | --- |\n")
	mark := func(v bool) string {
		if v {
			return "Yes"
		}
		return "-"
	}
	for _, row := range m.Rows {
		fmt.Fprintf(&b, "| %s (`%s`) | `%s` | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			row.Label, row.Resource, row.Role,
			mark(row.View), mark(row.Create), mark(row.Update), mark(row.Delete),
			mark(row.HasReadScope), mark(row.HasApproval), mark(row.PeriodLock),
			strings.Join(row.HiddenFields, ", "),
		)
	}
	return b.String()
}

// CSV renders the PermissionMatrix as a UTF-8 CSV string.
func (m *PermissionMatrix) CSV() string {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"resource", "label", "role", "view", "create", "update", "delete", "has_read_scope", "has_approval", "period_lock", "conditional_fields"})
	yn := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}
	for _, row := range m.Rows {
		_ = w.Write([]string{
			row.Resource, row.Label, row.Role,
			yn(row.View), yn(row.Create), yn(row.Update), yn(row.Delete),
			yn(row.HasReadScope), yn(row.HasApproval), yn(row.PeriodLock),
			strings.Join(row.HiddenFields, ";"),
		})
	}
	w.Flush()
	return buf.String()
}

func (p *Panel) handlePermissionMatrix(r *web.Request) *web.Response {
	if p.RBAC.Enabled && !p.backupAuthorized(r) {
		return web.Abort(http.StatusForbidden)
	}
	matrix, err := p.BuildPermissionMatrix(r)
	if err != nil {
		return web.Fail(err)
	}
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format"))) {
	case "md", "markdown":
		return web.Text(matrix.Markdown()).
			WithHeader("Content-Type", "text/markdown; charset=utf-8").
			WithHeader("Content-Disposition", `attachment; filename="permission-matrix.md"`)
	case "csv":
		return web.Text(matrix.CSV()).
			WithHeader("Content-Type", "text/csv; charset=utf-8").
			WithHeader("Content-Disposition", `attachment; filename="permission-matrix.csv"`)
	default:
		return web.JSON(matrix)
	}
}

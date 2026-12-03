package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"go.laravel.com/web"
)

// TenantOption represents a selectable tenant in the sidebar Tenant Switcher.
type TenantOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug,omitempty"`
}

// TenantConfig configures Filament-style Multi-Tenancy UI (Tenant Switcher + optional Tenant creation).
type TenantConfig struct {
	Label        string // e.g. "Workspace", "Team", "Organization"
	ListTenants  func(ctx context.Context) ([]TenantOption, error)
	CreateTenant func(ctx context.Context, name string) (*TenantOption, error)
}

func (p *Panel) tenantSessionKey() string {
	return "asaka_tenant_id_" + p.idKey()
}

// SelectedTenantID returns the tenant ID stored in the session (if any).
func (p *Panel) SelectedTenantID(r *web.Request) (string, bool) {
	if r == nil || r.Session() == nil {
		return "", false
	}
	raw := r.Session().Get(p.tenantSessionKey())
	if raw == nil {
		return "", false
	}
	s := fmt.Sprintf("%v", raw)
	if s == "" || s == "<nil>" {
		return "", false
	}
	return s, true
}

func (p *Panel) handleTenantSwitch(r *web.Request) *web.Response {
	if p.Tenancy == nil {
		return web.Abort(http.StatusNotFound)
	}
	var body struct {
		TenantID string `json:"tenant_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TenantID == "" {
		return web.JSON(map[string]any{"error": "tenant_id required"}).WithStatus(http.StatusBadRequest)
	}
	if p.Tenancy.ListTenants != nil {
		allowed := false
		if list, err := p.Tenancy.ListTenants(r); err == nil {
			for _, t := range list {
				if t.ID == body.TenantID {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			return web.Abort(http.StatusForbidden)
		}
	}
	if r.Session() != nil {
		r.Session().Put(p.tenantSessionKey(), body.TenantID)
	}
	Notify("Switched workspace.").Info().Send(r)
	return web.Redirect(p.Prefix)
}

func (p *Panel) handleTenantCreate(r *web.Request) *web.Response {
	if p.Tenancy == nil || p.Tenancy.CreateTenant == nil {
		return web.Abort(http.StatusForbidden)
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Name == "" {
		return web.JSON(map[string]any{"errors": map[string]string{"name": "Name is required."}}).WithStatus(http.StatusUnprocessableEntity)
	}
	tenant, err := p.Tenancy.CreateTenant(r, body.Name)
	if err != nil {
		return web.Fail(err)
	}
	if tenant != nil && r.Session() != nil {
		r.Session().Put(p.tenantSessionKey(), tenant.ID)
	}
	Notify("Created " + body.Name + ".").Success().Send(r)
	return web.Redirect(p.Prefix)
}

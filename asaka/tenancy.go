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

// tenantChoice is what a request found out about its tenants, once.
type tenantChoice struct {
	id      string
	ok      bool
	list    []TenantOption
	listErr error
}

// requestTenants is the tenant of the request for a panel with WithTenancy and
// the tenants it may choose from: the one in the session when ListTenants still
// lists it, otherwise the first that it lists, which is put in the session.
// ListTenants is called once per request.
func (p *Panel) requestTenants(r *web.Request) tenantChoice {
	if r == nil {
		return tenantChoice{}
	}
	if v, ok := p.tenantChoice.Load(r); ok {
		return v.(tenantChoice)
	}
	c := tenantChoice{}
	c.id, c.ok = p.SelectedTenantID(r)
	if p.Tenancy != nil && p.Tenancy.ListTenants != nil {
		c.list, c.listErr = p.Tenancy.ListTenants(r)
		if c.listErr != nil {
			c.id, c.ok = "", false
		} else {
			listed := false
			for _, t := range c.list {
				if c.ok && t.ID == c.id {
					listed = true
					break
				}
			}
			if !listed {
				c.id, c.ok = "", false
				if len(c.list) > 0 {
					c.id, c.ok = c.list[0].ID, true
					if r.Session() != nil {
						r.Session().Put(p.tenantSessionKey(), c.id)
					}
				}
			}
		}
	}
	p.tenantChoice.Store(r, c)
	r.OnFinish(func() { p.tenantChoice.Delete(r) })
	return c
}

// currentTenantID is the tenant that requestTenants chose; false when there is none.
func (p *Panel) currentTenantID(r *web.Request) (string, bool) {
	c := p.requestTenants(r)
	return c.id, c.ok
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

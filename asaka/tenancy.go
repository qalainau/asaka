package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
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
	CanCreate   func(*web.Request) bool
	Label       string // e.g. "Workspace", "Team", "Organization"
	ListTenants func(ctx context.Context) ([]TenantOption, error)
	// CreateTenant must use ctx for database writes so a failed membership check rolls them back.
	CreateTenant func(ctx context.Context, name string) (*TenantOption, error)
}

func (p *Panel) tenantSessionKey() string {
	return "asaka_tenant_id_" + p.idKey()
}

// SelectedTenantID returns the tenant ID stored in the session (if any).
func (p *Panel) SelectedTenantID(r *web.Request) (string, bool) {
	if r != nil {
		if t, ok := r.Value(queuedTenantKey{}).(queuedTenant); ok && t.column == p.TenantColumn {
			return fmt.Sprint(t.value), !t.all && t.value != nil
		}
	}
	if r == nil || !r.HasSession() || r.Session() == nil {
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
	r.AfterResponse(func() { p.tenantChoice.Delete(r) })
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
		return web.JSON(map[string]any{"error": p.tr(r).T("tenantRequired")}).WithStatus(http.StatusBadRequest)
	}
	if p.Tenancy.ListTenants == nil {
		return web.Abort(http.StatusForbidden)
	}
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
	if r.Session() != nil {
		r.Session().Put(p.tenantSessionKey(), body.TenantID)
	}
	Notify(p.tr(r).T("tenantSwitched")).Info().Send(r)
	return accountRedirect(r, p.tenantListURL(r))
}

func (p *Panel) handleTenantCreate(r *web.Request) *web.Response {
	if !p.canCreateTenant(r) {
		return web.Abort(http.StatusForbidden)
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return accountError("name", p.tr(r).T("tenantNameLength"), 422)
	}
	body.Name = strings.TrimSpace(body.Name)
	if n := utf8.RuneCountInString(body.Name); n < 1 || n > 100 {
		return accountError("name", p.tr(r).T("tenantNameLength"), 422)
	}
	var tenant *TenantOption
	refused := errors.New("asaka: created tenant is not listed")
	create := func(ctx context.Context) error {
		var err error
		tenant, err = p.Tenancy.CreateTenant(ctx, body.Name)
		if err != nil {
			return err
		}
		if tenant == nil || tenant.ID == "" {
			return refused
		}
		if p.Tenancy.ListTenants != nil {
			list, err := p.Tenancy.ListTenants(ctx)
			if err != nil {
				return err
			}
			for _, t := range list {
				if t.ID == tenant.ID {
					return nil
				}
			}
			return refused
		}
		return nil
	}
	var err error
	if conn := db.From(r); conn == nil || conn.Pool() == nil {
		// Non-database callbacks remain usable in applications without a database.
		err = create(r)
	} else {
		err = db.Transaction(r, create)
	}
	if errors.Is(err, refused) {
		return web.Abort(http.StatusForbidden)
	}
	if err != nil {
		return web.Fail(err)
	}
	if tenant != nil && r.Session() != nil {
		r.Session().Put(p.tenantSessionKey(), tenant.ID)
	}
	Notify(p.tr(r).T("tenantCreated", "name", body.Name)).Success().Send(r)
	return accountRedirect(r, p.Prefix)
}

func (p *Panel) canCreateTenant(r *web.Request) bool {
	return p.Tenancy != nil && p.Tenancy.CreateTenant != nil && (p.Tenancy.CanCreate == nil || p.Tenancy.CanCreate(r))
}
func (p *Panel) handleTenantPage(r *web.Request) *web.Response {
	c := p.requestTenants(r)
	if c.listErr != nil {
		return web.Fail(c.listErr)
	}
	if len(c.list) > 0 {
		return accountRedirect(r, p.Prefix)
	}
	return inertia.Render("Admin/Auth/Tenant", inertia.Props{"panel": p.panelMeta(r)})
}
func (p *Panel) tenantListURL(r *web.Request) string {
	// Only registered resource lists can be selected, never an arbitrary redirect.
	referer, err := url.Parse(r.Header.Get("Referer"))
	if err != nil {
		return p.Prefix
	}
	for _, res := range p.Resources {
		base := p.Prefix + "/" + res.Slug
		if referer.Path == base || strings.HasPrefix(referer.Path, base+"/") {
			return base
		}
	}
	return p.Prefix
}

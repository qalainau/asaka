package asaka

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Panel holds registered admin resources and mounts their routes.
type Panel struct {
	Title             string
	Prefix            string
	Resources         []*Resource
	Guard             func(*web.Request) *web.Response
	TenantColumn      string
	TenantResolver    func(context.Context) (any, bool)
	EnableActivityLog bool
}

func New(title, prefix string) *Panel {
	return &Panel{
		Title:  title,
		Prefix: prefix,
	}
}

func (p *Panel) Register(resources ...*Resource) *Panel {
	for _, res := range resources {
		if res.PerPage <= 0 {
			res.PerPage = 12
		}
		if res.DefaultSort == "" {
			res.DefaultSort = "id"
		}
		if res.DefaultDir == "" {
			res.DefaultDir = "desc"
		}
		p.Resources = append(p.Resources, res)
	}
	return p
}

func (p *Panel) withGuard(next func(*web.Request) *web.Response) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		if p.Guard != nil {
			if resp := p.Guard(r); resp != nil {
				return resp
			}
		}
		return next(r)
	}
}

// Mount wires /admin dashboard, global search, plus CRUD + bulk-delete + CSV export routes for every resource.
func (p *Panel) Mount(route *routing.Router) {
	route.Get(p.Prefix, p.withGuard(func(r *web.Request) *web.Response {
		return p.handleDashboard(r)
	}))
	route.Get(p.Prefix+"/search", p.withGuard(func(r *web.Request) *web.Response {
		return p.handleGlobalSearch(r)
	}))
	route.Post(p.Prefix+"/upload", p.withGuard(func(r *web.Request) *web.Response {
		return p.handleUpload(r)
	}))
	route.Get("/uploads/asaka/{filename}", func(r *web.Request) *web.Response {
		return p.handleServeUpload(r)
	})

	for _, res := range p.Resources {
		res := res
		base := fmt.Sprintf("%s/%s", p.Prefix, res.Slug)
		route.Get(base, p.withGuard(func(r *web.Request) *web.Response { return p.handleIndex(r, res) }))
		route.Get(base+"/export.csv", p.withGuard(func(r *web.Request) *web.Response { return p.handleExportCSV(r, res) }))
		route.Post(base+"/import.csv", p.withGuard(func(r *web.Request) *web.Response { return p.handleImportCSV(r, res) }))
		route.Post(base+"/actions/{action}", p.withGuard(func(r *web.Request) *web.Response { return p.handleAction(r, res) }))
		route.Post(base, p.withGuard(func(r *web.Request) *web.Response { return p.handleStore(r, res) }))
		route.Put(base+"/{id}", p.withGuard(func(r *web.Request) *web.Response { return p.handleUpdate(r, res) }))
		route.Patch(base+"/{id}/inline", p.withGuard(func(r *web.Request) *web.Response { return p.handleInlineUpdate(r, res) }))
		route.Get(base+"/{id}/related/{relSlug}", p.withGuard(func(r *web.Request) *web.Response { return p.handleRelated(r, res) }))
		route.Delete(base+"/{id}", p.withGuard(func(r *web.Request) *web.Response { return p.handleDestroy(r, res) }))
		route.Post(base+"/bulk-delete", p.withGuard(func(r *web.Request) *web.Response { return p.handleBulkDelete(r, res) }))
	}
}

// tenantScope returns the tenant column name, resolved tenant value, and true
// when multi-tenant scoping applies to the given resource and context.
func (p *Panel) tenantScope(ctx context.Context, res *Resource) (string, any, bool) {
	if p.TenantColumn == "" || p.TenantResolver == nil {
		return "", nil, false
	}
	if res != nil && res.SkipTenant {
		return "", nil, false
	}
	val, ok := p.TenantResolver(ctx)
	if !ok {
		return "", nil, false
	}
	return p.TenantColumn, val, true
}

// appendTenantWhere appends a tenant equality predicate to whereParts/args and returns the updated argIdx.
func (p *Panel) appendTenantWhere(
	ctx context.Context,
	res *Resource,
	tableAlias string,
	whereParts []string,
	args []any,
	argIdx int,
) ([]string, []any, int) {
	col, val, ok := p.tenantScope(ctx, res)
	if !ok {
		return whereParts, args, argIdx
	}
	if tableAlias != "" {
		whereParts = append(whereParts, fmt.Sprintf(`%s."%s" = $%d`, tableAlias, col, argIdx))
	} else {
		whereParts = append(whereParts, fmt.Sprintf(`"%s" = $%d`, col, argIdx))
	}
	args = append(args, val)
	return whereParts, args, argIdx + 1
}

func (p *Panel) navigation(ctx context.Context) []NavItem {
	items := make([]NavItem, 0, len(p.Resources))
	conn := db.From(ctx)
	for _, res := range p.Resources {
		var cnt int64
		whereParts, args, _ := p.appendTenantWhere(ctx, res, "", nil, nil, 1)
		q := fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, res.Table)
		if len(whereParts) > 0 {
			q += " WHERE " + strings.Join(whereParts, " AND ")
		}
		_ = conn.QueryRowContext(ctx, q, args...).Scan(&cnt)
		items = append(items, NavItem{
			Slug:  res.Slug,
			Label: res.Label,
			Icon:  res.Icon,
			Group: res.Group,
			Count: cnt,
		})
	}
	return items
}

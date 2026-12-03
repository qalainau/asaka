package panel

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Panel holds registered admin resources and mounts their routes.
type Panel struct {
	Title     string
	Prefix    string
	Resources []*Resource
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

// Mount wires /admin dashboard, global search, plus CRUD + bulk-delete + CSV export routes for every resource.
func (p *Panel) Mount(route *routing.Router) {
	route.Get(p.Prefix, func(r *web.Request) *web.Response {
		return p.handleDashboard(r)
	})
	route.Get(p.Prefix+"/search", func(r *web.Request) *web.Response {
		return p.handleGlobalSearch(r)
	})

	for _, res := range p.Resources {
		res := res
		base := fmt.Sprintf("%s/%s", p.Prefix, res.Slug)
		route.Get(base, func(r *web.Request) *web.Response { return p.handleIndex(r, res) })
		route.Get(base+"/export.csv", func(r *web.Request) *web.Response { return p.handleExportCSV(r, res) })
		route.Post(base, func(r *web.Request) *web.Response { return p.handleStore(r, res) })
		route.Put(base+"/{id}", func(r *web.Request) *web.Response { return p.handleUpdate(r, res) })
		route.Patch(base+"/{id}/inline", func(r *web.Request) *web.Response { return p.handleInlineUpdate(r, res) })
		route.Get(base+"/{id}/related/{relSlug}", func(r *web.Request) *web.Response { return p.handleRelated(r, res) })
		route.Delete(base+"/{id}", func(r *web.Request) *web.Response { return p.handleDestroy(r, res) })
		route.Post(base+"/bulk-delete", func(r *web.Request) *web.Response { return p.handleBulkDelete(r, res) })
	}
}

func (p *Panel) navigation(ctx context.Context) []NavItem {
	items := make([]NavItem, 0, len(p.Resources))
	conn := db.From(ctx)
	for _, res := range p.Resources {
		var cnt int64
		_ = conn.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, res.Table)).Scan(&cnt)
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

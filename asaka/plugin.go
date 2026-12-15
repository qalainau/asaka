package asaka

import (
	"fmt"

	"go.laravel.com/routing"
)

// Plugin extends a Panel with resources, pages, widgets, settings, or
// configuration in a single call via Panel.Plugin(...).
//
// Plugins that also need custom HTTP routes can implement RoutePlugin; Panel.Mount
// invokes MountRoutes automatically so consumers never wire plugin routes by hand.
type Plugin interface {
	ID() string
	Register(p *Panel) error
}

// RoutePlugin is an optional extension of Plugin for plugins that mount custom
// routes under the panel's router.
type RoutePlugin interface {
	Plugin
	MountRoutes(route *routing.Router, p *Panel)
}

// Plugin registers one or more plugins on the Panel. Duplicate plugin IDs are
// ignored safely and registration errors are recorded for startup checks
// (Panel.Mount / asaka.Package).
func (p *Panel) Plugin(plugins ...Plugin) *Panel {
	for _, pl := range plugins {
		if pl == nil {
			continue
		}
		id := pl.ID()
		if id == "" {
			p.pluginErrs = append(p.pluginErrs, fmt.Errorf("asaka: plugin %T returned an empty ID", pl))
			continue
		}
		dup := false
		for _, existing := range p.plugins {
			if existing.ID() == id {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if err := pl.Register(p); err != nil {
			p.pluginErrs = append(p.pluginErrs, fmt.Errorf("asaka: plugin %q: %w", id, err))
			continue
		}
		p.plugins = append(p.plugins, pl)
	}
	return p
}

// Plugins returns the registered plugins on this Panel.
func (p *Panel) Plugins() []Plugin {
	out := make([]Plugin, len(p.plugins))
	copy(out, p.plugins)
	return out
}

func (p *Panel) mountPlugins(route *routing.Router) {
	for _, pl := range p.plugins {
		if rp, ok := pl.(RoutePlugin); ok {
			rp.MountRoutes(route, p)
		}
	}
}

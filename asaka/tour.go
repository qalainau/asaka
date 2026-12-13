package asaka

import (
	"sort"
	"strings"

	"go.laravel.com/web"
)

// TourStep describes one spotlight step in a panel product tour.
type TourStep struct {
	// ID uniquely identifies the step. When a custom step shares an ID with an
	// auto-generated step (e.g. "welcome", "sidebar", "global-search",
	// "notifications", "theme", "tenant-switcher", "resource:create",
	// "resource:search"), its non-empty fields override that auto step.
	ID string `json:"id"`
	// Target is either a data-asaka-tour key (e.g. "sidebar", "nav:orders",
	// "resource:create") or a CSS selector starting with ".", "#", or "[".
	// Leave empty to show a centered modal step.
	Target string `json:"target,omitempty"`
	// Route is an optional panel path (e.g. "/admin/orders") that the client
	// visits via Inertia before highlighting Target.
	Route string `json:"route,omitempty"`
	// Title and Body are literal strings displayed in the tour popover.
	// They take precedence over TitleKey and BodyKey.
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	// TitleKey and BodyKey are optional client i18n message keys used when
	// Title / Body are empty.
	TitleKey string `json:"title_key,omitempty"`
	BodyKey  string `json:"body_key,omitempty"`
	// Placement controls popover position: "auto" (default), "top", "bottom",
	// "left", "right", or "center".
	Placement string `json:"placement,omitempty"`
	// Order controls step ordering (ascending; auto steps use 10, 20, ...).
	Order int `json:"order,omitempty"`
	// Optional skips this step automatically when Target is not visible on the
	// current page.
	Optional bool `json:"optional,omitempty"`
}

// TourConfig configures the built-in product tour for a Panel.
type TourConfig struct {
	// Enabled turns the product tour on. When false, no tour metadata is sent.
	Enabled bool
	// Version identifies the tour revision in client storage (default "v1").
	// Bump Version to re-show the tour to users who completed an earlier one.
	Version string
	// DisableAutoStart stops the tour from starting automatically on first visit.
	// Users can still launch it from the header replay button.
	DisableAutoStart bool
	// DisableAutoSteps turns off automatic step generation from the panel layout
	// and registered resources; only Steps are emitted.
	DisableAutoSteps bool
	// HideReplayButton hides the tour replay trigger button in the panel header.
	HideReplayButton bool
	// Include, when non-empty, keeps only auto-generated steps whose ID is listed.
	Include []string
	// Exclude omits the listed auto-generated step IDs (e.g. "theme").
	Exclude []string
	// Steps adds custom steps or overrides auto-generated steps with matching IDs.
	Steps []TourStep
	// TitleFontSizePx overrides the tour popover title font size in px (default 17, range 13..28).
	TitleFontSizePx int
	// BodyFontSizePx overrides the tour popover body font size in px (default 14, range 12..24).
	BodyFontSizePx int
	// MaxWidthPx overrides the tour popover width in px (default 380, range 280..560).
	MaxWidthPx int
}

// WithProductTour configures the built-in product tour on the panel.
func (p *Panel) WithProductTour(cfg TourConfig) *Panel {
	copyCfg := cfg
	if len(cfg.Include) > 0 {
		copyCfg.Include = append([]string(nil), cfg.Include...)
	}
	if len(cfg.Exclude) > 0 {
		copyCfg.Exclude = append([]string(nil), cfg.Exclude...)
	}
	if len(cfg.Steps) > 0 {
		copyCfg.Steps = append([]TourStep(nil), cfg.Steps...)
	}
	p.Tour = &copyCfg
	return p
}

func (p *Panel) tourMeta(r *web.Request, hasTenancy bool) map[string]any {
	if p.Tour == nil || !p.Tour.Enabled {
		return nil
	}
	steps := p.resolveTourSteps(r, hasTenancy)
	if len(steps) == 0 {
		return nil
	}
	version := strings.TrimSpace(p.Tour.Version)
	if version == "" {
		version = "v1"
	}
	out := map[string]any{
		"enabled":     true,
		"version":     version,
		"auto_start":  !p.Tour.DisableAutoStart,
		"show_replay": !p.Tour.HideReplayButton,
		"steps":       steps,
	}
	if p.Tour.TitleFontSizePx > 0 {
		out["title_font_size_px"] = clampThemeInt(p.Tour.TitleFontSizePx, 13, 28)
	}
	if p.Tour.BodyFontSizePx > 0 {
		out["body_font_size_px"] = clampThemeInt(p.Tour.BodyFontSizePx, 12, 24)
	}
	if p.Tour.MaxWidthPx > 0 {
		out["max_width_px"] = clampThemeInt(p.Tour.MaxWidthPx, 280, 560)
	}
	return out
}

func (p *Panel) resolveTourSteps(r *web.Request, hasTenancy bool) []TourStep {
	cfg := p.Tour
	if cfg == nil || !cfg.Enabled {
		return nil
	}

	includeSet := make(map[string]bool, len(cfg.Include))
	for _, id := range cfg.Include {
		if id = strings.TrimSpace(id); id != "" {
			includeSet[id] = true
		}
	}
	excludeSet := make(map[string]bool, len(cfg.Exclude))
	for _, id := range cfg.Exclude {
		if id = strings.TrimSpace(id); id != "" {
			excludeSet[id] = true
		}
	}

	allowAuto := func(id string) bool {
		if excludeSet[id] {
			return false
		}
		if len(includeSet) > 0 && !includeSet[id] {
			return false
		}
		return true
	}

	var steps []TourStep
	indexByID := map[string]int{}

	addStep := func(s TourStep) {
		indexByID[s.ID] = len(steps)
		steps = append(steps, s)
	}

	if !cfg.DisableAutoSteps {
		anyNav := len(p.Pages) > 0
		anyCreate := false
		for _, res := range p.Resources {
			if r == nil || res.Policy.AllowsView(r) {
				anyNav = true
			}
			if r == nil || res.Policy.AllowsCreate(r) {
				anyCreate = true
			}
		}

		autoCandidates := []struct {
			cond bool
			step TourStep
		}{
			{
				cond: true,
				step: TourStep{
					ID:        "welcome",
					TitleKey:  "tourWelcomeTitle",
					BodyKey:   "tourWelcomeBody",
					Placement: "center",
					Order:     10,
				},
			},
			{
				cond: anyNav,
				step: TourStep{
					ID:        "sidebar",
					Target:    "sidebar",
					TitleKey:  "tourSidebarTitle",
					BodyKey:   "tourSidebarBody",
					Placement: "right",
					Order:     20,
					Optional:  true,
				},
			},
			{
				cond: hasTenancy,
				step: TourStep{
					ID:        "tenant-switcher",
					Target:    "tenant-switcher",
					TitleKey:  "tourTenantTitle",
					BodyKey:   "tourTenantBody",
					Placement: "right",
					Order:     30,
					Optional:  true,
				},
			},
			{
				cond: true,
				step: TourStep{
					ID:        "global-search",
					Target:    "global-search",
					TitleKey:  "tourSearchTitle",
					BodyKey:   "tourSearchBody",
					Placement: "bottom",
					Order:     40,
					Optional:  true,
				},
			},
			{
				cond: true,
				step: TourStep{
					ID:        "notifications",
					Target:    "notifications",
					TitleKey:  "tourNotificationsTitle",
					BodyKey:   "tourNotificationsBody",
					Placement: "bottom",
					Order:     50,
					Optional:  true,
				},
			},
			{
				cond: true,
				step: TourStep{
					ID:        "theme",
					Target:    "theme",
					TitleKey:  "tourThemeTitle",
					BodyKey:   "tourThemeBody",
					Placement: "bottom",
					Order:     60,
					Optional:  true,
				},
			},
			{
				cond: anyCreate,
				step: TourStep{
					ID:        "resource:create",
					Target:    "resource:create",
					TitleKey:  "tourCreateTitle",
					BodyKey:   "tourCreateBody",
					Placement: "bottom",
					Order:     70,
					Optional:  true,
				},
			},
			{
				cond: anyNav,
				step: TourStep{
					ID:        "resource:search",
					Target:    "resource:search",
					TitleKey:  "tourResourceSearchTitle",
					BodyKey:   "tourResourceSearchBody",
					Placement: "bottom",
					Order:     80,
					Optional:  true,
				},
			},
		}

		for _, c := range autoCandidates {
			if c.cond && allowAuto(c.step.ID) {
				addStep(c.step)
			}
		}
	}

	// Merge custom steps: matching ID overrides the auto step; new ID appends.
	for i, custom := range cfg.Steps {
		id := strings.TrimSpace(custom.ID)
		if id == "" {
			continue
		}
		custom.ID = id
		if idx, exists := indexByID[id]; exists {
			base := steps[idx]
			if custom.Target != "" {
				base.Target = custom.Target
			}
			if custom.Route != "" {
				base.Route = custom.Route
			}
			if custom.Title != "" {
				base.Title = custom.Title
				base.TitleKey = ""
			} else if custom.TitleKey != "" {
				base.TitleKey = custom.TitleKey
			}
			if custom.Body != "" {
				base.Body = custom.Body
				base.BodyKey = ""
			} else if custom.BodyKey != "" {
				base.BodyKey = custom.BodyKey
			}
			if custom.Placement != "" {
				base.Placement = custom.Placement
			}
			if custom.Order != 0 {
				base.Order = custom.Order
			}
			if custom.Optional {
				base.Optional = true
			}
			steps[idx] = base
			continue
		}
		if custom.Order == 0 {
			custom.Order = 100 + i*10
		}
		if custom.Placement == "" {
			if custom.Target == "" {
				custom.Placement = "center"
			} else {
				custom.Placement = "auto"
			}
		}
		addStep(custom)
	}

	sort.SliceStable(steps, func(i, j int) bool {
		return steps[i].Order < steps[j].Order
	})
	return steps
}

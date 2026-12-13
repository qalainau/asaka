package asaka

import (
	"testing"

	"go.laravel.com/web"
)

func TestProductTourDisabledByDefault(t *testing.T) {
	p := New("Admin", "/admin")
	if got := p.panelMeta(nil)["tour"]; got != nil {
		t.Fatalf("expected no tour meta when disabled, got %#v", got)
	}

	p.WithProductTour(TourConfig{Enabled: false})
	if got := p.panelMeta(nil)["tour"]; got != nil {
		t.Fatalf("expected no tour meta when Enabled=false, got %#v", got)
	}
}

func TestProductTourAutoStepsAndMeta(t *testing.T) {
	p := New("Admin", "/admin").
		Register(&Resource{
			Slug:  "orders",
			Table: "orders",
			Label: "Orders",
		}).
		WithProductTour(TourConfig{
			Enabled: true,
		})

	meta := p.panelMeta(nil)
	tour, ok := meta["tour"].(map[string]any)
	if !ok {
		t.Fatalf("expected tour map in panelMeta, got %#v", meta["tour"])
	}
	if tour["enabled"] != true {
		t.Fatalf("expected enabled=true, got %#v", tour["enabled"])
	}
	if tour["version"] != "v1" {
		t.Fatalf("expected default version v1, got %#v", tour["version"])
	}
	if tour["auto_start"] != true || tour["show_replay"] != true {
		t.Fatalf("expected auto_start and show_replay true, got %#v", tour)
	}

	steps, ok := tour["steps"].([]TourStep)
	if !ok {
		t.Fatalf("expected []TourStep, got %T", tour["steps"])
	}
	wantIDs := []string{
		"welcome",
		"sidebar",
		"global-search",
		"notifications",
		"theme",
		"resource:create",
		"resource:search",
	}
	if len(steps) != len(wantIDs) {
		t.Fatalf("got %d steps (%#v), want %d (%v)", len(steps), steps, len(wantIDs), wantIDs)
	}
	for i, want := range wantIDs {
		if steps[i].ID != want {
			t.Errorf("step[%d].ID = %q, want %q", i, steps[i].ID, want)
		}
	}
}

func TestProductTourRespectsPoliciesAndTenancy(t *testing.T) {
	p := New("Admin", "/admin").
		Register(&Resource{
			Slug:  "orders",
			Table: "orders",
			Label: "Orders",
			Policy: Policy{
				CanView:   func(*web.Request) bool { return false },
				CanCreate: func(*web.Request) bool { return false },
			},
		}).
		WithProductTour(TourConfig{Enabled: true})

	steps := p.resolveTourSteps(&web.Request{}, true)
	seen := map[string]bool{}
	for _, s := range steps {
		seen[s.ID] = true
	}
	if !seen["tenant-switcher"] {
		t.Errorf("expected tenant-switcher step when tenancy is active")
	}
	if seen["sidebar"] {
		t.Errorf("did not expect sidebar step when no nav items are viewable")
	}
	if seen["resource:create"] {
		t.Errorf("did not expect resource:create step when user cannot create any resource")
	}
}

func TestProductTourIncludeExcludeOverrideAndAppend(t *testing.T) {
	p := New("Admin", "/admin").
		Register(&Resource{Slug: "orders", Table: "orders", Label: "Orders"}).
		WithProductTour(TourConfig{
			Enabled:          true,
			Version:          "2026-12",
			DisableAutoStart: true,
			HideReplayButton: true,
			Include:          []string{"welcome", "sidebar", "theme"},
			Exclude:          []string{"theme"},
			Steps: []TourStep{
				{
					ID:    "welcome",
					Title: "Hello Team",
					Body:  "Custom welcome copy.",
				},
				{
					ID:     "orders-nav",
					Target: "nav:orders",
					Route:  "/admin/orders",
					Title:  "Orders",
					Body:   "Manage incoming orders here.",
					Order:  15,
				},
			},
		})

	tour := p.tourMeta(nil, false)
	if tour["version"] != "2026-12" {
		t.Fatalf("version = %#v, want 2026-12", tour["version"])
	}
	if tour["auto_start"] != false || tour["show_replay"] != false {
		t.Fatalf("expected auto_start=false and show_replay=false, got %#v", tour)
	}

	steps := tour["steps"].([]TourStep)
	if len(steps) != 3 {
		t.Fatalf("got %d steps (%#v), want 3", len(steps), steps)
	}
	if steps[0].ID != "welcome" || steps[0].Title != "Hello Team" || steps[0].TitleKey != "" {
		t.Errorf("welcome override failed: %#v", steps[0])
	}
	if steps[1].ID != "orders-nav" || steps[1].Route != "/admin/orders" || steps[1].Target != "nav:orders" {
		t.Errorf("custom step ordering/fields failed: %#v", steps[1])
	}
	if steps[2].ID != "sidebar" {
		t.Errorf("third step = %q, want sidebar", steps[2].ID)
	}
}

func TestProductTourDisableAutoSteps(t *testing.T) {
	p := New("Admin", "/admin").
		WithProductTour(TourConfig{
			Enabled:          true,
			DisableAutoSteps: true,
			Steps: []TourStep{
				{ID: "only", Title: "Only Step", Body: "Body"},
			},
		})

	steps := p.resolveTourSteps(nil, true)
	if len(steps) != 1 || steps[0].ID != "only" || steps[0].Placement != "center" {
		t.Fatalf("unexpected steps with DisableAutoSteps: %#v", steps)
	}
}

func TestProductTourTypographyConfigClamping(t *testing.T) {
	p := New("Admin", "/admin").
		WithProductTour(TourConfig{
			Enabled:         true,
			TitleFontSizePx: 40,  // clamped to 28
			BodyFontSizePx:  8,   // clamped to 12
			MaxWidthPx:      440, // kept
		})

	tour := p.tourMeta(nil, false)
	if tour["title_font_size_px"] != 28 {
		t.Errorf("title_font_size_px = %#v, want 28", tour["title_font_size_px"])
	}
	if tour["body_font_size_px"] != 12 {
		t.Errorf("body_font_size_px = %#v, want 12", tour["body_font_size_px"])
	}
	if tour["max_width_px"] != 440 {
		t.Errorf("max_width_px = %#v, want 440", tour["max_width_px"])
	}
}

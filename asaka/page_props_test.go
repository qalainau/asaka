package asaka_test

import (
	"encoding/json"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// An application's own Inertia page inside AdminLayout (the demo's Pro views)
// needs the same shared props as a panel page, or the assistant launcher,
// notifications and flash are missing there.
func TestPagePropsGiveOwnPagesTheSharedPanelProps(t *testing.T) {
	var panel *asaka.Panel
	c := mcpClientOptions(t, func(o *laravel.Options) {
		o.Routes.Web = func(route *routing.Router, _ *config.Config) {
			route.Get("/admin/own", panel.WithGuard(func(r *web.Request) *web.Response {
				props := panel.PageProps(r)
				props["title"] = "Own page"
				return inertia.Render("Admin/Own", props)
			}))
		}
	}, func(p *asaka.Panel) {
		panel = p
		p.WithAssistant(asaka.AssistantConfig{Model: &scriptedAssistant{}, Launcher: true})
	})
	body := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/own").AssertOK().Body
	var page struct {
		Props struct {
			Title string         `json:"title"`
			Panel map[string]any `json:"panel"`
			Nav   []any          `json:"nav"`
			Asaka struct {
				Assistant map[string]any `json:"assistant"`
			} `json:"asaka"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err, body)
	}
	if page.Props.Title != "Own page" || page.Props.Panel["prefix"] != "/admin" || len(page.Props.Nav) == 0 {
		t.Fatalf("shared props missing: %s", body)
	}
	if page.Props.Asaka.Assistant["launcher"] != true || page.Props.Asaka.Assistant["endpoint"] != "/admin/assistant" {
		t.Fatalf("assistant launcher props missing: %s", body)
	}
}

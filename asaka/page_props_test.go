package asaka_test

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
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

var snakeCasePropKeyRe = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*$`)

// Exempted Inertia prop subtrees whose keys are dynamic user/app data rather than
// Asaka protocol keys. Keep this list minimal and always include a reason.
var snakeCasePropExemptions = map[string]string{
	"records":            "database rows keyed by application column names",
	"record":             "single database row keyed by application column names",
	"record_meta":        "index map keyed by record primary keys (or per-action map keyed by app action names)",
	"actions":            "map keyed by app-defined action names",
	"translations":       "i18n message catalog keyed by frontend i18n keys",
	"label_translations": "app-defined label translation dictionary",
	"relation_options":   "map keyed by app-defined relation field names",
	"filters":            "map keyed by app-defined filter names",
	"active_filters":     "map keyed by app-defined dashboard filter names",
	"summaries":          "map keyed by app-defined column names",
	"summary_details":    "map keyed by app-defined column names",
	"group_summaries":    "map keyed by runtime group values",
	"initial_values":     "form values keyed by app-defined field names",
	"state":              "custom page state keyed by app-defined field names",
	"cells":              "system page table cells keyed by column key",
	"colors":             "badge color map keyed by app-defined enum/status values",
	"labels":             "badge label map keyed by app-defined enum/status values",
}

func assertSnakeCaseKeys(t *testing.T, route, path string, v any) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if !snakeCasePropKeyRe.MatchString(k) {
				t.Errorf("Inertia prop key %q at %s (route %s) is not snake_case (must match %s). Rename the prop key to snake_case in Go and the React stub; if this subtree holds user/app data, add it with a reason to snakeCasePropExemptions.", k, path, route, snakeCasePropKeyRe.String())
			}
			if _, exempt := snakeCasePropExemptions[k]; exempt {
				continue
			}
			assertSnakeCaseKeys(t, route, path+"."+k, val)
		}
	case []any:
		for _, item := range x {
			assertSnakeCaseKeys(t, route, path+"[]", item)
		}
	}
}

func TestInertiaPagePropsUseSnakeCase(t *testing.T) {
	c := mcpClientOptions(t, nil, func(p *asaka.Panel) {
		p.WithAssistant(asaka.AssistantConfig{Model: &scriptedAssistant{}, Launcher: true})
		p.RegisterPages(&asaka.Page{
			Slug:  "settings",
			Title: "Settings",
			LoadState: func(context.Context) (map[string]any, error) {
				return map[string]any{"site_name": "Acme"}, nil
			},
		})
	})
	_, err := db.From(c.Context()).ExecContext(c.Context(),
		`INSERT INTO rs_docs (id, title, owner_id, group_id, amount, sort_order, tenant_id, created_at, updated_at) VALUES (1, 'Doc 1', 1, 1, 100, 1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatalf("seed rs_docs: %v", err)
	}
	routes := []string{
		"/admin",
		"/admin/docs",
		"/admin/docs/create",
		"/admin/docs/1",
		"/admin/docs/1/edit",
		"/admin/pages/settings",
		"/admin/tenant",
	}
	for _, route := range routes {
		body := c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get(route).AssertOK().Body
		var page struct {
			Props map[string]any `json:"props"`
		}
		if err := json.Unmarshal([]byte(body), &page); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		assertSnakeCaseKeys(t, route, "props", page.Props)
	}
}

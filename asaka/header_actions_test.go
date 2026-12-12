package asaka_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"github.com/qalainau/asaka/asaka/asakatest"
)

func TestHeaderActionsAPIAndMCPRefuseHiddenAndDisabled(t *testing.T) {
	calls := map[string]int{}
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].Policy = asaka.Policy{}
		actions := []asaka.Action{}
		for _, name := range []string{"hidden", "disabled", "allowed"} {
			actions = append(actions, asaka.NewAction(name, name).WithAPI().WithRun(func(context.Context, []int64) (string, error) { calls[name]++; return "Done", nil }))
		}
		actions[0].Visible = func(record map[string]any) bool {
			if record != nil {
				t.Fatal("header received a record")
			}
			return false
		}
		actions[1].Disabled = func(record map[string]any) bool {
			if record != nil {
				t.Fatal("header received a record")
			}
			return true
		}
		p.Resources[0].HeaderActions = actions
	}).WithToken("test")
	for _, name := range []string{"hidden", "disabled"} {
		c.PostJSON("/api/admin/docs/actions/"+name, map[string]any{}).AssertForbidden()
		// The tool list leaves out an action the caller may not run, so the call is refused as an unknown tool.
		response := mcpRPC(t, c, "tools/call", map[string]any{"name": "docs_" + name, "arguments": map[string]any{}})
		if result, ok := response["result"].(map[string]any); response["error"] == nil && (!ok || result["isError"] != true) {
			t.Fatalf("%s MCP: %v", name, response)
		}
	}
	c.PostJSON("/api/admin/docs/actions/allowed", map[string]any{}).AssertOK()
	if result := mcpCall(t, c, "docs_allowed", map[string]any{}); result["isError"] == true {
		t.Fatal(result)
	}
	if calls["hidden"] != 0 || calls["disabled"] != 0 || calls["allowed"] != 2 {
		t.Fatal(calls)
	}
}

func TestCustomPageHeaderActionProps(t *testing.T) {
	p := asaka.New("Test", "/admin").WithoutAuth().RegisterPages(&asaka.Page{Slug: "settings", HeaderActions: []asaka.Action{
		asaka.NewAction("hidden", "Hidden").WithVisible(func(map[string]any) bool { return false }),
		asaka.NewAction("disabled", "Disabled").WithDisabled(func(map[string]any) bool { return true }),
		asaka.NewAction("allowed", "Allowed"),
	}})
	h := asakatest.New(t, p)
	req := httptest.NewRequest(http.MethodGet, "/admin/pages/settings", nil)
	req.Header.Set("X-Inertia", "true")
	rec := h.Serve(req)
	if rec.Code == http.StatusConflict {
		req = httptest.NewRequest(http.MethodGet, "/admin/pages/settings", nil)
		req.Header.Set("X-Inertia", "true")
		req.Header.Set("X-Inertia-Version", rec.Header().Get("X-Inertia-Version"))
		rec = h.Serve(req)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Props struct {
			Page struct {
				Actions []struct {
					Name     string
					Disabled bool
				} `json:"header_actions"`
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	actions := page.Props.Page.Actions
	if len(actions) != 2 || actions[0].Name != "disabled" || !actions[0].Disabled || actions[1].Name != "allowed" || actions[1].Disabled {
		t.Fatalf("page actions: %+v", actions)
	}
}

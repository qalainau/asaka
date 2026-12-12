package asaka

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.laravel.com/web"
)

func TestHeaderActionVisibilityAndDisabled(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	calls := map[string]int{}
	actions := []Action{}
	for _, name := range []string{"hidden", "disabled", "allowed"} {
		actions = append(actions, NewAction(name, name).WithRun(func(context.Context, []int64) (string, error) { calls[name]++; return "Done", nil }))
	}
	actions[0].Visible = func(record map[string]any) bool {
		if record != nil {
			t.Fatal("header visibility received a record")
		}
		return false
	}
	actions[1].Disabled = func(record map[string]any) bool {
		if record != nil {
			t.Fatal("header disabled received a record")
		}
		return true
	}
	res := &Resource{Slug: "records", HeaderActions: actions}
	r := web.NewRequest(httptest.NewRequest(http.MethodGet, "/admin/records", nil))
	schema := res.toSchemaFor(r)
	if len(schema.HeaderActions) != 2 || schema.HeaderActions[0].Name != "disabled" || !schema.HeaderActions[0].IsDisabled || schema.HeaderActions[1].IsDisabled {
		t.Fatalf("header schema: %+v", schema.HeaderActions)
	}
	raw, err := json.Marshal(schema.HeaderActions)
	if err != nil {
		t.Fatal(err)
	}
	var encoded []map[string]any
	if err := json.Unmarshal(raw, &encoded); err != nil || encoded[0]["disabled"] != true {
		t.Fatalf("disabled JSON: %s, %v", raw, err)
	}
	p := New("Test", "/admin").WithoutAuth().WithContract(ContractConfig{Enabled: true}).Register(res).RegisterPages(&Page{Slug: "settings", HeaderActions: actions})
	h := mountTestKernel(t, p)
	for _, tc := range []struct {
		name   string
		status int
	}{{"hidden", 403}, {"disabled", 403}, {"allowed", 302}} {
		rec := doReq(h, http.MethodPost, "/admin/records/actions/"+tc.name, map[string]any{})
		if rec.Code != tc.status {
			t.Fatalf("%s: HTTP %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	page := p.Pages[0].forRequest(r)
	if len(page.HeaderActions) != 2 || page.HeaderActions[0].Name != "disabled" || !page.HeaderActions[0].IsDisabled {
		t.Fatalf("page props: %+v", page.HeaderActions)
	}
	for _, tc := range []struct {
		name   string
		status int
	}{{"hidden", 404}, {"disabled", 403}, {"allowed", 302}} {
		rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/"+tc.name, map[string]any{})
		if rec.Code != tc.status {
			t.Fatalf("page %s: HTTP %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	if calls["hidden"] != 0 || calls["disabled"] != 0 || calls["allowed"] != 2 {
		t.Fatalf("executed actions: %v", calls)
	}
	manifest, _ := contractManifestRequest(t, h, "viewer")
	for _, route := range manifest.Routes {
		if route.Kind != "resource_index" {
			continue
		}
		if len(route.Actions) != 3 {
			t.Fatalf("actions: %+v", route.Actions)
		}
		for _, a := range route.Actions {
			if a.Offered != (a.Name == "allowed") {
				t.Fatalf("offered: %+v", a)
			}
		}
	}
	if res.HeaderActions[1].IsDisabled {
		t.Fatal("request mutated registered action")
	}
}

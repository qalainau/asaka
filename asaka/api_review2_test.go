package asaka_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/web"
)

func TestAPISecondReviewPanelGate(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	for _, gate := range []string{"session", "deny", "auth"} {
		t.Run(gate, func(t *testing.T) {
			c := apiClient(t, func(p *asaka.Panel) {
				p.WithAuthGuard(func(r *web.Request) *web.Response {
					switch gate {
					case "session":
						r.Session().Get("uid")
					case "deny":
						return web.Redirect("/login")
					case "auth":
						if !auth.Check(r) {
							return web.Redirect("/login")
						}
					}
					return nil
				})
			})
			status := 403
			if gate == "auth" {
				status = 200
			}
			c.WithToken("test").Get("/api/admin/").AssertStatus(status).AssertHeaderContains("Content-Type", "application/json").AssertHeaderMissing("Location").AssertDontSee("panic").AssertDontSee("session middleware")
			if gate == "session" && !strings.Contains(logs.String(), "API panel gate panicked") {
				t.Fatal("gate panic was not logged")
			}
		})
	}
}

func TestAPISecondReviewLegacyAuthStartup(t *testing.T) {
	p := asaka.New("Legacy", "/admin").WithAuth(asaka.AuthConfig{}).WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) { return &RsUser{ID: 1}, nil })})
	_, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil {
		t.Fatal("WithAuth + WithAPI must fail startup")
	}
	if !strings.Contains(err.Error(), "WithAuth") {
		t.Fatalf("unclear error: %v", err)
	}
}

func TestAPISecondReviewFailedGuardLimit(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	c := apiClient(t, func(p *asaka.Panel) {
		p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(r *web.Request) (*RsUser, error) {
			switch r.BearerToken() {
			case "test":
				return &RsUser{ID: 1}, nil
			case "error":
				return nil, errors.New("private DB error")
			}
			return nil, nil
		}), PerMinute: 1000})
	})
	for i := 0; i < 61; i++ {
		c.WithToken("error").Get("/api/admin/").AssertStatus(500).AssertSee("Internal Server Error").AssertDontSee("private DB error").AssertHeaderContains("Content-Type", "application/json")
	}
	for i := 0; i < 60; i++ {
		c.WithToken("bad").Get("/api/admin/").AssertStatus(401)
	}
	c.WithToken("bad").Get("/api/admin/").AssertStatus(429).AssertHeaderContains("Content-Type", "application/json").AssertHeader("Retry-After", "1")
	c.WithToken("test").Get("/api/admin/").AssertStatus(200)
	c.WithToken("error").Get("/api/admin/").AssertStatus(500)
	if !strings.Contains(logs.String(), "private DB error") {
		t.Fatal("guard error was not logged")
	}
}

func TestAPISecondReviewPageValidation(t *testing.T) {
	c := apiClient(t)
	apiSeed(t, c, 1, "Alpha")
	for _, tc := range []struct{ page, message string }{{"abc", "must be a number"}, {"1000001", "at most 1000000"}} {
		c.WithToken("test").Get("/api/admin/docs?page=" + tc.page).AssertStatus(422).AssertSee(tc.message)
		expectedPage := `"current_page":1`
		if tc.page == "1000001" {
			expectedPage = `"current_page":1000000`
		}
		c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs?page=" + tc.page).AssertStatus(200).AssertSee(expectedPage)
	}
	c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs?page=abc").AssertStatus(200).AssertSee(`"current_page":1`)
}

func TestAPISecondReviewBulkViewPermission(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprint(refused), func(t *testing.T) {
			calls := 0
			c := apiClient(t, func(p *asaka.Panel) {
				res := p.Resources[0]
				res.Policy.CanViewRecord = func(*web.Request, map[string]any) bool { return false }
				res.Policy.CanUpdateRecord = func(*web.Request, map[string]any) bool { return !refused }
				res.BulkActions[0].Each = func(context.Context, map[string]any, map[string]any) error { calls++; return nil }
			})
			apiSeed(t, c, 1, "SECRET")
			body := map[string]any{"ids": []int{1}, "data": map[string]any{"note": "OK"}}
			c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs").AssertStatus(200).AssertSee("SECRET")
			c.ActingAs(&RsUser{ID: 1}).WithoutRedirects().PostJSON("/admin/docs/actions/touch", body).AssertStatus(302)
			want := 1
			if refused {
				want = 0
			}
			if calls != want {
				t.Fatalf("UI calls %d, want %d", calls, want)
			}
			result := (&bkEnv{}).result(t, c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test"), "docs")
			if refused && (len(result.Entries) != 1 || result.Entries[0].Label != "") {
				t.Fatalf("label leaked: %+v", result)
			}
			c.WithToken("test").PostJSON("/api/admin/docs/actions/touch", map[string]any{"ids": []int{1, 999}, "data": map[string]any{"note": "OK"}}).AssertStatus(200).AssertSee(`"skipped":2`).AssertDontSee("SECRET")
			if calls != want {
				t.Fatal("API ran unviewable row")
			}
		})
	}
}

func TestAPISecondReviewUIBulkDeleteLabels(t *testing.T) {
	for _, viewable := range []bool{false, true} {
		t.Run(fmt.Sprint(viewable), func(t *testing.T) {
			c := apiClient(t, func(p *asaka.Panel) {
				p.Resources[0].Policy.CanViewRecord = func(*web.Request, map[string]any) bool { return viewable }
				p.Resources[0].Policy.CanDeleteRecord = func(*web.Request, map[string]any) bool { return false }
			})
			apiSeed(t, c, 1, "SECRET")
			c.ActingAs(&RsUser{ID: 1}).WithoutRedirects().PostJSON("/admin/docs/bulk-delete", map[string]any{"ids": []int{1}}).AssertStatus(302)
			result := (&bkEnv{}).result(t, c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test"), "docs")
			want := ""
			if viewable {
				want = "SECRET"
			}
			if result.Rejected != 1 || len(result.Entries) != 1 || result.Entries[0].Label != want {
				t.Fatalf("result: %+v", result)
			}
		})
	}
}

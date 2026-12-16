package asaka_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/web"
)

func securityFixture(t *testing.T, affected bool) (asaka.SecurityUpdates, *atomic.Int32) {
	t.Helper()
	requests := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/index/modules.json":
			if affected {
				fmt.Fprint(w, `[{"path":"stdlib","vulns":[{"id":"GO-TEST","fixed":"1.27.5"}]},{"path":"toolchain","vulns":[{"id":"GO-TOOLCHAIN","fixed":"1.27.5"}]}]`)
			} else {
				fmt.Fprint(w, `[]`)
			}
		case "/ID/GO-TEST.json":
			fmt.Fprint(w, `{"summary":"Test vulnerability","affected":[{"package":{"name":"stdlib"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"1.27.5"}]}]}]}`)
		case "/github.com/qalainau/asaka/@latest":
			fmt.Fprint(w, `{"Version":"v0.58.0"}`)
		default:
			t.Errorf("unexpected vulnerability request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return asaka.SecurityUpdates{DatabaseURL: server.URL, ProxyURL: server.URL, Authorize: func(*web.Request) bool { return true }, BuildInfo: func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{GoVersion: "go1.27.4", Deps: []*debug.Module{{Path: "github.com/qalainau/asaka", Version: "v0.58.0"}}}, true
	}}, requests
}

func TestSecurityUpdatesHTTP(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		affected, only, denied, disabled bool
	}{
		{name: "ok"}, {name: "only affected", only: true}, {name: "affected", affected: true}, {name: "denied", denied: true}, {name: "disabled", disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, requests := securityFixture(t, tc.affected)
			cfg.OnlyWhenAffected = tc.only
			cfg.Authorize = func(*web.Request) bool { return !tc.denied }
			e := spSetup(t, func(p *asaka.Panel) {
				p.RegisterPages(&asaka.Page{Slug: "security-test", Title: "Security test"})
				if !tc.disabled {
					p.WithSecurityUpdates(cfg)
				}
			})
			status := "ok"
			if tc.affected {
				status = "affected"
			}
			// Poll the public snapshot until the automatic background check finishes.
			deadline := time.Now().Add(2 * time.Second)
			for {
				page := e.page("").Get("/admin/pages/security-test").AssertOK().AssertInertia("Admin/CustomPage")
				var v any
				present := false
				if !tc.denied && !tc.disabled && !tc.only {
					v = page.Prop[map[string]any]("panel.security_updates")
					present = true
				} else {
					page.AssertPropMissing("panel.security_updates")
				}
				if tc.denied || tc.disabled || tc.only {
					if present {
						t.Fatalf("unexpected security prop: %#v", v)
					}
					break
				}
				shared, ok := v.(map[string]any)
				if ok && shared["status"] == status {
					count := float64(0)
					if tc.affected {
						count = 1
					}
					if shared["affected_count"] != count || shared["url"] != "/admin/system/security" {
						t.Fatalf("shared prop: %#v", shared)
					}
					for _, path := range []string{"/admin", "/admin/system/security"} {
						if got := e.page("").Get(path).AssertOK().Prop[map[string]any]("panel.security_updates"); got["status"] != status {
							t.Fatalf("%s: panel.security_updates = %#v", path, got)
						}
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("refresh did not finish: %#v", v)
				}
				time.Sleep(time.Millisecond)
			}
			if tc.disabled {
				e.page("").Get("/admin/system/security").AssertNotFound()
				if requests.Load() != 0 {
					t.Fatal("disabled panel contacted vulnerability database")
				}
				return
			}
			if tc.denied {
				e.page("").Get("/admin/system/security").AssertForbidden()
				e.http("").Post("/admin/system/security/check", nil).AssertForbidden()
				return
			}
			if tc.only {
				for {
					result := e.page("").Get("/admin/system/security").AssertOK().AssertInertia("Admin/SecurityUpdates")
					if result.Prop[string]("security.status") == "ok" {
						result.AssertPropMissing("panel.security_updates")
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("automatic check did not finish")
					}
					time.Sleep(time.Millisecond)
				}
			}
			// Waited for the automatic refresh before checking manually.
			e.http("").Post("/admin/system/security/check", nil).AssertStatus(http.StatusFound)
			page := e.page("").Get("/admin/system/security").AssertOK().AssertInertia("Admin/SecurityUpdates").AssertProp("security.status", status)
			if tc.affected {
				findings := page.Prop[[]map[string]any]("security.findings")
				if len(findings) != 1 || findings[0]["command"] != "go get toolchain@go1.27.5" {
					t.Fatalf("findings: %#v", findings)
				}
			}
			e.http("").Post("/admin/system/security/check", nil).AssertStatus(http.StatusTooManyRequests)
		})
	}
}

func TestSecurityUpdatesRBAC(t *testing.T) {
	cfg, _ := securityFixture(t, false)
	e := spSetup(t, func(p *asaka.Panel) {
		p.WithSecurityUpdates(cfg).WithRBAC(asaka.RBACConfig{ResolveUserID: func(r *web.Request) string { return r.Header.Get("X-User") }})
	})
	e.page("").Get("/admin/system/security").AssertForbidden()
	id, err := asaka.EnsureRole(e.ctx, "security-viewer", "Security viewer", asaka.RolePermissions{"system.security": {"view": true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := asaka.AssignRole(e.ctx, "7", id); err != nil {
		t.Fatal(err)
	}
	e.page("").Get("/admin/system/security").AssertOK()
}

func TestSecurityUpdatesDoctor(t *testing.T) {
	for _, down := range []bool{false, true} {
		t.Run(fmt.Sprint(down), func(t *testing.T) {
			cfg, _ := securityFixture(t, true)
			if down {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", 503) }))
				t.Cleanup(server.Close)
				cfg.DatabaseURL = server.URL
			}
			var panel *asaka.Panel
			e := spSetup(t, func(p *asaka.Panel) { panel = p; p.WithSecurityUpdates(cfg) })
			issues, err := panel.Doctor(e.ctx)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, issue := range issues {
				if issue.Resource == "system.security" {
					found = true
					if !strings.Contains(issue.Message, "go get toolchain@go1.27.5") {
						t.Fatalf("issue: %#v", issue)
					}
				}
			}
			if found == down {
				t.Fatalf("security issue found=%v, down=%v", found, down)
			}
			if down && !strings.Contains(strings.Join(panel.DoctorNotes(e.ctx), " "), "503") {
				t.Fatal("missing database error note")
			}
		})
	}
}

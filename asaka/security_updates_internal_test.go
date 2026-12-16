package asaka

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func TestSecurityVersionRanges(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    int
	}{{"v1.0.0", 0}, {"v1.2.0", 1}, {"v1.5.0", 0}} {
		t.Run(tt.version, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/index/modules.json":
					w.Write([]byte(`[{"path":"example.com/replaced","vulns":[{"id":"GO-TEST","modified":"now","fixed":"1.5.0"}]}]`))
				case "/ID/GO-TEST.json":
					w.Write([]byte(`{"summary":"Test","affected":[{"package":{"name":"example.com/replaced"},"ranges":[{"type":"SEMVER","events":[{"introduced":"1.1.0"},{"fixed":"1.5.0"}]}]}]}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			p := New("Admin", "/admin").WithSecurityUpdates(SecurityUpdates{DatabaseURL: server.URL, ProxyURL: server.URL, BuildInfo: func() (*debug.BuildInfo, bool) {
				return &debug.BuildInfo{GoVersion: "devel test", Deps: []*debug.Module{{Path: "example.com/original", Version: "v9.0.0", Replace: &debug.Module{Path: "example.com/replaced", Version: tt.version}}, {Path: "local", Replace: &debug.Module{Path: "../local"}}}}, true
			}})
			got, err := p.securityUpdates.check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Findings) != tt.want {
				t.Fatalf("findings: %+v", got)
			}
			if len(got.Notes) != 2 {
				t.Fatalf("notes: %v", got.Notes)
			}
		})
	}
}
func TestSecurityStandardLibraryAndFailure(t *testing.T) {
	down := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			http.Error(w, "down", 503)
			return
		}
		if r.URL.Path == "/index/modules.json" {
			w.Write([]byte(`[{"path":"stdlib","vulns":[{"id":"GO-TEST","fixed":"1.27.5"}]}]`))
			return
		}
		w.Write([]byte(`{"affected":[{"package":{"name":"stdlib"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"1.27.5"}]}]}]}`))
	}))
	defer server.Close()
	p := New("Admin", "/admin").WithSecurityUpdates(SecurityUpdates{DatabaseURL: server.URL, BuildInfo: func() (*debug.BuildInfo, bool) { return &debug.BuildInfo{GoVersion: "go1.27.4 X:boringcrypto"}, true }})
	s := p.securityUpdates
	s.refresh(context.Background())
	got := s.snapshot()
	if got.Status != "affected" || got.Findings[0].Command != "go get toolchain@go1.27.5" {
		t.Fatalf("%+v", got)
	}
	down = true
	s.refresh(context.Background())
	got = s.snapshot()
	if got.Status != "error" || len(got.Findings) != 1 || got.CheckedAt == nil {
		t.Fatalf("%+v", got)
	}
	s.mu.Lock()
	s.running = true
	s.mu.Unlock()
	if s.start(true) {
		t.Fatal("concurrent refresh")
	}
	s.mu.Lock()
	s.running = false
	s.manual = time.Now()
	s.mu.Unlock()
	if s.start(true) {
		t.Fatal("manual limit")
	}
}

func TestSecurityDisabledAndAuthorization(t *testing.T) {
	p := New("Admin", "/admin")
	if p.securityProps(nil) != nil || p.securityAllowed(nil) {
		t.Fatal("disabled security")
	}
	p.WithSecurityUpdates(SecurityUpdates{})
	if err := p.systemPagesError(); err == nil || !strings.Contains(err.Error(), "Authorize") {
		t.Fatal("missing Authorize accepted")
	}
	if p.securityProps(i18nRequest("")) != nil {
		t.Fatal("unauthorized prop")
	}
	if !roleAbilityAllowed("system.security", "view") || roleAbilityAllowed("system.security", "update") {
		t.Fatal("security permission abilities")
	}
}

func TestSecurityOKAndNewerAsaka(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index/modules.json" {
			w.Write([]byte(`[]`))
			return
		}
		w.Write([]byte(`{"Version":"v0.59.0"}`))
	}))
	defer server.Close()
	p := New("Admin", "/admin").WithSecurityUpdates(SecurityUpdates{DatabaseURL: server.URL, ProxyURL: server.URL, BuildInfo: func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{GoVersion: "go1.27.5", Deps: []*debug.Module{{Path: "github.com/qalainau/asaka", Version: "v0.58.0"}}}, true
	}})
	s := p.securityUpdates
	s.refresh(context.Background())
	got := s.snapshot()
	if got.Status != "ok" || got.NewerAsaka != "v0.59.0" {
		t.Fatalf("%+v", got)
	}
}

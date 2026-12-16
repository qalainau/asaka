package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"golang.org/x/mod/semver"
)

// SecurityUpdates checks public Go vulnerability files against this binary.
// Nothing about the app is sent anywhere: only the public module index,
// matching advisories, and Asaka's public proxy @latest file are fetched.
// Authorize is required; RBAC panels also require system.security.view.
type SecurityUpdates struct {
	Authorize        func(*web.Request) bool
	OnlyWhenAffected bool
	Interval         time.Duration
	DatabaseURL      string
	ProxyURL         string
	HTTPClient       *http.Client
	BuildInfo        func() (*debug.BuildInfo, bool)
}
type securityFinding struct {
	ID        string   `json:"id"`
	Aliases   []string `json:"aliases"`
	Summary   string   `json:"summary"`
	Module    string   `json:"module"`
	Installed string   `json:"installed"`
	Fixed     string   `json:"fixed"`
	URL       string   `json:"url"`
	Command   string   `json:"command"`
}
type securityResult struct {
	Status       string            `json:"status"`
	CheckedAt    *time.Time        `json:"checked_at"`
	Findings     []securityFinding `json:"findings"`
	Notes        []string          `json:"notes"`
	Error        string            `json:"error"`
	GoVersion    string            `json:"go_version"`
	AsakaVersion string            `json:"asaka_version"`
	NewerAsaka   string            `json:"newer_asaka"`
}
type securityOSV struct {
	ID       string
	Aliases  []string
	Summary  string
	Details  string
	Affected []struct {
		Package struct{ Name string }
		Ranges  []struct {
			Type   string
			Events []struct {
				Introduced string
				Fixed      string
			}
		}
	}
}
type securityState struct {
	config  SecurityUpdates
	mu      sync.Mutex
	checkMu sync.Mutex
	running bool
	manual  time.Time
	attempt time.Time
	result  securityResult
	cache   map[string]securityOSV
}

func (p *Panel) WithSecurityUpdates(c SecurityUpdates) *Panel {
	if c.Interval <= 0 {
		c.Interval = 24 * time.Hour
	}
	if c.DatabaseURL == "" {
		c.DatabaseURL = "https://vuln.go.dev"
	}
	if c.ProxyURL == "" {
		c.ProxyURL = "https://proxy.golang.org"
	}
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if c.BuildInfo == nil {
		c.BuildInfo = debug.ReadBuildInfo
	}
	p.securityUpdates = &securityState{config: c, result: securityResult{Status: "pending"}, cache: map[string]securityOSV{}}
	return p
}
func (p *Panel) securityAllowed(r *web.Request) bool {
	s := p.securityUpdates
	return s != nil && r != nil && s.config.Authorize != nil && s.config.Authorize(r) && (p.RBAC == nil || !p.RBAC.Enabled || systemRBAC(p, r, "system.security", "view"))
}
func (s *securityState) snapshot() securityResult { s.mu.Lock(); defer s.mu.Unlock(); return s.result }

// start serializes both automatic and manual refreshes. The network never holds mu.
func (s *securityState) start(manual bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.running || (manual && !s.manual.IsZero() && now.Sub(s.manual) < time.Minute) {
		return false
	}
	if !manual && !s.attempt.IsZero() && now.Sub(s.attempt) < s.config.Interval {
		return false
	}
	if manual {
		s.manual = now
	}
	s.running = true
	s.attempt = now
	go s.refresh(context.Background())
	return true
}
func (s *securityState) checkNow(ctx context.Context) bool {
	s.mu.Lock()
	now := time.Now()
	if s.running || (!s.manual.IsZero() && now.Sub(s.manual) < time.Minute) {
		s.mu.Unlock()
		return false
	}
	s.manual = now
	s.attempt = now
	s.running = true
	s.mu.Unlock()
	s.refresh(ctx)
	return true
}

func (s *securityState) refresh(ctx context.Context) {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	result, err := s.check(ctx)
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		result = s.result
		result.Status = "error"
		result.Error = err.Error()
	} else {
		result.CheckedAt = &now
	}
	// On errors preserve the successful check time and findings; throttle retries too.
	s.result = result
	s.running = false
}
func (s *securityState) get(ctx context.Context, url string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := s.config.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("security database: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(dest)
}
func securityVersion(v string) string {
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return v
}
func (s *securityState) check(ctx context.Context) (securityResult, error) {
	out := securityResult{Status: "ok", Findings: []securityFinding{}, Notes: []string{}}
	info, ok := s.config.BuildInfo()
	if !ok || info == nil {
		return out, fmt.Errorf("build information unavailable")
	}
	out.GoVersion = info.GoVersion
	modules := map[string]string{}
	gv := securityVersion(strings.TrimPrefix(strings.Split(info.GoVersion, " ")[0], "go"))
	if semver.IsValid(gv) {
		modules["stdlib"] = gv
	} else {
		out.Notes = append(out.Notes, "Skipped Go version: "+info.GoVersion)
	}
	for _, m := range info.Deps {
		if m.Replace != nil {
			m = m.Replace
		}
		if !semver.IsValid(m.Version) {
			out.Notes = append(out.Notes, "Skipped module: "+m.Path+" "+m.Version)
			continue
		}
		modules[m.Path] = m.Version
	}
	out.AsakaVersion = modules["github.com/qalainau/asaka"]
	var index []struct {
		Path  string
		Vulns []struct {
			ID       string
			Modified string
			Fixed    string
		}
	}
	if err := s.get(ctx, strings.TrimRight(s.config.DatabaseURL, "/")+"/index/modules.json", &index); err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for _, m := range index {
		installed, ok := modules[m.Path]
		if !ok {
			continue
		}
		for _, v := range m.Vulns {
			if v.Fixed != "" && semver.IsValid(securityVersion(v.Fixed)) && semver.Compare(installed, securityVersion(v.Fixed)) >= 0 {
				continue
			}
			key := v.ID + "@" + v.Modified
			osv, ok := s.cache[key]
			if !ok {
				if strings.ContainsAny(v.ID, "/\\") {
					return out, fmt.Errorf("invalid advisory ID")
				}
				if err := s.get(ctx, strings.TrimRight(s.config.DatabaseURL, "/")+"/ID/"+v.ID+".json", &osv); err != nil {
					return out, err
				}
				s.cache[key] = osv
			}
			for _, a := range osv.Affected {
				if a.Package.Name != m.Path {
					continue
				}
				for _, r := range a.Ranges {
					if r.Type != "SEMVER" {
						continue
					}
					affected := false
					fixed := ""
					for _, e := range r.Events {
						if e.Introduced != "" {
							affected = e.Introduced == "0" || semver.Compare(installed, securityVersion(e.Introduced)) >= 0
						}
						if e.Fixed != "" {
							if affected && semver.Compare(installed, securityVersion(e.Fixed)) < 0 {
								fixed = securityVersion(e.Fixed)
								break
							}
							affected = false
						}
					}
					if !affected || seen[v.ID+":"+m.Path] {
						continue
					}
					seen[v.ID+":"+m.Path] = true
					summary := osv.Summary
					if summary == "" {
						summary = strings.Split(osv.Details, "\n")[0]
					}
					cmd := ""
					if fixed != "" {
						cmd = "go get " + m.Path + "@" + fixed
						if m.Path == "stdlib" {
							cmd = "go get toolchain@go" + strings.TrimPrefix(fixed, "v")
						}
					}
					out.Findings = append(out.Findings, securityFinding{v.ID, osv.Aliases, summary, m.Path, installed, fixed, "https://pkg.go.dev/vuln/" + v.ID, cmd})
				}
			}
		}
	}
	if len(out.Findings) > 0 {
		out.Status = "affected"
	}
	if out.AsakaVersion != "" {
		var latest struct{ Version string }
		if s.get(ctx, strings.TrimRight(s.config.ProxyURL, "/")+"/github.com/qalainau/asaka/@latest", &latest) == nil && semver.IsValid(latest.Version) && semver.Compare(latest.Version, out.AsakaVersion) > 0 {
			out.NewerAsaka = latest.Version
		}
	}
	return out, nil
}
func (p *Panel) securityProps(r *web.Request) any {
	if !p.securityAllowed(r) {
		return nil
	}
	s := p.securityUpdates
	s.start(false)
	v := s.snapshot()
	if s.config.OnlyWhenAffected && v.Status != "affected" {
		return nil
	}
	return map[string]any{"status": v.Status, "affected_count": len(v.Findings), "checked_at": v.CheckedAt, "url": p.Prefix + "/system/security"}
}
func (p *Panel) mountSecurityUpdates(route *routing.Router) {
	if p.securityUpdates == nil {
		return
	}
	guard := func(h func(*web.Request) *web.Response) func(*web.Request) *web.Response {
		return p.withGuard(func(r *web.Request) *web.Response {
			if !p.securityAllowed(r) {
				return web.Abort(403)
			}
			return h(r)
		})
	}
	route.Get(p.Prefix+"/system/security", guard(func(r *web.Request) *web.Response {
		props := p.sharedPageProps(r)
		props["security"] = p.securityUpdates.snapshot()
		return inertia.Render("Admin/SecurityUpdates", inertia.Props(props))
	}))
	route.Post(p.Prefix+"/system/security/check", guard(func(r *web.Request) *web.Response {
		if !p.securityUpdates.checkNow(r) {
			return web.Abort(429)
		}
		return web.Redirect(p.Prefix + "/system/security")
	}))
}

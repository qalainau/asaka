package asaka

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/web"
)

// LoginAttackAlerts detects panel-wide password spraying. State is local to one process.
type LoginAttackAlerts struct {
	Window           time.Duration
	Failures         int
	DistinctAccounts int
	Cooldown         time.Duration
}
type loginAttackFailure struct {
	at        time.Time
	email, ip string
}
type loginAttackState struct {
	sync.Mutex
	cfg       LoginAttackAlerts
	failures  []loginAttackFailure
	lastAlert time.Time
}

// WithLoginAttackAlerts enables background external notifications for suspected spraying.
func (p *Panel) WithLoginAttackAlerts(cfg LoginAttackAlerts) *Panel {
	if cfg.Window <= 0 {
		cfg.Window = 10 * time.Minute
	}
	if cfg.Failures <= 0 {
		cfg.Failures = 50
	}
	if cfg.DistinctAccounts <= 0 {
		cfg.DistinctAccounts = 10
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = time.Hour
	}
	p.loginAttackAlerts = &loginAttackState{cfg: cfg}
	return p
}

func (p *Panel) recordLoginAttack(r *web.Request, email string) {
	s := p.loginAttackAlerts
	if s == nil {
		return
	}
	now := date.Now(r)
	s.Lock()
	start := 0
	for start < len(s.failures) && !s.failures[start].at.After(now.Add(-s.cfg.Window)) {
		start++
	}
	s.failures = append(s.failures[:0], s.failures[start:]...)
	s.failures = append(s.failures, loginAttackFailure{now, strings.ToLower(strings.TrimSpace(email)), r.IP()})
	// Bound memory under a large attack: the newest failures are enough to decide.
	if limit := max(s.cfg.Failures*20, 10000); len(s.failures) > limit {
		s.failures = append(s.failures[:0], s.failures[len(s.failures)-limit:]...)
	}
	accounts, ips := map[string]bool{}, map[string]int{}
	for _, f := range s.failures {
		accounts[f.email] = true
		ips[f.ip]++
	}
	if len(s.failures) < s.cfg.Failures || len(accounts) < s.cfg.DistinctAccounts || (!s.lastAlert.IsZero() && now.Sub(s.lastAlert) < s.cfg.Cooldown) {
		s.Unlock()
		return
	}
	s.lastAlert = now
	count, distinct, window := len(s.failures), len(accounts), s.cfg.Window
	s.Unlock()
	sources := make([]string, 0, len(ips))
	for ip := range ips {
		sources = append(sources, ip)
	}
	sort.Slice(sources, func(i, j int) bool {
		if ips[sources[i]] == ips[sources[j]] {
			return sources[i] < sources[j]
		}
		return ips[sources[i]] > ips[sources[j]]
	})
	if len(sources) > 5 {
		sources = sources[:5]
	}
	for i, ip := range sources {
		sources[i] = fmt.Sprintf("%s (%d)", ip, ips[ip])
	}
	fields := map[string]string{"failures": fmt.Sprint(count), "distinct_accounts": fmt.Sprint(distinct), "window": window.String(), "top_source_ips": strings.Join(sources, ", ")}
	msg := ExternalMessage{Title: "Possible password spraying on " + p.Title, Tone: "warning", Channel: "login_attack", Fields: fields}
	slog.WarnContext(r, msg.Title, "failures", count, "distinct_accounts", distinct, "window", window, "top_source_ips", fields["top_source_ips"])
	ctx := context.WithoutCancel(r)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_ = p.DispatchExternalNotification(ctx, msg)
	}()
}

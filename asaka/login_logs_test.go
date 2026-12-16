package asaka_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
)

type loginLogRow struct {
	Panel     string
	Event     string
	UserID    string
	Email     string
	IPAddress string
	UserAgent string
	Reason    string
	RequestID string
}

func fetchLoginLogs(t *testing.T, ctx context.Context) []loginLogRow {
	t.Helper()
	rows, err := db.From(ctx).QueryContext(ctx,
		`SELECT panel, event, user_id, email, ip_address, user_agent, reason, request_id FROM asaka_login_logs ORDER BY id ASC`,
	)
	if err != nil {
		t.Fatalf("query asaka_login_logs: %v", err)
	}
	defer rows.Close()
	var out []loginLogRow
	for rows.Next() {
		var r loginLogRow
		if err := rows.Scan(&r.Panel, &r.Event, &r.UserID, &r.Email, &r.IPAddress, &r.UserAgent, &r.Reason, &r.RequestID); err != nil {
			t.Fatalf("scan login log: %v", err)
		}
		out = append(out, r)
	}
	return out
}

func TestLoginLogs_WithAccounts_RecordsEventsAndMetadata(t *testing.T) {
	var hooked []asaka.LoginLogEntry
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		p.WithLoginLogs(asaka.LoginLogConfig{
			RegisterResource: true,
			OnEvent: func(_ context.Context, entry asaka.LoginLogEntry) {
				hooked = append(hooked, entry)
			},
		})
	})

	req := func() *laraveltest.Client {
		return c.WithHeader("User-Agent", "AsakaTestBrowser/1.0").WithHeader("X-Request-ID", "req-login-001")
	}

	// 1. Failed login
	req().PostJSON("/accounts/login", map[string]any{
		"email":    "Taylor@Example.com",
		"password": "wrong-password",
	}).AssertStatus(http.StatusUnprocessableEntity)

	// 2. Successful login
	req().PostJSON("/accounts/login", map[string]any{
		"email":    "taylor@example.com",
		"password": "password",
	}).AssertOK()

	// 3. Read-only resource check: view allowed, create/delete forbidden
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/login-logs").AssertOK()
	c.PostJSON("/accounts/login-logs", map[string]any{"event": "forged"}).AssertStatus(http.StatusForbidden)
	c.Delete("/accounts/login-logs/1").AssertStatus(http.StatusForbidden)

	// 4. Logout
	req().Post("/accounts/logout", nil).AssertStatus(http.StatusFound)

	logs := fetchLoginLogs(t, c.Context())
	if len(logs) != 3 {
		t.Fatalf("expected 3 login log rows, got %d: %+v", len(logs), logs)
	}
	uid := strconv.FormatInt(u.ID, 10)

	if logs[0].Event != asaka.LoginEventFailed || logs[0].Reason != "invalid_credentials" || logs[0].Email != "taylor@example.com" || logs[0].UserID != uid {
		t.Errorf("unexpected failed log: %+v", logs[0])
	}
	if logs[0].IPAddress == "" || logs[0].UserAgent != "AsakaTestBrowser/1.0" || logs[0].RequestID != "req-login-001" {
		t.Errorf("expected ip/ua/request_id on failed log, got: %+v", logs[0])
	}

	if logs[1].Event != asaka.LoginEventSucceeded || logs[1].UserID != uid || logs[1].Email != "taylor@example.com" || logs[1].Reason != "" {
		t.Errorf("unexpected succeeded log: %+v", logs[1])
	}
	if logs[1].IPAddress == "" || logs[1].UserAgent != "AsakaTestBrowser/1.0" {
		t.Errorf("expected ip/ua on succeeded log, got: %+v", logs[1])
	}

	if logs[2].Event != asaka.LoginEventLogout || logs[2].UserID != uid || logs[2].Email != "taylor@example.com" {
		t.Errorf("unexpected logout log: %+v", logs[2])
	}

	if len(hooked) != 3 || hooked[1].ID == 0 || hooked[1].Event != asaka.LoginEventSucceeded {
		t.Errorf("expected 3 OnEvent hook calls with IDs, got: %+v", hooked)
	}
}

func TestLoginLogs_WithLegacyAuth_RecordsEvents(t *testing.T) {
	c, _, u := acSetup(t, true, func(p *asaka.Panel) {
		p.WithLoginLogs(asaka.LoginLogConfig{})
	})

	c.WithHeader("User-Agent", "LegacyUA/2.0").PostJSON("/accounts/login", map[string]any{
		"email":    "taylor@example.com",
		"password": "bad",
	}).AssertStatus(http.StatusUnprocessableEntity)

	c.WithHeader("User-Agent", "LegacyUA/2.0").PostJSON("/accounts/login", map[string]any{
		"email":    "taylor@example.com",
		"password": "password",
	}).AssertOK()

	c.WithHeader("User-Agent", "LegacyUA/2.0").Post("/accounts/logout", nil).AssertStatus(http.StatusFound)

	logs := fetchLoginLogs(t, c.Context())
	if len(logs) != 3 {
		t.Fatalf("expected 3 login logs for legacy auth, got %d: %+v", len(logs), logs)
	}
	uid := strconv.FormatInt(u.ID, 10)
	if logs[0].Event != asaka.LoginEventFailed || logs[1].Event != asaka.LoginEventSucceeded || logs[2].Event != asaka.LoginEventLogout {
		t.Errorf("unexpected event sequence: %+v", logs)
	}
	if logs[1].UserID != uid || logs[1].IPAddress == "" || logs[1].UserAgent != "LegacyUA/2.0" {
		t.Errorf("unexpected metadata on legacy login: %+v", logs[1])
	}
}

func TestLoginLogs_RateLimitedAndPrune(t *testing.T) {
	c, p, _ := acSetup(t, false, func(p *asaka.Panel) {
		p.WithLoginLogs(asaka.LoginLogConfig{})
	})

	// 5 failed attempts + 1 rate-limited attempt (limit is 5/min per email+IP).
	for i := 0; i < 5; i++ {
		c.PostJSON("/accounts/login", map[string]any{
			"email":    "unknown@example.com",
			"password": "wrong",
		}).AssertStatus(http.StatusUnprocessableEntity)
	}
	c.PostJSON("/accounts/login", map[string]any{
		"email":    "unknown@example.com",
		"password": "wrong",
	}).AssertStatus(http.StatusTooManyRequests)

	logs := fetchLoginLogs(t, c.Context())
	if len(logs) != 6 {
		t.Fatalf("expected 6 login log rows (5 failed + 1 rate limited), got %d", len(logs))
	}
	if logs[5].Event != asaka.LoginEventRateLimited || logs[5].Reason != "rate_limited" {
		t.Errorf("expected rate_limited event, got: %+v", logs[5])
	}

	// Backdate the first 3 rows and prune logs older than 30 days.
	oldTime := time.Now().UTC().Add(-45 * 24 * time.Hour)
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE asaka_login_logs SET created_at = ? WHERE id <= 3`, oldTime); err != nil {
		t.Fatalf("backdate logs: %v", err)
	}
	deleted, err := p.PruneLoginLogs(c.Context(), 30*24*time.Hour)
	if err != nil {
		t.Fatalf("PruneLoginLogs: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("expected 3 pruned rows, got %d", deleted)
	}
	remaining := fetchLoginLogs(t, c.Context())
	if len(remaining) != 3 {
		t.Fatalf("expected 3 remaining rows, got %d", len(remaining))
	}
}

package asaka_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/auth"
	"go.laravel.com/web"
)

func TestAPIThirdReviewGuard4xx(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 422, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var logs bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(old)
			c := apiClient(t, func(p *asaka.Panel) {
				p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(*web.Request) (*RsUser, error) {
					return nil, fmt.Errorf("bad token: %w", &web.Error{Status: status, Message: "private token details"})
				}), PerMinute: 1000})
			}).Freeze()
			for i := 0; i < 60; i++ {
				c.WithToken("bad").Get("/api/admin/").AssertStatus(401).AssertHeaderContains("Content-Type", "application/json").AssertDontSee("private token details")
			}
			c.WithToken("bad").Get("/api/admin/").AssertStatus(429).AssertHeader("Retry-After", "1")
			if strings.Contains(logs.String(), "API request guard failed") {
				t.Fatal("4xx guard failure logged as an internal error")
			}
		})
	}
}

func TestAPIThirdReviewHardGuardCeiling(t *testing.T) {
	calls := 0
	c := apiClient(t, func(p *asaka.Panel) {
		p.WithAPI(asaka.APIConfig{Guard: auth.Via(func(r *web.Request) (*RsUser, error) {
			calls++
			if r.BearerToken() == "test" {
				return &RsUser{ID: 1}, nil
			}
			return nil, nil
		}), PerMinute: 1000})
	}).Freeze()
	for i := 0; i < 600; i++ {
		status := 401
		if i >= 60 {
			status = 429
		}
		c.WithToken("bad").Get("/api/admin/").AssertStatus(status)
		if i == 60 {
			c.WithToken("test").Get("/api/admin/").AssertStatus(200)
		}
	}
	before := calls
	for _, token := range []string{"bad", "test"} {
		c.WithToken(token).Get("/api/admin/").AssertStatus(429).AssertHeader("Retry-After", "60")
	}
	c.Travel(30*time.Second).WithToken("test").Get("/api/admin/").AssertStatus(429).AssertHeader("Retry-After", "30")
	if calls != before {
		t.Fatalf("guard ran past ceiling: %d calls, want %d", calls, before)
	}
	c.Travel(30 * time.Second).WithToken("test").Get("/api/admin/").AssertStatus(200)
	c.WithToken("bad").Get("/api/admin/").AssertStatus(401)
}

func TestAPIThirdReviewPageBounds(t *testing.T) {
	c := apiClient(t)
	apiSeed(t, c, 1, "Alpha")
	for _, tc := range []struct{ page, message string }{
		{"99999999999999999999", "at most 1000000"},
		{"0", "must be at least 1"},
		{"-3", "must be at least 1"},
	} {
		c.WithToken("test").Get("/api/admin/docs?page=" + tc.page).AssertStatus(422).AssertSee(tc.message)
		c.ActingAs(&RsUser{ID: 1}).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/admin/docs?page=" + tc.page).AssertStatus(200).AssertSee(`"current_page":1`)
	}
	c.WithToken("test").Get("/api/admin/docs").AssertStatus(200)
}

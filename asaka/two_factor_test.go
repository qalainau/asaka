package asaka_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"go.laravel.com/auth"
	"go.laravel.com/mailtest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
)

func tfCode(secret string, at time.Time) string {
	b, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/30))
	m := hmac.New(sha1.New, b)
	m.Write(counter[:])
	s := m.Sum(nil)
	o := s[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(s[o:o+4])&0x7fffffff)%1000000)
}
func tfSetup(t *testing.T, required bool) (*laraveltest.Client, AcUser, string, []string) {
	t.Helper()
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{RequireTwoFactor: required})
		p.WithLoginLogs(asaka.LoginLogConfig{})
	})
	acLogin(c, u.Email, "password")
	res := c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "enable"}).AssertOK()
	var setup struct {
		Secret string
		URI    string `json:"otpauth_uri"`
	}
	if err := json.Unmarshal([]byte(res.Body), &setup); err != nil {
		t.Fatal(err)
	}
	if len(setup.Secret) != 32 || !strings.HasPrefix(setup.URI, "otpauth://totp/") {
		t.Fatalf("bad setup: %+v", setup)
	}
	c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "confirm", "code": "wrong"}).AssertStatus(422)
	res = c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "confirm", "code": tfCode(setup.Secret, date.Now(c.Context()))}).AssertOK()
	var result struct {
		Codes []string `json:"recovery_codes"`
	}
	json.Unmarshal([]byte(res.Body), &result)
	if len(result.Codes) != 8 {
		t.Fatal("expected eight recovery codes")
	}
	var encrypted, hashed string
	if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT secret,recovery_codes FROM asaka_two_factor WHERE user_id=?`, u.AuthIdentifier()).Scan(&encrypted, &hashed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, setup.Secret) || strings.Contains(hashed, result.Codes[0]) {
		t.Fatal("plaintext credentials stored")
	}
	return c, u, setup.Secret, result.Codes
}
func TestTwoFactorLoginRecoveryAndReplay(t *testing.T) {
	c, u, secret, codes := tfSetup(t, false)
	c.PostJSON("/accounts/logout", nil).AssertOK()
	before := string(c.Get("/session-id").Body)
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK().AssertSee("/two-factor-challenge")
	if string(c.Get("/session-id").Body) != before {
		t.Fatal("pending login rotated session")
	}
	c.GetJSON("/accounts").AssertUnauthorized()
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(422).AssertSee("The code is invalid or has already been used.").AssertDontSee("current password")
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": tfCode(secret, date.Now(c.Context()))}).AssertStatus(422)
	c.Travel(30 * time.Second)
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": tfCode(secret, date.Now(c.Context()))}).AssertOK()
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts").AssertOK()
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": codes[0], "recovery": true}).AssertOK()
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": codes[0], "recovery": true}).AssertStatus(422)
	var n int
	db.From(c.Context()).QueryRowContext(c.Context(), `SELECT COUNT(*) FROM asaka_login_logs WHERE reason='two_factor_invalid'`).Scan(&n)
	if n < 3 {
		t.Fatalf("missing failure logs: %d", n)
	}
}
func TestTwoFactorExpiryRateLimitAndNewLogin(t *testing.T) {
	c, u, _, codes := tfSetup(t, false)
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	c.Travel(6 * time.Minute)
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": codes[0], "recovery": true}).AssertOK().AssertSee("/login")
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	for i := 0; i < 5; i++ {
		c.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(422)
	}
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": codes[0], "recovery": true}).AssertStatus(429)
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
	c.Get("/accounts/two-factor-challenge").AssertRedirect("/accounts/login")
}
func TestRequireTwoFactorAndDisable(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) { asaka.WithAccounts(p, asaka.Accounts[AcUser]{RequireTwoFactor: true}) })
	acLogin(c, u.Email, "password")
	c.Get("/accounts").AssertRedirect("/accounts/profile#security")
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertOK()
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c, _, _, _ = tfSetup(t, true)
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts").AssertOK()
	c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "disable", "current_password": "wrong"}).AssertStatus(422)
	c.Travel(time.Minute)
	c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "regenerate", "current_password": "password"}).AssertOK().AssertSee("recovery_codes")
	c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "disable", "current_password": "password"}).AssertOK()
	c.Get("/accounts").AssertRedirect("/accounts/profile#security")
}

func TestTwoFactorPasswordResetPreservesSetup(t *testing.T) {
	c, u, _, codes := tfSetup(t, false)
	c.PostJSON("/accounts/logout", nil).AssertOK()
	emails := mailtest.New(c)
	c.PostJSON("/accounts/forgot-password", map[string]any{"email": u.Email}).AssertOK()
	messages := emails.Queued[auth.ResetPasswordEmail]()
	if len(messages) != 1 {
		t.Fatal("missing reset email")
	}
	link, err := url.Parse(messages[0].Mailable.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.PostJSON("/accounts/reset-password", map[string]any{"email": u.Email, "token": strings.TrimPrefix(link.Path, "/accounts/reset-password/"), "password": "new-password", "password_confirmation": "new-password"}).AssertOK()
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "new-password"}).AssertOK().AssertSee("/two-factor-challenge")
	c.GetJSON("/accounts").AssertUnauthorized()
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": codes[0], "recovery": true}).AssertOK()
}
func TestTwoFactorChallengeCountsAcrossIPs(t *testing.T) {
	c, u, _, _ := tfSetup(t, false)
	c.PostJSON("/accounts/logout", nil).AssertOK()
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	for i := 0; i < 20; i++ {
		if i > 0 && i%5 == 0 {
			c.Travel(time.Minute)
		}
		c.WithIP(fmt.Sprintf("198.51.100.%d", i+1)).PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(422)
	}
	// The rate limiter replenishes one account attempt during the three-minute travel.
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(429)
	c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(429).AssertSee("Too many failed sign-ins for this account")
}

func TestTwoFactorAllowedCanRefuseConfirming(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{TwoFactorAllowed: func(context.Context, *AcUser) error {
			return errors.New("The demo account cannot turn on two-factor authentication.")
		}})
	})
	acLogin(c, u.Email, "password")
	res := c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "enable"}).AssertOK()
	var setup struct{ Secret string }
	if err := json.Unmarshal([]byte(res.Body), &setup); err != nil {
		t.Fatal(err)
	}
	refused := c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "confirm", "code": tfCode(setup.Secret, date.Now(c.Context()))}).AssertStatus(422)
	if !strings.Contains(refused.Body, "cannot turn on two-factor") {
		t.Fatalf("refusal message missing: %s", refused.Body)
	}
	var confirmed sql.NullTime
	if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT confirmed_at FROM asaka_two_factor WHERE user_id=?`, u.AuthIdentifier()).Scan(&confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed.Valid {
		t.Fatal("two-factor was confirmed despite TwoFactorAllowed refusing it")
	}
}

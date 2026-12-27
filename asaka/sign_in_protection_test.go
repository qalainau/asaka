package asaka_test

import (
	"context"
	"fmt"
	"go.laravel.com/auth"
	"go.laravel.com/mailtest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
)

func TestAccountFailureLimitAcrossIPs(t *testing.T) {
	for _, email := range []string{"taylor@example.com", "missing@example.com"} {
		t.Run(email, func(t *testing.T) {
			c, _, _ := acSetup(t, false, nil)
			for i := 1; i <= 20; i++ {
				c.WithIP(fmt.Sprintf("203.0.113.%d", i)).PostJSON("/accounts/login", map[string]any{"email": email, "password": "wrong"}).AssertStatus(422)
			}
			c.WithIP("203.0.113.21").PostJSON("/accounts/login", map[string]any{"email": email, "password": "wrong"}).
				AssertStatus(429).AssertSee("Too many failed sign-ins for this account")
		})
	}
}

func TestAccountFailureLimitSuccessfulLoginClears(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	for i := 1; i <= 19; i++ {
		c.WithIP(fmt.Sprintf("203.0.113.%d", i)).PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
	}
	c.WithIP("203.0.113.20").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	c.PostJSON("/accounts/logout", nil).AssertOK()
	for i := 1; i <= 20; i++ {
		c.WithIP(fmt.Sprintf("198.51.100.%d", i)).PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
	}
	c.WithIP("198.51.100.21").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(429)
}

func TestAccountFailureLimitConfiguration(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{AccountFailureLimit: 2, AccountFailureWindow: time.Minute})
	})
	for i := 1; i <= 2; i++ {
		c.WithIP(fmt.Sprintf("203.0.113.%d", i)).PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
	}
	c.WithIP("203.0.113.3").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(429)
	c.Travel(2 * time.Minute)
	c.WithIP("203.0.113.4").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
}

type signInNotifier struct{ messages chan asaka.ExternalMessage }

func (*signInNotifier) Name() string { return "test" }
func (n *signInNotifier) Send(_ context.Context, msg asaka.ExternalMessage) error {
	n.messages <- msg
	return nil
}

func TestLoginAttackAlertsThresholdAndCooldown(t *testing.T) {
	n := &signInNotifier{messages: make(chan asaka.ExternalMessage, 10)}
	c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
		p.WithExternalNotifiers(n).WithLoginAttackAlerts(asaka.LoginAttackAlerts{})
	})
	for i := 0; i < 49; i++ {
		c.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).PostJSON("/accounts/login", map[string]any{"email": fmt.Sprintf("missing%d@example.com", i%10), "password": "wrong"}).AssertStatus(422)
	}
	select {
	case <-n.messages:
		t.Fatal("alert below threshold")
	default:
	}
	c.WithIP("203.0.113.50").PostJSON("/accounts/login", map[string]any{"email": "missing9@example.com", "password": "wrong"}).AssertStatus(422)
	select {
	case msg := <-n.messages:
		if msg.Title != "Possible password spraying on Accounts" || msg.Fields["failures"] != "50" || msg.Fields["distinct_accounts"] != "10" {
			t.Fatalf("unexpected alert: %+v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing alert")
	}
	for i := 0; i < 50; i++ {
		c.WithIP(fmt.Sprintf("198.51.100.%d", i+1)).PostJSON("/accounts/login", map[string]any{"email": fmt.Sprintf("other%d@example.com", i%10), "password": "wrong"}).AssertStatus(422)
	}
	select {
	case <-n.messages:
		t.Fatal("alert during cooldown")
	default:
	}
}

func TestLoginAttackAlertsRequireNotifiers(t *testing.T) {
	p := asaka.New("Accounts", "/accounts").WithLoginAttackAlerts(asaka.LoginAttackAlerts{})
	asaka.WithAccounts(p, asaka.Accounts[AcUser]{})
	defer func() {
		if recover() == nil {
			t.Fatal("expected configuration error")
		}
	}()
	p.Mount(nil)
}

func TestAccountFailurePasswordResetClears(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	emails := mailtest.New(c)
	for i := 1; i <= 20; i++ {
		c.WithIP(fmt.Sprintf("203.0.113.%d", i)).PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
	}
	c.WithIP("203.0.113.21").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertStatus(429)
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
	acLogin(c, u.Email, "new-password")
}
func TestLoginAttackAlertsDistinctThreshold(t *testing.T) {
	n := &signInNotifier{messages: make(chan asaka.ExternalMessage, 10)}
	c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
		p.WithExternalNotifiers(n).WithLoginAttackAlerts(asaka.LoginAttackAlerts{Failures: 5, DistinctAccounts: 2})
	})
	for i := 0; i < 5; i++ {
		c.WithIP(fmt.Sprintf("203.0.113.%d", i+1)).PostJSON("/accounts/login", map[string]any{"email": "one@example.com", "password": "wrong"}).AssertStatus(422)
	}
	select {
	case <-n.messages:
		t.Fatal("alert below distinct threshold")
	case <-time.After(20 * time.Millisecond):
	}
	c.WithIP("203.0.113.6").PostJSON("/accounts/login", map[string]any{"email": "two@example.com", "password": "wrong"}).AssertStatus(422)
	select {
	case <-n.messages:
	case <-time.After(5 * time.Second):
		t.Fatal("missing alert at both thresholds")
	}
}

func TestLoginLimitsIPv6ByNetwork(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, _ := acSetup(t, legacy, nil)
			c.Freeze()
			body := map[string]any{"email": "missing@example.com", "password": "wrong"}
			for i := 1; i <= 5; i++ {
				c.WithIP(fmt.Sprintf("2001:db8::%d", i)).PostJSON("/accounts/login", body).AssertStatus(422)
			}
			c.WithIP("2001:db8::6").PostJSON("/accounts/login", body).AssertStatus(429).AssertHeader("Retry-After", "12")
			c.WithIP("2001:db8:0:1::1").PostJSON("/accounts/login", body).AssertStatus(422)
		})
	}
}

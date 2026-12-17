package asaka_test

import (
	"context"
	"encoding/json"
	"fmt"
	"go.laravel.com/date"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/mailtest"
	"go.laravel.com/model"
)

func recordAccountEvent[E any](out *[]string) laravel.Listener {
	return laravel.Listen(func(_ context.Context, e E) error {
		name := reflect.TypeOf(e).Name()
		if i := strings.Index(name, "["); i >= 0 {
			name = name[:i]
		}
		*out = append(*out, name)
		return nil
	})
}

// Discovery deliberately logs every event, including session middleware events.
func TestAccountEventsExact(t *testing.T) { accountEventFlows(t, true) }

func TestAccountEventsDiscovery(t *testing.T) { accountEventFlows(t, false) }
func accountEventFlows(t *testing.T, exact bool) {
	for _, flow := range []string{"login", "wrong_password", "unknown_email", "ip_throttle", "account_throttle", "email_throttle", "two_factor", "logout", "register", "forgot_reset", "verify", "update_password"} {
		t.Run(flow, func(t *testing.T) {
			got := []string{}
			c, _, u := acSetup(t, false, func(p *asaka.Panel) {
				limit := 1
				if flow == "email_throttle" {
					limit = -1
				}
				asaka.WithAccounts(p, asaka.Accounts[AcUser]{AccountFailureLimit: limit, Register: func(ctx context.Context, in asaka.Registration) (*AcUser, error) {
					h, err := hash.Make(ctx, in.Password)
					if err != nil {
						return nil, err
					}
					u := AcUser{Name: in.Name, Email: in.Email, Password: h}
					return &u, model.Create(ctx, &u)
				}})
			}, func(o *laravel.Options) {
				o.Listeners = []laravel.Listener{
					recordAccountEvent[auth.Registered[AcUser]](&got), recordAccountEvent[auth.LoginThrottled](&got), recordAccountEvent[auth.AttemptingLogin](&got), recordAccountEvent[auth.CredentialsValidated[AcUser]](&got), recordAccountEvent[auth.LoginFailed[AcUser]](&got), recordAccountEvent[auth.LoggedIn[AcUser]](&got), recordAccountEvent[auth.UserAuthenticated[AcUser]](&got), recordAccountEvent[auth.LoggedOut[AcUser]](&got), recordAccountEvent[auth.CurrentDeviceLoggedOut[AcUser]](&got), recordAccountEvent[auth.OtherDevicesLoggedOut[AcUser]](&got), recordAccountEvent[auth.PasswordResetLinkSent[AcUser]](&got), recordAccountEvent[auth.PasswordReset[AcUser]](&got), recordAccountEvent[auth.EmailVerified[AcUser]](&got),
				}
			})
			check := func(label string, want ...string) {
				t.Helper()
				t.Logf("%s: %v", label, got)
				if exact && !reflect.DeepEqual(got, append([]string{}, want...)) {
					t.Errorf("%s: got %v want %v", label, got, want)
				}
				got = []string{}
			}
			login := func() { acLogin(c, u.Email, "password") }
			switch flow {
			case "login":
				login()
				check(flow, "CredentialsValidated", "LoggedIn", "UserAuthenticated")
			case "wrong_password", "unknown_email":
				email := u.Email
				if flow == "unknown_email" {
					email = "missing@example.com"
				}
				c.PostJSON("/accounts/login", map[string]any{"email": email, "password": "wrong"}).AssertStatus(422)
				check(flow, "LoginFailed")
			case "ip_throttle":
				c.Freeze()
				for i := range 60 {
					c.PostJSON("/accounts/login", map[string]any{"email": fmt.Sprintf("missing%d@example.com", i), "password": "wrong"}).AssertStatus(422)
				}
				got = []string{}
				c.PostJSON("/accounts/login", map[string]any{"email": "last@example.com", "password": "wrong"}).AssertStatus(429)
				check(flow, "LoginThrottled")
			case "email_throttle":
				for range 5 {
					c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
				}
				got = []string{}
				c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertStatus(429)
				check(flow, "LoginThrottled")
			case "account_throttle":
				c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
				got = []string{}
				c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertStatus(429)
				check(flow, "LoginThrottled")
			case "logout":
				login()
				got = []string{}
				c.PostJSON("/accounts/logout", nil).AssertOK()
				check(flow, "UserAuthenticated", "CurrentDeviceLoggedOut")
			case "register":
				mailtest.New(c)
				c.PostJSON("/accounts/register", map[string]any{"name": "New", "email": "new@example.com", "password": "password"}).AssertOK()
				check(flow, "Registered", "LoggedIn", "UserAuthenticated")
			case "forgot_reset":
				emails := mailtest.New(c)
				c.PostJSON("/accounts/forgot-password", map[string]any{"email": u.Email}).AssertOK()
				check("forgot", "PasswordResetLinkSent")
				messages := emails.Queued[auth.ResetPasswordEmail]()
				if len(messages) != 1 {
					t.Fatal("missing reset email")
				}
				link, err := url.Parse(messages[0].Mailable.URL)
				if err != nil {
					t.Fatal(err)
				}
				c.PostJSON("/accounts/reset-password", map[string]any{"email": u.Email, "token": strings.TrimPrefix(link.Path, "/accounts/reset-password/"), "password": "new-password", "password_confirmation": "new-password"}).AssertOK()
				check("reset", "PasswordReset")
			case "verify":
				login()
				emails := mailtest.New(c)
				c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": "changed@example.com", "current_password": "password"}).AssertOK()
				messages := emails.Queued[auth.VerificationEmail]()
				if len(messages) != 1 {
					t.Fatal("missing verification")
				}
				got = []string{}
				c.Get(messages[0].Mailable.URL).AssertStatus(302)
				check(flow, "UserAuthenticated", "EmailVerified")
			case "update_password":
				login()
				got = []string{}
				c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": u.Email, "current_password": "password", "password": "new-password", "password_confirmation": "new-password"}).AssertOK()
				check(flow, "UserAuthenticated", "OtherDevicesLoggedOut")
			case "two_factor":
				login()
				res := c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "enable"}).AssertOK()
				_ = res
				// Confirm with a recovery-code-independent TOTP, then use a fresh time step.
				var setup struct{ Secret string }
				if err := json.Unmarshal([]byte(res.Body), &setup); err != nil {
					t.Fatal(err)
				}
				c.PostJSON("/accounts/profile/two-factor", map[string]any{"action": "confirm", "code": tfCode(setup.Secret, date.Now(c.Context()))}).AssertOK()
				c.PostJSON("/accounts/logout", nil).AssertOK()
				got = []string{}
				c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK().AssertSee("two-factor-challenge")
				check("pending", "CredentialsValidated")
				c.Travel(30 * time.Second)
				c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": tfCode(setup.Secret, date.Now(c.Context()))}).AssertOK()
				check("challenge_success", "LoggedIn", "UserAuthenticated")
				c.PostJSON("/accounts/logout", nil).AssertOK()
				c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
				got = []string{}
				c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(422)
				check("challenge_wrong", "LoginFailed")
				c.PostJSON("/accounts/two-factor-challenge", map[string]any{"code": "wrong"}).AssertStatus(429)
				check("challenge_account_throttle", "LoginThrottled")
			}
		})
	}
}

func TestAccountEventListenerFailuresDoNotBreakFlows(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprint(panics), func(t *testing.T) {
			failure := func() error {
				if panics {
					panic("observer failure")
				}
				return fmt.Errorf("observer failure")
			}
			var failed auth.LoginFailed[AcUser]
			var throttled auth.LoginThrottled
			c, _, u := acSetup(t, false, func(p *asaka.Panel) {
				asaka.WithAccounts(p, asaka.Accounts[AcUser]{AccountFailureLimit: 1, Register: func(ctx context.Context, in asaka.Registration) (*AcUser, error) {
					h, err := hash.Make(ctx, in.Password)
					if err != nil {
						return nil, err
					}
					u := AcUser{Name: in.Name, Email: in.Email, Password: h}
					return &u, model.Create(ctx, &u)
				}})
			}, func(o *laravel.Options) {
				o.Listeners = []laravel.Listener{
					laravel.Listen(func(_ context.Context, e auth.LoginFailed[AcUser]) error { failed = e; return failure() }),
					laravel.Listen(func(_ context.Context, e auth.LoginThrottled) error { throttled = e; return failure() }),
					laravel.Listen(func(context.Context, auth.Registered[AcUser]) error { return failure() }),
				}
			})
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
			if failed.User == nil || failed.User.ID != u.ID || failed.Login != u.Email {
				t.Fatalf("wrong failure payload: login=%s", failed.Login)
			}
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertStatus(429)
			if throttled.Login != u.Email || throttled.IP == "" || throttled.RetryAfter <= 0 {
				t.Fatalf("wrong throttle payload: %+v", throttled)
			}
			c.PostJSON("/accounts/login", map[string]any{"email": "missing@example.com", "password": "wrong"}).AssertStatus(422)
			if failed.User != nil || failed.Login != "missing@example.com" {
				t.Fatal("unknown account failure payload")
			}
			mailtest.New(c)
			c.PostJSON("/accounts/register", map[string]any{"name": "New", "email": "new@example.com", "password": "password"}).AssertOK()
			c.PostJSON("/accounts/logout", nil).AssertOK()
			acLogin(c, "new@example.com", "password")
		})
	}
}

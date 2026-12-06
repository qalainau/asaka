package asaka_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

func TestAccountsJSONProfileDoesNotReplay(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			// Do not use acLogin: this assertion itself proves JSON login never follows a redirect.
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK().AssertSee(`"redirect":"/accounts"`)
			c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": u.Email, "password": "new-password1", "current_password": "password"}).AssertOK().AssertSee(`"redirect":"/accounts/profile"`).AssertHeader("Location", "")
			c.PostJSON("/accounts/logout", nil).AssertOK().AssertSee(`"redirect":"/accounts/login"`)
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "new-password1"}).AssertOK()
		})
	}
}
func TestAccountsUnverifiedJSONLogin(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) { asaka.WithAccounts(p, asaka.Accounts[AcUser]{RequireVerifiedEmail: true}) })
	if _, err := model.Query[AcUser]().Where("id", "=", u.ID).Update(c.Context(), db.Values{"email_verified_at": nil}); err != nil {
		t.Fatal(err)
	}
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK().AssertSee(`"redirect":"/accounts"`)
	c.Get("/accounts").AssertRedirect("/accounts/email/verify")
}
func TestAccountsProfileGuessesThrottled(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			c.Freeze()
			// Old/new redirect behavior is covered separately; authenticate without asserting it here.
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"})
			body := map[string]any{"name": u.Name, "email": u.Email, "password": "new-password", "current_password": "guess"}
			for range 5 {
				c.PutJSON("/accounts/profile", body).AssertStatus(422)
			}
			c.PutJSON("/accounts/profile", body).AssertStatus(429)
			c.Travel(time.Minute)
			body["current_password"] = "password"
			c.PutJSON("/accounts/profile", body).AssertOK()
		})
	}
}
func TestAccountsLoginIPLimit(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, _ := acSetup(t, legacy, nil)
			c.Freeze()
			for i := range 60 {
				c.PostJSON("/accounts/login", map[string]any{"email": fmt.Sprintf("unknown%d@example.com", i), "password": "wrong"}).AssertStatus(422)
			}
			c.PostJSON("/accounts/login", map[string]any{"email": "another@example.com", "password": "wrong"}).AssertStatus(429)
		})
	}
}
func TestAccountsProfileDuplicateEmail(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			other := AcUser{Name: "Other", Email: "Other@Example.com", Password: u.Password}
			if err := model.Create(c.Context(), &other); err != nil {
				t.Fatal(err)
			}
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"})
			c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": "other@example.com", "current_password": "password"}).AssertStatus(422).AssertSee("already")
			fresh, err := model.Find[AcUser](c.Context(), u.ID)
			if err != nil {
				t.Fatal(err)
			}
			if fresh.Email != u.Email {
				t.Fatal("duplicate email saved")
			}
		})
	}
}
func TestAccountsMixedCaseLoginAndReset(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	emails := mailtest.New(c)
	if _, err := model.Query[AcUser]().Where("id", "=", u.ID).Update(c.Context(), db.Values{"email": "Mixed@Example.com"}); err != nil {
		t.Fatal(err)
	}
	c.PostJSON("/accounts/login", map[string]any{"email": "mixed@example.com", "password": "password"}).AssertOK()
	c.PostJSON("/accounts/forgot-password", map[string]any{"email": "MIXED@example.com"}).AssertOK()
	sent := emails.Queued[auth.ResetPasswordEmail]()
	if len(sent) != 1 {
		t.Fatalf("reset emails=%d", len(sent))
	}
	// Use the query's token below, including the mixed-case input supplied by a client.
	link := sent[0].Mailable.URL
	token := strings.Split(strings.Split(link, "/reset-password/")[1], "?")[0]
	c.PostJSON("/accounts/reset-password", map[string]any{"email": "mixed@example.com", "token": token, "password": "new-password", "password_confirmation": "new-password"}).AssertOK().AssertSee(`"redirect":"/accounts/login"`)
}
func TestAccountsRegisterErrorsAreSafe(t *testing.T) {
	for _, input := range []bool{false, true} {
		t.Run(fmt.Sprint(input), func(t *testing.T) {
			c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
				asaka.WithAccounts(p, asaka.Accounts[AcUser]{Register: func(context.Context, asaka.Registration) (*AcUser, error) {
					if input {
						return nil, &web.InputError{Fields: validation.Errors{{Field: "email", Messages: []string{"App validation"}}}}
					}
					return nil, fmt.Errorf("private SQL duplicate detail")
				}})
			})
			response := c.PostJSON("/accounts/register", map[string]any{"name": "N", "email": "n@example.com", "password": "password"}).AssertStatus(422)
			if strings.Contains(string(response.Body), "private SQL") {
				t.Fatal("database details exposed")
			}
		})
	}
}
func TestAccountsLengthAndMalformedInput(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			for _, field := range []string{"name", "email", "password"} {
				t.Run(field, func(t *testing.T) {
					c, _, u := acSetup(t, legacy, func(p *asaka.Panel) {
						if !legacy {
							asaka.WithAccounts(p, asaka.Accounts[AcUser]{Register: func(context.Context, asaka.Registration) (*AcUser, error) {
								return nil, fmt.Errorf("unexpected registration")
							}})
						}
					})
					c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"})
					body := map[string]any{"name": u.Name, "email": u.Email, "password": "password", "current_password": "password"}
					body[field] = strings.Repeat("x", 256)
					if field == "email" {
						body[field] = strings.Repeat("x", 256) + "@example.com"
					}
					c.PutJSON("/accounts/profile", body).AssertStatus(422).AssertSee(field)
					c.PostJSON("/accounts/register", body).AssertStatus(422).AssertSee(field)
				})
			}
			c, _, _ := acSetup(t, legacy, nil)
			c.PostBody("/accounts/login", "text/plain", []byte("invalid")).AssertStatus(422)
		})
	}
}
func TestAccountsLegacyLogoutPreservesOtherPanels(t *testing.T) {
	c, _, u := acSetup(t, true, nil)
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"})
	c.WithSession(map[string]any{"asaka_auth_uid_accounts": u.ID, "asaka_auth_uid_other": int64(99), "asaka_tenant_id_other": "2", "asaka_tenant_id_accounts": "1"})
	c.PostJSON("/accounts/logout", nil)
	c.Get("/session-id").AssertSessionHas("asaka_auth_uid_other", int64(99)).AssertSessionHas("asaka_tenant_id_other", "2").AssertSessionMissing("asaka_auth_uid_accounts").AssertSessionMissing("asaka_tenant_id_accounts")
}
func TestAccountsTenantCreateRollsBack(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		p.WithTenancy("tenant_id", asaka.TenantConfig{
			ListTenants: func(context.Context) ([]asaka.TenantOption, error) { return nil, nil },
			CreateTenant: func(ctx context.Context, name string) (*asaka.TenantOption, error) {
				_, err := db.From(ctx).ExecContext(ctx, `INSERT INTO ac_tenants (name) VALUES (?)`, name)
				return &asaka.TenantOption{ID: "1", Name: name}, err
			},
		})
	})
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `CREATE TABLE ac_tenants(name TEXT)`); err != nil {
		t.Fatal(err)
	}
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"})
	c.PostJSON("/accounts/tenant/create", map[string]any{"name": "Rejected"}).AssertForbidden()
	var count int
	if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT COUNT(*) FROM ac_tenants`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("refused tenants persisted=%d", count)
	}
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/tenant").AssertOK().AssertSee("logout_url")
}

type acReentrantUsers struct {
	auth.ModelUsers[AcUser]
	find func()
}

func (u acReentrantUsers) FindForLogin(ctx context.Context, email string) (*AcUser, error) {
	u.find()
	return u.ModelUsers.FindForLogin(ctx, email)
}
func TestAccountsLoginReservesBeforeAuthentication(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			var c *laraveltest.Client
			calls := 0
			reenter := func() {
				calls++
				if calls < 6 {
					c.PostJSON("/accounts/login", map[string]any{"email": "taylor@example.com", "password": "wrong"})
				}
			}
			c, _, _ = acSetup(t, legacy, func(p *asaka.Panel) {
				if legacy {
					p.Auth.Authenticate = func(context.Context, string, string) (*asaka.AuthUser, error) { reenter(); return nil, nil }
				}
			}, func(o *laravel.Options) {
				if !legacy {
					o.Users = []laravel.UserProvider{laravel.Users[AcUser](acReentrantUsers{find: reenter})}
				}
			})
			c.Freeze()
			c.PostJSON("/accounts/login", map[string]any{"email": "taylor@example.com", "password": "wrong"}).AssertStatus(422)
			if calls != 5 {
				t.Fatalf("authentication ran %d times with overlapping attempts; want 5", calls)
			}
		})
	}
}
func TestAccountsLoginVictimUnaffectedByOtherIPs(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			c.Freeze()
			for i := range 5 {
				c.WithIP(fmt.Sprintf("192.0.2.%d", i+1)).PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
			}
			c.WithIP("192.0.2.6").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
		})
	}
}

type acFailingTransport struct{}

func (acFailingTransport) Send(context.Context, *mail.Email) error {
	return fmt.Errorf("mail unavailable")
}
func (acFailingTransport) RecordQueued(context.Context, mail.QueuedEmail) error {
	return fmt.Errorf("queue unavailable")
}
func TestAccountsVerificationFailureKeepsSave(t *testing.T) {
	c, _, u := acSetup(t, false, nil, func(o *laravel.Options) {
		o.Mailers = map[string]mail.Transport{"fail": acFailingTransport{}}
		o.Configure = func(cfg *config.Config, _ *config.Env) { cfg.Mail.Mailer = "fail" }
	})
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"})
	c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": "changed@example.com", "current_password": "password"}).AssertOK()
	fresh, err := model.Find[AcUser](c.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Email != "changed@example.com" {
		t.Fatal("save lost")
	}
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertOK().AssertSee("could not")
}
func TestAccountsRefuseSecondPanel(t *testing.T) {
	panels := []*asaka.Panel{asaka.WithAccounts(asaka.New("One", "/one"), asaka.Accounts[AcUser]{}), asaka.WithAccounts(asaka.New("Two", "/two"), asaka.Accounts[AcUser]{})}
	app, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(panels...)}})
	if app != nil {
		defer app.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "WithAccounts") {
		t.Fatalf("want clear WithAccounts startup error, got %v", err)
	}
}

func TestAccountsPlainFormsKeepRedirects(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, _ := acSetup(t, legacy, nil)
			c.PostBody("/accounts/login", "application/x-www-form-urlencoded", []byte("email=taylor%40example.com&password=password")).AssertRedirect("/accounts")
			c.PostBody("/accounts/profile", "application/x-www-form-urlencoded", []byte("_method=PUT&name=Taylor&email=taylor%40example.com")).AssertRedirect("/accounts/profile")
			c.PostBody("/accounts/logout", "application/x-www-form-urlencoded", nil).AssertRedirect("/accounts/login")
		})
	}
}

func TestAccountsCaseOnlyEmailPreservesVerification(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	acLogin(c, u.Email, "password")
	c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": strings.ToUpper(u.Email)}).AssertOK()
	fresh, err := model.Find[AcUser](c.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.EmailVerifiedAt == nil {
		t.Fatal("case-only edit cleared verification")
	}
}

func TestAccountsRegisterVerificationFailureNotice(t *testing.T) {
	c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{RequireVerifiedEmail: true, Register: func(ctx context.Context, in asaka.Registration) (*AcUser, error) {
			// Reuse an existing hash to keep this test focused on registration and mail.
			existing, err := model.Query[AcUser]().First(ctx)
			if err != nil {
				return nil, err
			}
			u := AcUser{Name: in.Name, Email: in.Email, Password: existing.Password}
			return &u, model.Create(ctx, &u)
		}})
	}, func(o *laravel.Options) {
		o.Mailers = map[string]mail.Transport{"fail": acFailingTransport{}}
		o.Configure = func(cfg *config.Config, _ *config.Env) { cfg.Mail.Mailer = "fail" }
	})
	c.PostJSON("/accounts/register", map[string]any{"name": "New", "email": "new@example.com", "password": "password"}).AssertOK().AssertSee(`"redirect":"/accounts"`)
	c.Get("/accounts").AssertRedirect("/accounts/email/verify")
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/email/verify").AssertOK().AssertSee("could not")
}

func TestAccountsLoginSuccessKeepsIPLimit(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			c.Freeze()
			for cycle := range 3 {
				for i := range 19 {
					c.PostJSON("/accounts/login", map[string]any{"email": fmt.Sprintf("unknown%d-%d@example.com", cycle, i), "password": "wrong"}).AssertStatus(422)
				}
				c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
				c.PostJSON("/accounts/logout", nil).AssertOK()
			}
			c.PostJSON("/accounts/login", map[string]any{"email": "last@example.com", "password": "wrong"}).AssertStatus(429)
		})
	}
}

func TestLegacyLoginLookupErrorIsServerError(t *testing.T) {
	c, _, u := acSetup(t, true, nil)
	if _, err := db.From(c.Context()).ExecContext(c.Context(), "DROP TABLE ac_users"); err != nil {
		t.Fatal(err)
	}
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertStatus(500)
}

func TestAccountsDuplicateCaseChoosesLowestID(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			other := AcUser{Name: "Duplicate", Email: strings.ToUpper(u.Email), Password: "invalid"}
			if err := model.Create(c.Context(), &other); err != nil {
				t.Fatal(err)
			}
			if _, err := db.From(c.Context()).ExecContext(c.Context(), "PRAGMA reverse_unordered_selects = ON"); err != nil {
				t.Fatal(err)
			}
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
		})
	}
}

func TestLegacyLoginUnsupportedHashesHaveNeutralFailure(t *testing.T) {
	for _, stored := range []string{
		"$argon2id$v=19$m=65536,t=3,p=4$c29tZXNhbHRzb21lc2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaA",
		"$6$somesalt$abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz",
	} {
		t.Run(stored[:3], func(t *testing.T) {
			c, _, u := acSetup(t, true, nil)
			c.Freeze()
			if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE ac_users SET password = ? WHERE id = ?`, stored, u.ID); err != nil {
				t.Fatal(err)
			}
			unknown := c.PostJSON("/accounts/login", map[string]any{"email": "unknown@example.com", "password": "wrong"}).AssertStatus(422)
			for range 5 {
				known := c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422)
				if string(known.Body) != string(unknown.Body) {
					t.Fatal("hash error discloses account existence")
				}
			}
			c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(429).AssertHeader("Retry-After", "12")
		})
	}
}

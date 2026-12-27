package asaka_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type AcUser struct {
	ID              int64
	Name            string
	Email           string
	Password        string  `json:"-"`
	RememberToken   *string `json:"-"`
	EmailVerifiedAt *time.Time
}

func (AcUser) TableName() string           { return "ac_users" }
func (u AcUser) MailAddress() mail.Address { return mail.Address{Name: u.Name, Email: u.Email} }
func (u AcUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u AcUser) AuthPassword() string      { return u.Password }
func (u AcUser) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}
func (u AcUser) HasVerifiedEmail() bool       { return u.EmailVerifiedAt != nil }
func (u AcUser) EmailForVerification() string { return u.Email }

func acSetup(t *testing.T, legacy bool, change func(*asaka.Panel), configure ...func(*laravel.Options)) (*laraveltest.Client, *asaka.Panel, AcUser) {
	t.Helper()
	p := asaka.New("Accounts", "/accounts").WithDialect(asaka.DialectSQLite)
	if legacy {
		p.WithAuth(asaka.AuthConfig{Table: "ac_users", EnableProfile: true, EnableRegistration: true})
	} else {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{})
	}
	if change != nil {
		change(p)
	}
	options := laravel.Options{
		Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "BCRYPT_ROUNDS": "4"}),
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			if !legacy {
				m.Web.Append(auth.Session[AcUser]{})
			}
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
		Routes: laravel.Routes{Web: func(rt *routing.Router, _ *config.Config) {
			rt.Get("/session-id", func(r *web.Request) *web.Response { return web.Text(r.Session().ID()) })
		}},
	}
	for _, configure := range configure {
		configure(&options)
	}
	c := laraveltest.New(t, options)
	ctx := c.Context()
	_, err := db.From(ctx).ExecContext(ctx, `CREATE TABLE ac_users (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, email TEXT UNIQUE, password TEXT, remember_token TEXT NULL, email_verified_at DATETIME NULL, created_at DATETIME NULL, updated_at DATETIME NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	h, err := hash.Make(ctx, "password")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	u := AcUser{Name: "Taylor", Email: "taylor@example.com", Password: h, EmailVerifiedAt: &now}
	if err := model.Create(ctx, &u); err != nil {
		t.Fatal(err)
	}
	return c.WithoutRedirects(), p, u
}
func acLogin(c *laraveltest.Client, email, password string) {
	c.PostJSON("/accounts/login", map[string]any{"email": email, "password": password}).AssertOK().AssertSee(`"redirect":"/accounts"`)
}

func TestAccountsGuestAndIntended(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	c.GetJSON("/accounts").AssertUnauthorized()
	c.Get("/accounts?filter=mine").AssertRedirect("/accounts/login")
	c.PostJSON("/accounts/login?redirect=https://evil.example", map[string]any{"email": u.Email, "password": "password"}).AssertOK().AssertSee(`"redirect":"http://example.com/accounts?filter=mine"`)
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertStatus(http.StatusOK)
	c.Get("/accounts/logout").AssertStatus(http.StatusMethodNotAllowed)
	c.Get("/accounts/register").AssertNotFound()
	c.PostJSON("/accounts/register", map[string]any{}).AssertNotFound()
}
func TestAccountsSessionRotationAndLegacy(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{true: "legacy", false: "accounts"}[legacy], func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			before := string(c.Get("/session-id").AssertOK().Body)
			acLogin(c, u.Email, "password")
			after := string(c.Get("/session-id").AssertOK().Body)
			if before == after {
				t.Fatal("session ID unchanged on login")
			}
			c.PostJSON("/accounts/logout", nil).AssertOK().AssertSee(`"redirect":"/accounts/login"`)
			if after == string(c.Get("/session-id").AssertOK().Body) {
				t.Fatal("session ID unchanged on logout")
			}
		})
	}
}
func TestAccountsLoginRateAndNeutralFailure(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{true: "legacy", false: "accounts"}[legacy], func(t *testing.T) {
			c, _, u := acSetup(t, legacy, nil)
			c.Freeze()
			bad := map[string]any{"email": u.Email, "password": "wrong"}
			known := c.PostJSON("/accounts/login", bad).AssertStatus(422)
			unknown := c.PostJSON("/accounts/login", map[string]any{"email": "unknown@example.com", "password": "wrong"}).AssertStatus(422)
			if string(known.Body) != string(unknown.Body) {
				t.Fatal("login discloses account existence")
			}
			acLogin(c, u.Email, "password")
			c.PostJSON("/accounts/logout", nil)
			for range 5 {
				c.PostJSON("/accounts/login", bad).AssertStatus(422)
			}
			c.PostJSON("/accounts/login", bad).AssertStatus(429).AssertHeader("Retry-After", "12")
			c.Travel(time.Minute)
			acLogin(c, u.Email, "password")
		})
	}
}
func TestAccountsResetNeutralAndInvalidTokens(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	emails := mailtest.New(c)
	known := c.PostJSON("/accounts/forgot-password", map[string]any{"email": u.Email}).AssertOK()
	unknown := c.PostJSON("/accounts/forgot-password", map[string]any{"email": "unknown@example.com"}).AssertOK()
	if string(known.Body) != string(unknown.Body) {
		t.Fatal("reset discloses account existence")
	}
	messages := emails.Queued[auth.ResetPasswordEmail]()
	if len(messages) != 1 {
		t.Fatalf("queued %d emails", len(messages))
	}
	link, err := url.Parse(messages[0].Mailable.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(link.Path, "/accounts/reset-password/")
	payload := map[string]any{"email": u.Email, "token": "bad", "password": "new-password", "password_confirmation": "new-password"}
	c.PostJSON("/accounts/reset-password", payload).AssertStatus(422)
	payload["token"] = token
	c.Travel(61 * time.Minute)
	c.PostJSON("/accounts/reset-password", payload).AssertStatus(422)
	c.PostJSON("/accounts/forgot-password", map[string]any{"email": u.Email}).AssertOK()
	messages = emails.Queued[auth.ResetPasswordEmail]()
	link, _ = url.Parse(messages[len(messages)-1].Mailable.URL)
	payload["token"] = strings.TrimPrefix(link.Path, "/accounts/reset-password/")
	c.PostJSON("/accounts/reset-password", payload).AssertOK().AssertSee(`"redirect":"/accounts/login"`)
	c.PostJSON("/accounts/reset-password", payload).AssertStatus(422)
	acLogin(c, u.Email, "new-password")
}
func TestAccountsVerificationAndProfile(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) { asaka.WithAccounts(p, asaka.Accounts[AcUser]{RequireVerifiedEmail: true}) })
	emails := mailtest.New(c)
	acLogin(c, u.Email, "password")
	change := map[string]any{"name": u.Name, "email": "changed@example.com"}
	c.PutJSON("/accounts/profile", change).AssertStatus(422)
	change["current_password"] = "password"
	c.PutJSON("/accounts/profile", change).AssertOK().AssertSee(`"redirect":"/accounts/profile"`)
	fresh, err := model.Find[AcUser](c.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.EmailVerifiedAt != nil {
		t.Fatal("email remained verified")
	}
	c.Get("/accounts?filter=mine").AssertRedirect("/accounts/email/verify")
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/email/verify").AssertOK()
	c.GetJSON("/accounts").AssertForbidden()
	messages := emails.Queued[auth.VerificationEmail]()
	if len(messages) != 1 {
		t.Fatalf("queued %d verification emails", len(messages))
	}
	link := messages[0].Mailable.URL
	c.Get(link + "tampered").AssertForbidden()
	c.Get(link).AssertHeader("Location", "http://example.com/accounts?filter=mine")
	c.Get("/accounts/email/verify").AssertStatus(302)
}
func TestAccountsPasswordInvalidatesOtherSessions(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	acLogin(c, u.Email, "password")
	// A second independent session cookie, in the same application.
	sessionCookie := (&http.Response{Header: c.Get("/session-id").Header}).Cookies()
	c.WithSession(map[string]any{})
	acLogin(c, u.Email, "password")
	c.PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": u.Email, "password": "new-password", "current_password": "password"}).AssertOK()
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertOK()
	for _, cookie := range sessionCookie {
		c.SetCookie(cookie.Name, cookie.Value)
	}
	c.Get("/accounts/profile").AssertRedirect("/accounts/login")
}
func TestAccountsLegacyCurrentPasswordAndJapanese(t *testing.T) {
	c, _, u := acSetup(t, true, nil)
	acLogin(c, u.Email, "password")
	c.WithCookie("asaka_lang", "ja").PutJSON("/accounts/profile", map[string]any{"name": u.Name, "email": "other@example.com"}).AssertStatus(422).AssertSee("パスワード")
}
func TestAccountsTenants(t *testing.T) {
	list := []asaka.TenantOption{}
	allow := false
	listed := false
	calls := 0
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		p.WithTenancy("tenant_id", asaka.TenantConfig{
			CanCreate:   func(*web.Request) bool { return allow },
			ListTenants: func(context.Context) ([]asaka.TenantOption, error) { return list, nil },
			CreateTenant: func(_ context.Context, name string) (*asaka.TenantOption, error) {
				calls++
				tenant := asaka.TenantOption{ID: "1", Name: name}
				if listed {
					list = append(list, tenant)
				}
				return &tenant, nil
			},
		})
	})
	acLogin(c, u.Email, "password")
	c.Get("/accounts").AssertRedirect("/accounts/tenant")
	page := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/tenant").AssertOK()
	if !strings.Contains(string(page.Body), "Admin/Auth/Tenant") {
		t.Fatal("no empty tenant page")
	}
	c.PostJSON("/accounts/tenant/create", map[string]any{"name": "One"}).AssertForbidden()
	if calls != 0 {
		t.Fatal("CanCreate not checked")
	}
	allow = true
	for _, name := range []string{" ", strings.Repeat("界", 101)} {
		c.PostJSON("/accounts/tenant/create", map[string]any{"name": name}).AssertStatus(422)
	}
	c.PostJSON("/accounts/tenant/create", map[string]any{"name": "One"}).AssertForbidden()
	c.Get("/session-id").AssertSessionMissing("asaka_tenant_id_accounts")
	c.Get("/accounts").AssertRedirect("/accounts/tenant")
	listed = true
	c.PostJSON("/accounts/tenant/create", map[string]any{"name": strings.Repeat("界", 100)}).AssertOK()
}
func TestAccountsModelPolicy(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		p.Register(&asaka.Resource{Slug: "users", Model: asaka.Model[AcUser](), Columns: []asaka.Column{asaka.TextColumn("name", "Name")}, Policy: asaka.ModelPolicy(asaka.Abilities[AcUser, AcUser]{ViewAny: func() auth.Ability[AcUser] {
			return func(_ context.Context, u *AcUser) error { return auth.Allow(u != nil) }
		}})})
	})
	acLogin(c, u.Email, "password")
	page := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/users").AssertOK()
	var parsed map[string]any
	if err := json.Unmarshal([]byte(page.Body), &parsed); err != nil {
		t.Fatal(err)
	}
}

func TestAccountsSharedUploadsKeepFirstPanelGuard(t *testing.T) {
	p := asaka.WithAccounts(asaka.New("Team", "/team"), asaka.Accounts[AcUser]{})
	c := laraveltest.New(t, laravel.Options{
		Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": "sqlite::memory:", "SESSION_DRIVER": "memory"}),
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p, asaka.New("Public", "/public").WithoutAuth())},
		Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[AcUser]{}) },
	}).WithoutRedirects()
	c.Get("/team/uploads/missing.png").AssertRedirect("/team/login")
}
func TestAccountsNamesKeepApplicationRoutes(t *testing.T) {
	p := asaka.WithAccounts(asaka.New("Team", "/team"), asaka.Accounts[AcUser]{})
	c := laraveltest.New(t, laravel.Options{
		Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": "sqlite::memory:", "SESSION_DRIVER": "memory"}),
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[AcUser]{}) },
		Routes: laravel.Routes{Web: func(rt *routing.Router, _ *config.Config) {
			for name, path := range map[string]string{"login": "/login", "password.reset": "/reset/{token}", "verification.notice": "/verify", "verification.verify": "/verify/{id}/{hash}"} {
				rt.Get(path, func(*web.Request) *web.Response { return web.Text("app") }).Name(name)
			}
		}},
	}).WithoutRedirects()
	if got := c.Route("login"); !strings.HasSuffix(got, "/login") || strings.Contains(got, "/team/") {
		t.Fatal(got)
	}
	c.Get("/team").AssertRedirect("/team/login")
}
func TestAccountsRequireSessionAtStartup(t *testing.T) {
	p := asaka.WithAccounts(asaka.New("Team", "/team"), asaka.Accounts[AcUser]{})
	defer func() {
		v := recover()
		if v == nil || !strings.Contains(fmt.Sprint(v), "auth.Session") {
			t.Fatalf("want auth.Session startup error, got %v", v)
		}
	}()
	p.Mount(routing.New())
}
func TestAccountsRegistrationAndThrottles(t *testing.T) {
	c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{Register: func(ctx context.Context, in asaka.Registration) (*AcUser, error) {
			hashed, err := hash.Make(ctx, in.Password)
			if err != nil {
				return nil, err
			}
			u := AcUser{Name: in.Name, Email: in.Email, Password: hashed}
			return &u, model.Create(ctx, &u)
		}})
	})
	emails := mailtest.New(c)
	c.PostJSON("/accounts/register", map[string]any{"name": "New", "email": "new@example.com", "password": "new-password"}).AssertOK()
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/profile").AssertOK()
	if len(emails.Queued[auth.VerificationEmail]()) != 1 {
		t.Fatal("registration did not queue verification")
	}
	for range 5 {
		c.PostJSON("/accounts/email/verification-notification", nil).AssertOK()
	}
	c.PostJSON("/accounts/email/verification-notification", nil).AssertStatus(429)
	c.PostJSON("/accounts/logout", nil)
	for range 5 {
		c.PostJSON("/accounts/forgot-password", map[string]any{"email": "unknown@example.com"}).AssertOK()
	}
	c.PostJSON("/accounts/forgot-password", map[string]any{"email": "unknown@example.com"}).AssertStatus(429)
	for range 4 {
		c.PostJSON("/accounts/register", map[string]any{}).AssertStatus(422)
	}
	c.PostJSON("/accounts/register", map[string]any{}).AssertStatus(429)
}
func TestAccountsTenantSwitchReturnsToList(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		p.WithTenancy("tenant_id", asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) {
			return []asaka.TenantOption{{ID: "1", Name: "First"}, {ID: "2", Name: "Second"}}, nil
		}}).Register(&asaka.Resource{Slug: "users", Model: asaka.Model[AcUser](), SkipTenant: true})
	})
	acLogin(c, u.Email, "password")
	c.WithHeader("Referer", "http://example.com/accounts/users/123/edit").PostJSON("/accounts/tenant/switch", map[string]any{"tenant_id": "2"}).AssertOK().AssertSee(`"redirect":"/accounts/users"`)
	c.WithHeader("Referer", "https://evil.example/outside").PostJSON("/accounts/tenant/switch", map[string]any{"tenant_id": "1"}).AssertOK().AssertSee(`"redirect":"/accounts"`)
}

func TestAccountsProfileCallbackIsAtomicAndReloaded(t *testing.T) {
	fail := true
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[AcUser]{UpdateProfile: func(ctx context.Context, u *AcUser, in asaka.ProfileChange) error {
			if _, err := model.Query[AcUser]().Where("id", "=", u.ID).Update(ctx, db.Values{"name": in.Name, "email": in.Email}); err != nil {
				return err
			}
			if fail {
				return fmt.Errorf("profile refused")
			}
			return nil
		}})
	})
	emails := mailtest.New(c)
	acLogin(c, u.Email, "password")
	in := map[string]any{"name": u.Name, "email": "changed@example.com", "current_password": "password"}
	c.PutJSON("/accounts/profile", in).AssertStatus(500)
	fresh, err := model.Find[AcUser](c.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Email != u.Email || fresh.EmailVerifiedAt == nil {
		t.Fatal("failed callback left a partially updated account")
	}
	fail = false
	c.PutJSON("/accounts/profile", in).AssertOK()
	sent := emails.Queued[auth.VerificationEmail]()
	if len(sent) != 1 {
		t.Fatalf("got %d verification emails", len(sent))
	}
	fresh, err = model.Find[AcUser](c.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.EmailVerifiedAt != nil {
		t.Fatal("callback kept verification")
	}
	// A signature for the old address would be refused for this fresh user.
	c.Get(sent[0].Mailable.URL).AssertStatus(302)
}

func TestAccountsGuestPagesDoNotListTenants(t *testing.T) {
	calls := 0
	c, _, _ := acSetup(t, false, func(p *asaka.Panel) {
		p.WithTenancy("tenant_id", asaka.TenantConfig{ListTenants: func(context.Context) ([]asaka.TenantOption, error) { calls++; return nil, nil }})
	})
	c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/accounts/login").AssertOK()
	if calls != 0 {
		t.Fatalf("called user-specific ListTenants %d times for a guest", calls)
	}
}

func TestAccountsJapaneseAndLegacyRegistrationLimit(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	mailtest.New(c)
	c.WithCookie("asaka_lang", "ja").PostJSON("/accounts/forgot-password", map[string]any{"email": u.Email}).AssertOK().AssertSee("メール")
	c.WithCookie("asaka_lang", "ja").PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "wrong"}).AssertStatus(422).AssertSee("パスワード")
	legacy, _, old := acSetup(t, true, nil)
	acLogin(legacy, old.Email, "password")
	legacy.PutJSON("/accounts/profile", map[string]any{"name": old.Name, "email": old.Email, "password": "new-password"}).AssertStatus(422)
	for range 5 {
		legacy.PostJSON("/accounts/register", map[string]any{}).AssertStatus(422)
	}
	legacy.PostJSON("/accounts/register", map[string]any{}).AssertStatus(429)
}

type nativeFactorUser struct{ AcUser }

func (u nativeFactorUser) TwoFactorAccount() string { return u.Email }
func (nativeFactorUser) TwoFactorCredentials() *auth.TwoFactorCredentials {
	return &auth.TwoFactorCredentials{}
}

func TestAccountsHonorsFrameworkTwoFactor(t *testing.T) {
	c, _, u := acSetup(t, false, func(p *asaka.Panel) {
		asaka.WithAccounts(p, asaka.Accounts[nativeFactorUser]{})
	}, func(o *laravel.Options) {
		o.Middleware = func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[nativeFactorUser]{}) }
		o.Routes.Web = func(rt *routing.Router, _ *config.Config) {
			rt.Get("/app/challenge", func(r *web.Request) *web.Response {
				user, err := auth.ChallengedUser[nativeFactorUser](r)
				if err != nil || user == nil {
					return web.Abort(401)
				}
				return web.Text(user.Email)
			}).Name("two-factor.challenge")
		}
	})
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK().AssertSee("/app/challenge")
	c.GetJSON("/accounts").AssertUnauthorized()
	c.Get("/app/challenge").AssertOK().AssertSee(u.Email)
}

package asaka

import (
	"context"
	"errors"
	"fmt"
	"go.laravel.com/urls"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// Registration carries validated input. The application must hash Password before storing it.
type Registration struct{ Name, Email, Password string }

// ProfileChange carries the profile fields to persist, excluding the password.
type ProfileChange struct{ Name, Email string }

// Accounts configures pages backed by the application's auth.Session[U].
type Accounts[U any] struct {
	RequireVerifiedEmail bool
	NameColumn           string
	EmailColumn          string
	Register             func(context.Context, Registration) (*U, error)
	UpdateProfile        func(context.Context, *U, ProfileChange) error
}
type accountRoutes struct {
	mount func(*routing.Router)
	guard func(*web.Request, bool) *web.Response
	user  func(*web.Request) map[string]any
}

// WithAccounts installs account pages. U must be the application's auth.Session user model.
func WithAccounts[U any, P interface {
	*U
	mail.Recipient
}](p *Panel, cfg Accounts[U]) *Panel {
	p.Auth = nil
	p.anonymous = false
	a := &accounts[U, P]{p: p, cfg: cfg}
	p.accounts = &accountRoutes{mount: a.mount, guard: a.guard, user: func(r *web.Request) map[string]any {
		u := auth.User[U](r)
		if u == nil {
			return nil
		}
		return accountView(u)
	}}
	return p
}

// WithLogoutURL supplies the POST logout endpoint of a custom WithAuthGuard.
func (p *Panel) WithLogoutURL(url string) *Panel { p.logoutURL = url; return p }

type accounts[U any, P interface {
	*U
	mail.Recipient
}] struct {
	p   *Panel
	cfg Accounts[U]
}

func accountView[U any](u *U) map[string]any {
	v := reflect.ValueOf(u).Elem()
	text := func(name string) string {
		f := v.FieldByName(name)
		if !f.IsValid() {
			return ""
		}
		return fmt.Sprint(f.Interface())
	}
	return map[string]any{"id": text("ID"), "name": text("Name"), "email": text("Email")}
}
func (a *accounts[U, P]) guard(r *web.Request, verified bool) *web.Response {
	if !auth.Check(r) {
		if r.ExpectsJSON() {
			return web.Abort(http.StatusUnauthorized)
		}
		if r.Method == http.MethodGet && r.HasSession() {
			r.Session().Put("url.intended", r.FullURL())
		}
		return web.Redirect(a.p.Prefix + "/login")
	}
	if verified && a.cfg.RequireVerifiedEmail {
		res := (auth.RequireVerifiedEmail{}).Handle(r, func(*web.Request) *web.Response { return nil })
		if res != nil {
			if r.ExpectsJSON() {
				return accountError("email", a.p.tr(r).T("authVerificationRequired"), 403)
			}
			return web.Redirect(a.p.Prefix + "/email/verify")
		}
		return nil
	}
	return nil
}
func (a *accounts[U, P]) mount(rt *routing.Router) {
	p := a.p
	local := func(fn web.Handler) web.Handler {
		return func(r *web.Request) *web.Response { return fn(p.localized(r)) }
	}
	protected := func(fn web.Handler) web.Handler {
		return local(func(r *web.Request) *web.Response {
			if res := a.guard(r, false); res != nil {
				return res
			}
			return fn(r)
		})
	}
	named := func(route *routing.Route, name string) {
		// Packages finalize these names after the application's web routes.
		for _, r := range rt.Routes() {
			if r.Name == name {
				return
			}
		}
		route.Name(name)
	}
	login := rt.Get(p.Prefix+"/login", local(a.loginPage))
	// Inspect public route metadata, including inherited middleware, at startup.
	expected := (web.Stack{auth.Session[U]{}}).Names()[0]
	found := false
	for _, r := range rt.Routes() {
		if r.URI == p.Prefix+"/login" {
			for _, m := range r.Middleware {
				if m == expected {
					found = true
				}
			}
		}
	}
	if !found {
		panic(fmt.Sprintf("asaka: WithAccounts for %q needs %s in the web middleware", p.Prefix, expected))
	}
	named(login, "login")
	rt.Post(p.Prefix+"/login", local(a.login))
	rt.Post(p.Prefix+"/logout", protected(func(r *web.Request) *web.Response {
		if err := auth.Logout(r); err != nil {
			return web.Fail(err)
		}
		return web.Redirect(p.Prefix + "/login")
	}))
	rt.Get(p.Prefix+"/forgot-password", local(func(r *web.Request) *web.Response { return a.page(r, "ForgotPassword", nil) }))
	rt.Post(p.Prefix+"/forgot-password", local(a.forgot))
	reset := rt.Get(p.Prefix+"/reset-password/{token}", local(func(r *web.Request) *web.Response {
		return a.page(r, "ResetPassword", inertia.Props{"token": r.PathValue("token"), "email": r.URL.Query().Get("email")})
	}))
	named(reset, "password.reset")
	rt.Post(p.Prefix+"/reset-password", local(a.reset))
	notice := rt.Get(p.Prefix+"/email/verify", protected(func(r *web.Request) *web.Response {
		intended := r.Session().Get("url.intended")
		verified := false
		(auth.RequireVerifiedEmail{}).Handle(r, func(*web.Request) *web.Response { verified = true; return nil })
		if intended == nil {
			r.Session().Forget("url.intended")
		} else {
			r.Session().Put("url.intended", intended)
		}
		if verified {
			return auth.RedirectIntended(p.Prefix)
		}
		return a.page(r, "VerifyEmail", nil)
	}))
	named(notice, "verification.notice")
	rt.Post(p.Prefix+"/email/verification-notification", protected(a.resend))
	verify := rt.Get(p.Prefix+"/email/verify/{id}/{hash}", protected(func(r *web.Request) *web.Response {
		if res := p.accountThrottle(r, "verify", auth.ID(r), false); res != nil {
			return res
		}
		if _, err := auth.VerifyEmail[U](r); err != nil {
			if errors.Is(err, auth.ErrInvalidVerificationLink) || errors.Is(err, urls.ErrExpired) || errors.Is(err, urls.ErrInvalidSignature) {
				return web.Abort(http.StatusForbidden)
			}
			return web.Fail(err)
		}
		return auth.RedirectIntended(p.Prefix)
	}))
	named(verify, "verification.verify")
	if a.cfg.Register != nil {
		rt.Get(p.Prefix+"/register", local(func(r *web.Request) *web.Response {
			if auth.Check(r) {
				return web.Redirect(p.Prefix)
			}
			return a.page(r, "Register", nil)
		}))
		rt.Post(p.Prefix+"/register", local(a.register))
	}
	rt.Get(p.Prefix+"/profile", protected(func(r *web.Request) *web.Response {
		props := p.sharedPageProps(r)
		props["user"] = accountView(auth.User[U](r))
		return inertia.Render("Admin/Auth/Profile", inertia.Props(props))
	}))
	rt.Put(p.Prefix+"/profile", protected(a.profile))
}
func (a *accounts[U, P]) page(r *web.Request, name string, props inertia.Props) *web.Response {
	if props == nil {
		props = inertia.Props{}
	}
	props["panel"] = a.p.panelMeta(r)
	return inertia.Render("Admin/Auth/"+name, props)
}
func (a *accounts[U, P]) loginPage(r *web.Request) *web.Response {
	if auth.Check(r) {
		return web.Redirect(a.p.Prefix)
	}
	return a.page(r, "Login", inertia.Props{"enable_registration": a.cfg.Register != nil, "enable_accounts": true})
}
func accountError(field, message string, status int) *web.Response {
	return web.JSON(map[string]any{"errors": map[string]string{field: message}}).WithStatus(status)
}
func payloadText(in map[string]any, key string) string { v, _ := in[key].(string); return v }
func (p *Panel) accountRateKey(r *web.Request, action, email string) string {
	return "asaka:" + p.Prefix + ":" + action + ":" + strings.ToLower(strings.TrimSpace(email)) + "|" + r.IP()
}
func (p *Panel) accountThrottle(r *web.Request, action, email string, check bool) *web.Response {
	key := p.accountRateKey(r, action, email)
	var err error
	if check {
		_, err = rate.Check(r, key, rate.PerMinute(5))
	} else {
		_, err = rate.Attempt(r, key, rate.PerMinute(5))
	}
	if err == nil {
		return nil
	}
	var over *rate.TooManyAttemptsError
	if errors.As(err, &over) {
		seconds := strconv.FormatInt(int64(max((over.RetryAfter+time.Second-1)/time.Second, 1)), 10)
		return accountError("email", p.tr(r).T("authThrottled", "seconds", seconds), http.StatusTooManyRequests).WithHeader("Retry-After", seconds)
	}
	return web.Fail(err)
}
func (a *accounts[U, P]) login(r *web.Request) *web.Response {
	in, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	email, password := strings.ToLower(strings.TrimSpace(payloadText(in, "email"))), payloadText(in, "password")
	if res := a.p.accountThrottle(r, "login", email, true); res != nil {
		return res
	}
	remember, _ := in["remember"].(bool)
	if err := auth.Attempt(r, email, password, remember); err != nil {
		if hitErr := rate.Hit(r, a.p.accountRateKey(r, "login", email), rate.PerMinute(5)); hitErr != nil {
			return web.Fail(hitErr)
		}
		var input *web.InputError
		if !errors.As(err, &input) {
			return web.Fail(err)
		}
		return accountError("email", a.p.tr(r).T("authInvalid"), 422)
	}
	if err := rate.Clear(r, a.p.accountRateKey(r, "login", email)); err != nil {
		return web.Fail(err)
	}
	return auth.RedirectIntended(a.p.Prefix)
}
func (a *accounts[U, P]) forgot(r *web.Request) *web.Response {
	in, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	email := strings.ToLower(strings.TrimSpace(payloadText(in, "email")))
	if !strings.Contains(email, "@") {
		return accountError("email", a.p.tr(r).T("authEmailRequired"), 422)
	}
	if res := a.p.accountThrottle(r, "forgot", email, false); res != nil {
		return res
	}
	if err := auth.SendResetLink[U, P](r, email); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"status": a.p.tr(r).T("authResetSent")})
}
func (a *accounts[U, P]) reset(r *web.Request) *web.Response {
	in, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	password := payloadText(in, "password")
	if len(password) < 8 || len(password) > 72 {
		return accountError("password", a.p.tr(r).T("authPasswordLength"), 422)
	}
	if password != payloadText(in, "password_confirmation") {
		return accountError("password_confirmation", a.p.tr(r).T("authPasswordConfirmation"), 422)
	}
	email := strings.ToLower(strings.TrimSpace(payloadText(in, "email")))
	if res := a.p.accountThrottle(r, "reset", email, false); res != nil {
		return res
	}
	if _, err := auth.ResetPassword[U](r, email, payloadText(in, "token"), password); err != nil {
		var input *web.InputError
		if errors.As(err, &input) {
			return accountError("email", a.p.tr(r).T("authResetInvalid"), 422)
		}
		return web.Fail(err)
	}
	return web.Redirect(a.p.Prefix + "/login")
}
func (a *accounts[U, P]) resend(r *web.Request) *web.Response {
	if res := a.p.accountThrottle(r, "resend", auth.ID(r), false); res != nil {
		return res
	}
	if err := auth.SendVerificationLink[U, P](r, P(auth.User[U](r))); err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"status": a.p.tr(r).T("authVerificationSent")})
}
func (a *accounts[U, P]) register(r *web.Request) *web.Response {
	if res := a.p.accountThrottle(r, "register", "", false); res != nil {
		return res
	}
	in, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	name, email, password, errs := validateProfilePayloadIn(a.p.tr(r), in)
	email = strings.ToLower(email)
	if len(password) < 8 || len(password) > 72 {
		errs["password"] = a.p.tr(r).T("authPasswordLength")
	}
	if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(422)
	}
	u, err := a.cfg.Register(r, Registration{Name: name, Email: email, Password: password})
	if err != nil {
		return web.Fail(err)
	}
	if u == nil {
		return web.Fail(fmt.Errorf("asaka: Accounts.Register returned a nil user"))
	}
	if err := auth.Login(r, u, false); err != nil {
		return web.Fail(err)
	}
	if err := auth.SendVerificationLink[U, P](r, P(u)); err != nil {
		return web.Fail(err)
	}
	return auth.RedirectIntended(a.p.Prefix)
}
func (a *accounts[U, P]) profile(r *web.Request) *web.Response {
	in, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	name, email, password, errs := validateProfilePayloadIn(a.p.tr(r), in)
	email = strings.ToLower(email)
	if len(password) > 72 {
		errs["password"] = a.p.tr(r).T("authPasswordLength")
	}
	u := auth.User[U](r)
	emailChanged := email != accountView(u)["email"]
	if emailChanged || password != "" {
		if err := auth.CurrentPassword.Validate(r, validation.Field{Value: payloadText(in, "current_password"), Present: true}); err != nil {
			errs["current_password"] = a.p.tr(r).T("authCurrentPassword")
		}
	}
	if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(422)
	}
	change := ProfileChange{Name: name, Email: email}
	nameCol, emailCol := a.cfg.NameColumn, a.cfg.EmailColumn
	if nameCol == "" {
		nameCol = "name"
	}
	if emailCol == "" {
		emailCol = "email"
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		values := db.Values{}
		if a.cfg.UpdateProfile != nil {
			if err := a.cfg.UpdateProfile(ctx, u, change); err != nil {
				return err
			}
		} else {
			values[nameCol] = name
			values[emailCol] = email
		}
		if emailChanged {
			values["email_verified_at"] = nil
		}
		return model.Update(ctx, u, values)
	})
	if err != nil {
		return web.Fail(err)
	}
	if emailChanged {
		fresh, err := model.Find[U](r, accountView(u)["id"])
		if err != nil {
			return web.Fail(err)
		}
		if err := auth.SendVerificationLink[U, P](r, P(&fresh)); err != nil {
			return web.Fail(err)
		}
	}
	if password != "" {
		if err := auth.UpdatePassword(r, password); err != nil {
			return web.Fail(err)
		}
	}
	r.Session().Flash("flash", a.p.tr(r).T("authProfileUpdated"))
	return web.Redirect(a.p.Prefix + "/profile")
}

package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/inertia"
	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/routing"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// Registration carries validated input. The application must hash Password before storing it.
type Registration struct{ Name, Email, Password string }

// ProfileChange carries the profile fields to persist, excluding the password.
type ProfileChange struct{ Name, Email string }

// Accounts configures pages backed by the application's auth.Session[U].
type Accounts[U auth.MustVerifyEmail] struct {
	// AccountFailureLimit defaults to 20; negative disables the cross-IP limit.
	AccountFailureLimit int
	// AccountFailureWindow defaults to one hour.
	AccountFailureWindow time.Duration
	RequireTwoFactor     bool
	TwoFactorIssuer      string
	// TwoFactorAllowed may refuse confirming two-factor for a user (such as a shared
	// demo account); its error message is shown on the code field.
	TwoFactorAllowed func(context.Context, *U) error
	// OtherDevicesAllowed may refuse signing out other devices for shared accounts.
	OtherDevicesAllowed  func(context.Context, *U) error
	RequireVerifiedEmail bool
	NameColumn           string
	EmailColumn          string
	Register             func(context.Context, Registration) (*U, error)
	UpdateProfile        func(context.Context, *U, ProfileChange) error
}
type accountRoutes struct {
	mount     func(*routing.Router)
	guard     func(*web.Request, bool) *web.Response
	user      func(*web.Request) map[string]any
	directory func(*web.Request) []Collaborator
}

// WithAccounts installs account pages. U must be the application's auth.Session user model
// and implement auth.MustVerifyEmail.
func WithAccounts[U auth.MustVerifyEmail, P interface {
	*U
	mail.Recipient
}](p *Panel, cfg Accounts[U]) *Panel {
	p.Auth = nil
	p.anonymous = false
	a := &accounts[U, P]{p: p, cfg: cfg}
	p.accounts = &accountRoutes{
		mount: a.mount,
		guard: a.guard,
		user: func(r *web.Request) map[string]any {
			u := auth.User[U](r)
			if u == nil {
				return nil
			}
			return a.view(u)
		},
		directory: func(r *web.Request) []Collaborator {
			users, err := model.Query[U]().OrderBy("id").Limit(100).Get(r)
			if err != nil {
				return nil
			}
			out := make([]Collaborator, 0, len(users))
			for i := range users {
				v := a.view(&users[i])
				id := strings.TrimSpace(fmt.Sprint(v["id"]))
				name := strings.TrimSpace(fmt.Sprint(v["name"]))
				if name == "" {
					name = strings.TrimSpace(fmt.Sprint(v["email"]))
				}
				if id != "" && name != "" {
					out = append(out, Collaborator{ID: id, Name: name, Recipient: id})
				}
			}
			return out
		},
	}
	return p
}

// WithLogoutURL supplies the POST logout endpoint of a custom WithAuthGuard.
func (p *Panel) WithLogoutURL(url string) *Panel { p.logoutURL = url; return p }

type accounts[U auth.MustVerifyEmail, P interface {
	*U
	mail.Recipient
}] struct {
	p   *Panel
	cfg Accounts[U]
}

func accountColumn[U any](u *U, column string) (string, bool) {
	for _, f := range db.Fields(reflect.TypeFor[U]()) {
		if f.Column == column {
			v := reflect.ValueOf(u).Elem().FieldByIndex(f.Index)
			if v.Kind() == reflect.Pointer {
				if v.IsNil() {
					return "", true
				}
				v = v.Elem()
			}
			return fmt.Sprint(v.Interface()), true
		}
	}
	return "", false
}
func (a *accounts[U, P]) emailColumn() string {
	if a.cfg.EmailColumn != "" {
		return a.cfg.EmailColumn
	}
	return "email"
}
func (a *accounts[U, P]) view(u *U) map[string]any {
	nameCol := a.cfg.NameColumn
	if nameCol == "" {
		nameCol = "name"
	}
	id, _ := accountColumn(u, "id")
	name, _ := accountColumn(u, nameCol)
	email, _ := accountColumn(u, a.emailColumn())
	return map[string]any{"id": id, "name": name, "email": email}
}

// Resolve the stored spelling before handing credentials to the configured provider.
// Authentication and its provider's eligibility checks still run through auth.Validate.
func (a *accounts[U, P]) findEmail(r *web.Request, email string) (*U, error) {
	u, err := model.Query[U]().WhereRaw("LOWER("+db.From(r).Dialect().Quote(a.emailColumn())+") = LOWER(?)", email).OrderBy("id").First(r)
	return auth.Found(&u, err)
}
func accountLogin[U auth.Authenticatable](r *web.Request, u *U, remember bool) *web.Response {
	err := auth.LoginWithTwoFactor(r, u, remember)
	if errors.Is(err, auth.ErrTwoFactorRequired) {
		target, err := urls.Route(r, "two-factor.challenge")
		if err != nil {
			return web.Fail(err)
		}
		return accountRedirect(r, target)
	}
	if err != nil {
		return web.Fail(err)
	}
	return nil
}
func accountRedirect(r *web.Request, target string) *web.Response {
	if r.ExpectsJSON() {
		return web.JSON(map[string]any{"redirect": target})
	}
	return web.Redirect(target)
}
func accountStatus(r *web.Request, message, target string) *web.Response {
	if r.ExpectsJSON() {
		return web.JSON(map[string]any{"status": message})
	}
	r.Session().Flash("flash", message)
	return web.Redirect(target)
}
func accountIntended(r *web.Request, fallback string) *web.Response {
	if !r.ExpectsJSON() {
		return auth.RedirectIntended(fallback)
	}
	if target, ok := r.Session().Get("url.intended").(string); ok && target != "" {
		fallback = target
		r.Session().Forget("url.intended")
	}
	return accountRedirect(r, fallback)
}
func readAccountBody(r *web.Request) (map[string]any, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		data := map[string]any{}
		for key := range r.PostForm {
			data[key] = r.PostForm.Get(key)
		}
		data["remember"] = r.PostForm.Get("remember") == "on" || r.PostForm.Get("remember") == "1"
		return data, nil
	}
	return readJSONBody(r)
}
func (a *accounts[U, P]) sendVerification(r *web.Request, u *U) error {
	if _, has := accountColumn(u, "email_verified_at"); !has {
		return nil
	}
	return auth.SendVerificationLink[U, P](r, P(u))
}
func (p *Panel) accountBodyError(r *web.Request) *web.Response {
	return accountError("_form", p.tr(r).T("authInvalidBody"), 422)
}
func (p *Panel) verificationFailure(r *web.Request, err error) {
	r.Report(err)
	r.Session().Flash("flash", p.tr(r).T("authVerificationFailed"))
}
func (a *accounts[U, P]) guard(r *web.Request, verified bool) *web.Response {
	if !auth.Check(r) {
		if r.ExpectsJSON() {
			return web.Abort(http.StatusUnauthorized)
		}
		if r.Method == http.MethodGet && r.HasSession() {
			r.Session().Put("url.intended", r.FullURL())
		}
		return accountRedirect(r, a.p.Prefix+"/login")
	}
	if a.cfg.RequireTwoFactor && r.URL.Path != a.p.Prefix+"/profile" && !strings.HasPrefix(r.URL.Path, a.p.Prefix+"/profile/two-factor") && r.URL.Path != a.p.Prefix+"/logout" {
		v, err := loadTwoFactor(r, auth.ID(r))
		if err != nil {
			return web.Fail(err)
		}
		if v == nil || !v.confirmed.Valid {
			return accountRedirect(r, a.p.Prefix+"/profile#security")
		}
	}
	if verified && a.cfg.RequireVerifiedEmail {
		res := (auth.RequireVerifiedEmail{}).Handle(r, func(*web.Request) *web.Response { return nil })
		if res != nil {
			if r.ExpectsJSON() {
				return accountError("email", a.p.tr(r).T("authVerificationRequired"), 403)
			}
			r.Session().Keep("flash")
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
		var uid, email string
		if u := auth.User[U](r); u != nil {
			v := a.view(u)
			uid = fmt.Sprint(v["id"])
			email = fmt.Sprint(v["email"])
		}
		if err := auth.LogoutCurrentDevice(r); err != nil {
			return web.Fail(err)
		}
		p.logAuthEvent(r, LoginEventLogout, uid, email, "")
		return accountRedirect(r, p.Prefix+"/login")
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
		if res := p.accountThrottle(r, "verify", auth.ID(r)); res != nil {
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
		props["user"] = a.view(auth.User[U](r))
		v, err := loadTwoFactor(r, auth.ID(r))
		if err != nil {
			return web.Fail(err)
		}
		props["two_factor_enabled"] = v != nil && v.confirmed.Valid
		props["other_devices_enabled"] = true
		return inertia.Render("Admin/Auth/Profile", inertia.Props(props))
	}))
	rt.Put(p.Prefix+"/profile", protected(a.profile))
	rt.Post(p.Prefix+"/profile/two-factor", protected(a.twoFactorManage))
	rt.Post(p.Prefix+"/profile/other-devices", protected(a.otherDevices))
	rt.Get(p.Prefix+"/two-factor-challenge", local(a.twoFactorChallenge))
	rt.Post(p.Prefix+"/two-factor-challenge", local(a.twoFactorChallenge))
}
func (a *accounts[U, P]) page(r *web.Request, name string, props inertia.Props) *web.Response {
	if props == nil {
		props = inertia.Props{}
	}
	props["panel"] = a.p.panelMeta(r)
	props["flash"] = r.Session().Get("flash")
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
	return "asaka:" + p.Prefix + ":" + action + ":" + strings.ToLower(strings.TrimSpace(email)) + "|" + r.IPNetwork()
}
func (p *Panel) accountThrottle(r *web.Request, action, email string) *web.Response {
	key := p.accountRateKey(r, action, email)
	return p.accountLimit(r, key, 5)
}
func (p *Panel) accountLimit(r *web.Request, key string, limit int) *web.Response {
	_, err := rate.Attempt(r, key, rate.PerMinute(limit))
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

// Auth observers must not interrupt account operations. The framework uses an
// internal dispatch-and-report helper; report errors and recover listener panics
// around the public dispatcher for these account operations.
func dispatchAccountEvent(r *web.Request, e any) {
	defer func() {
		if p := recover(); p != nil {
			r.Report(fmt.Errorf("asaka: listener of %T panicked: %v", e, p))
		}
	}()
	if err := event.Dispatch(r, e); err != nil {
		r.Report(err)
	}
}
func loginThrottled(r *web.Request, login string, res *web.Response) {
	if res.Status != http.StatusTooManyRequests {
		return
	}
	// accountLimit's Retry-After is rounded up to seconds for HTTP clients.
	seconds, _ := strconv.Atoi(res.Header.Get("Retry-After"))
	dispatchAccountEvent(r, auth.LoginThrottled{Login: login, IP: r.IP(), RetryAfter: time.Duration(seconds) * time.Second})
}
func (a *accounts[U, P]) login(r *web.Request) *web.Response {
	r.Session().Forget(a.pendingKey())
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	email, password := strings.ToLower(strings.TrimSpace(payloadText(in, "email"))), payloadText(in, "password")
	u, err := a.findEmail(r, email)
	if err != nil {
		return web.Fail(err)
	}
	uid := ""
	if u != nil {
		uid = a.view(u)["id"].(string)
	}
	failureKey := a.failureKey(uid, email)
	if a.cfg.AccountFailureLimit >= 0 {
		if _, err := rate.Check(r, failureKey, a.failureLimit()); err != nil {
			var over *rate.TooManyAttemptsError
			if !errors.As(err, &over) {
				return web.Fail(err)
			}
			dispatchAccountEvent(r, auth.LoginThrottled{Login: email, IP: r.IP(), RetryAfter: over.RetryAfter})
			a.p.logAuthEvent(r, LoginEventRateLimited, uid, email, "account_limit")
			return accountError("email", a.p.tr(r).T("authAccountThrottled"), 429).
				WithHeader("Retry-After", strconv.Itoa(max(1, int(over.RetryAfter.Seconds()))))
		}
	}
	ipKey := "asaka:" + a.p.Prefix + ":login-ip|" + r.IPNetwork()
	if res := a.p.accountLimit(r, ipKey, 60); res != nil {
		loginThrottled(r, email, res)
		a.p.logAuthEvent(r, LoginEventRateLimited, "", email, "rate_limited")
		return res
	}
	var keys []string
	var knownUserID string
	if u != nil {
		v := a.view(u)
		email = v["email"].(string)
		knownUserID = v["id"].(string)
		keys = append(keys, "asaka:"+a.p.Prefix+":login-user|"+knownUserID+"|"+r.IPNetwork())
		if res := a.p.accountLimit(r, keys[0], 5); res != nil {
			loginThrottled(r, email, res)
			a.p.logAuthEvent(r, LoginEventRateLimited, knownUserID, email, "rate_limited")
			return res
		}
	}
	remember, _ := in["remember"].(bool)
	validated, err := auth.Validate[U](r, email, password)
	if e, ok := errors.AsType[*web.Error](err); ok && e.Status == http.StatusTooManyRequests {
		seconds := e.Header.Get("Retry-After")
		a.p.logAuthEvent(r, LoginEventRateLimited, knownUserID, email, "rate_limited")
		return accountError("email", a.p.tr(r).T("authThrottled", "seconds", seconds), e.Status).WithHeader("Retry-After", seconds)
	}
	if err != nil {
		return web.Fail(err)
	}
	if validated == nil {
		dispatchAccountEvent(r, auth.LoginFailed[U]{User: u, Login: email})
		if a.cfg.AccountFailureLimit >= 0 {
			if err := rate.Hit(r, failureKey, a.failureLimit()); err != nil {
				return web.Fail(err)
			}
		}
		a.p.logAuthEvent(r, LoginEventFailed, knownUserID, email, "invalid_credentials")
		return accountError("email", a.p.tr(r).T("authInvalid"), 422)
	}
	v, err := loadTwoFactor(r, a.view(validated)["id"].(string))
	if err != nil {
		return web.Fail(err)
	}
	if v != nil && v.confirmed.Valid {
		b, _ := json.Marshal(struct {
			ID       string
			Remember bool
			Expires  int64
			Keys     []string
		}{a.view(validated)["id"].(string), remember, date.Now(r).Add(5 * time.Minute).Unix(), keys})
		r.Session().Put(a.pendingKey(), string(b))
		return accountRedirect(r, a.p.Prefix+"/two-factor-challenge")
	}
	if challenge := accountLogin(r, validated, remember); challenge != nil {
		return challenge
	}
	if err := rate.Clear(r, failureKey); err != nil {
		return web.Fail(err)
	}
	for _, key := range keys {
		if err := rate.Clear(r, key); err != nil {
			return web.Fail(err)
		}
	}
	if loggedIn := auth.User[U](r); loggedIn != nil {
		v := a.view(loggedIn)
		knownUserID = fmt.Sprint(v["id"])
		email = fmt.Sprint(v["email"])
	}
	a.p.logAuthEvent(r, LoginEventSucceeded, knownUserID, email, "")
	return accountIntended(r, a.p.Prefix)
}
func (a *accounts[U, P]) forgot(r *web.Request) *web.Response {
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	email := strings.ToLower(strings.TrimSpace(payloadText(in, "email")))
	if !strings.Contains(email, "@") || len([]rune(email)) > 255 {
		return accountError("email", a.p.tr(r).T("authEmailRequired"), 422)
	}
	if res := a.p.accountThrottle(r, "forgot", email); res != nil {
		return res
	}
	u, err := a.findEmail(r, email)
	if err != nil {
		return web.Fail(err)
	}
	if u != nil {
		email = a.view(u)["email"].(string)
	}
	if err := auth.SendResetLink[U, P](r, email); err != nil {
		return web.Fail(err)
	}
	return accountStatus(r, a.p.tr(r).T("authResetSent"), a.p.Prefix+"/forgot-password")
}
func (a *accounts[U, P]) reset(r *web.Request) *web.Response {
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	password := payloadText(in, "password")
	if len(password) < 8 || len(password) > 72 {
		return accountError("password", a.p.tr(r).T("authPasswordLength"), 422)
	}
	if password != payloadText(in, "password_confirmation") {
		return accountError("password_confirmation", a.p.tr(r).T("authPasswordConfirmation"), 422)
	}
	email := strings.ToLower(strings.TrimSpace(payloadText(in, "email")))
	if len([]rune(email)) > 255 {
		return accountError("email", a.p.tr(r).T("authEmailLength"), 422)
	}
	if res := a.p.accountThrottle(r, "reset", email); res != nil {
		return res
	}
	u, err := a.findEmail(r, email)
	if err != nil {
		return web.Fail(err)
	}
	var resetUserID string
	if u != nil {
		v := a.view(u)
		email = v["email"].(string)
		resetUserID = v["id"].(string)
	}
	if _, err := auth.ResetPassword[U](r, email, payloadText(in, "token"), password); err != nil {
		var input *web.InputError
		if errors.As(err, &input) {
			return accountError("email", a.p.tr(r).T("authResetInvalid"), 422)
		}
		return web.Fail(err)
	}
	if err := rate.Clear(r, a.failureKey(resetUserID, email)); err != nil {
		return web.Fail(err)
	}
	a.p.logAuthEvent(r, LoginEventPasswordReset, resetUserID, email, "")
	return accountRedirect(r, a.p.Prefix+"/login")
}
func (a *accounts[U, P]) resend(r *web.Request) *web.Response {
	if res := a.p.accountThrottle(r, "resend", auth.ID(r)); res != nil {
		return res
	}
	if err := a.sendVerification(r, auth.User[U](r)); err != nil {
		r.Report(err)
		return accountStatus(r, a.p.tr(r).T("authVerificationFailed"), a.p.Prefix+"/email/verify")
	}
	return accountStatus(r, a.p.tr(r).T("authVerificationSent"), a.p.Prefix+"/email/verify")
}
func (a *accounts[U, P]) register(r *web.Request) *web.Response {
	if res := a.p.accountThrottle(r, "register", ""); res != nil {
		return res
	}
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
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
		var input *web.InputError
		if errors.As(err, &input) {
			return web.Fail(input)
		}
		r.Report(err)
		return accountError("_form", a.p.tr(r).T("authRegisterFailed"), 422)
	}
	if u == nil {
		return web.Fail(fmt.Errorf("asaka: Accounts.Register returned a nil user"))
	}
	dispatchAccountEvent(r, auth.Registered[U]{User: *u})
	if challenge := accountLogin(r, u, false); challenge != nil {
		return challenge
	}
	if err := a.sendVerification(r, u); err != nil {
		a.p.verificationFailure(r, err)
	}
	return accountIntended(r, a.p.Prefix)
}
func (a *accounts[U, P]) profile(r *web.Request) *web.Response {
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	name, email, password, errs := validateProfilePayloadIn(a.p.tr(r), in)
	email = strings.ToLower(email)
	if len(password) > 72 {
		errs["password"] = a.p.tr(r).T("authPasswordLength")
	}
	u := auth.User[U](r)
	emailChanged := !strings.EqualFold(email, a.view(u)["email"].(string))
	if emailChanged || password != "" {
		if res := a.p.accountLimit(r, "asaka:"+a.p.Prefix+":profile|"+auth.ID(r), 5); res != nil {
			return res
		}
		if err := auth.CurrentPassword.Validate(r, validation.Field{Value: payloadText(in, "current_password"), Present: true}); err != nil {
			errs["current_password"] = a.p.tr(r).T("authCurrentPassword")
		}
	}
	if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(422)
	}
	other, err := a.findEmail(r, email)
	if err != nil {
		return web.Fail(err)
	}
	if other != nil && a.view(other)["id"] != a.view(u)["id"] {
		return accountError("email", a.p.tr(r).T("authEmailTaken"), 422)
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
		if _, has := accountColumn(u, "email_verified_at"); emailChanged && has {
			values["email_verified_at"] = nil
		}
		return model.Update(ctx, u, values)
	})
	if err != nil {
		return web.Fail(err)
	}
	r.Session().Flash("flash", a.p.tr(r).T("authProfileUpdated"))
	if emailChanged {
		fresh, err := model.Find[U](r, a.view(u)["id"])
		if err != nil {
			return web.Fail(err)
		}
		if err := a.sendVerification(r, &fresh); err != nil {
			a.p.verificationFailure(r, err)
		}
	}
	if password != "" {
		if err := auth.UpdatePassword(r, password); err != nil {
			return web.Fail(err)
		}
	}
	return accountRedirect(r, a.p.Prefix+"/profile")
}

func (a *accounts[U, P]) failureKey(uid, email string) string {
	identity := "email:" + strings.ToLower(strings.TrimSpace(email))
	if uid != "" {
		identity = "user:" + uid
	}
	return "asaka:" + a.p.Prefix + ":account-failures:" + identity
}
func (a *accounts[U, P]) failureLimit() rate.Limit {
	n := a.cfg.AccountFailureLimit
	if n <= 0 {
		n = 20
	}
	window := a.cfg.AccountFailureWindow
	if window <= 0 {
		window = time.Hour
	}
	return rate.Per(n, window)
}

func (a *accounts[U, P]) otherDevices(r *web.Request) *web.Response {
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	if res := a.p.accountLimit(r, "asaka:"+a.p.Prefix+":other-devices:"+auth.ID(r), 5); res != nil {
		return res
	}
	if a.cfg.OtherDevicesAllowed != nil {
		if err := a.cfg.OtherDevicesAllowed(r, auth.User[U](r)); err != nil {
			return accountError("current_password", err.Error(), 422)
		}
	}
	password := payloadText(in, "current_password")
	if err := auth.LogoutOtherDevices(r, password); err != nil {
		if _, invalid := errors.AsType[*web.InputError](err); invalid {
			return accountError("current_password", a.p.tr(r).T("authCurrentPassword"), 422)
		}
		return web.Fail(err)
	}
	v := a.view(auth.User[U](r))
	a.p.logAuthEvent(r, LoginEventLogout, auth.ID(r), fmt.Sprint(v["email"]), "other_devices")
	return web.JSON(map[string]any{"status": a.p.tr(r).T("authOtherDevicesSignedOut")})
}

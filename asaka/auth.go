package asaka

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/rate"
	"go.laravel.com/web"
	"golang.org/x/crypto/bcrypt"
)

// AuthUser represents the currently signed-in admin panel user.
type AuthUser struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role,omitempty"`
}

// AuthConfig enables Filament-style built-in Login, Registration, Password Reset, and Profile pages.
type AuthConfig struct {
	Enabled            bool
	EnableRegistration bool
	EnableProfile      bool
	Table              string // defaults to "users"
	NameColumn         string // defaults to "name"
	EmailColumn        string // defaults to "email"
	PasswordColumn     string // defaults to "password"
	// Optional custom authenticator; if nil, authenticates against Table using bcrypt.
	Authenticate func(ctx context.Context, email, password string) (*AuthUser, error)
	// Optional custom user loader by ID.
	LoadUser func(ctx context.Context, id int64) (*AuthUser, error)
}

func (c *AuthConfig) table() string {
	if c != nil && c.Table != "" {
		return c.Table
	}
	return "users"
}

func (c *AuthConfig) nameCol() string {
	if c != nil && c.NameColumn != "" {
		return c.NameColumn
	}
	return "name"
}

func (c *AuthConfig) emailCol() string {
	if c != nil && c.EmailColumn != "" {
		return c.EmailColumn
	}
	return "email"
}

func (c *AuthConfig) passCol() string {
	if c != nil && c.PasswordColumn != "" {
		return c.PasswordColumn
	}
	return "password"
}

func (p *Panel) authSessionKey() string {
	return "asaka_auth_uid_" + p.idKey()
}

// requestOwner identifies who is making the request, for owner-scoped exports and
// jobs. It returns "" when the panel cannot tell users apart (single-user or
// anonymous panel), in which case everything is shared.
func (p *Panel) requestOwner(r *web.Request) string {
	if p.NotificationRecipient != nil {
		return p.NotificationRecipient(r)
	}
	// API requests have no panel session. Explicit resolvers still take priority.
	if r != nil && isAPI(r) && (p.RBAC == nil || p.RBAC.ResolveUserID == nil) {
		if id := auth.ID(r); id != "" {
			return "api:" + id
		}
		return ""
	}
	if owner := resolveRBACUserID(p, p.RBAC, r); owner != "" {
		return owner
	}
	if r != nil && !p.hasNotificationAccounts() {
		id := auth.ID(r)
		if isAPI(r) && id != "" {
			return "api:" + id
		}
		return id
	}
	return ""
}

// CurrentUser returns the authenticated AuthUser for the current request, or nil.
func (p *Panel) CurrentUser(r *web.Request) *AuthUser {
	if p.Auth == nil || !p.Auth.Enabled || r == nil || r.Session() == nil {
		return nil
	}
	raw := r.Session().Get(p.authSessionKey())
	if raw == nil {
		return nil
	}
	var uid int64
	switch v := raw.(type) {
	case int64:
		uid = v
	case int:
		uid = int64(v)
	case float64:
		uid = int64(v)
	default:
		return nil
	}
	if uid <= 0 {
		return nil
	}
	if p.Auth.LoadUser != nil {
		u, err := p.Auth.LoadUser(r, uid)
		if err == nil {
			return u
		}
		return nil
	}
	conn := db.From(r)
	if conn == nil {
		return nil
	}
	var u AuthUser
	q := fmt.Sprintf(`SELECT "id", %s, %s FROM %s WHERE "id" = $1 LIMIT 1`, quoteIdent(p.Auth.nameCol()), quoteIdent(p.Auth.emailCol()), quoteIdent(p.Auth.table()))
	q, args := dialectOf(conn).RewriteSQLWithArgs(q, uid)
	if err := conn.QueryRowContext(r, q, args...).Scan(&u.ID, &u.Name, &u.Email); err != nil {
		return nil
	}
	return &u
}

func (p *Panel) handleLoginPage(r *web.Request) *web.Response {
	if p.CurrentUser(r) != nil {
		return accountRedirect(r, p.Prefix)
	}
	return inertia.Render("Admin/Auth/Login", inertia.Props{
		"panel":               p.panelMeta(r),
		"enable_registration": p.Auth != nil && p.Auth.EnableRegistration,
		"flash":               r.Session().Get("flash"),
	})
}

func (p *Panel) handleLoginSubmit(r *web.Request) *web.Response {
	if p.Auth == nil || !p.Auth.Enabled {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readAccountBody(r)
	if err != nil {
		return p.accountBodyError(r)
	}
	email := strings.TrimSpace(fmt.Sprintf("%v", payload["email"]))
	password := fmt.Sprintf("%v", payload["password"])
	if email == "" || email == "<nil>" || password == "" || password == "<nil>" {
		return web.JSON(map[string]any{"errors": map[string]string{"email": p.tr(r).T("authRequired")}}).WithStatus(http.StatusUnprocessableEntity)
	}

	keys := []string{p.accountRateKey(r, "login", email), "asaka:" + p.Prefix + ":login-ip|" + r.IPNetwork()}
	if res := p.accountLimit(r, keys[0], 5); res != nil {
		p.logAuthEvent(r, LoginEventRateLimited, "", email, "rate_limited")
		return res
	}
	if res := p.accountLimit(r, keys[1], 60); res != nil {
		p.logAuthEvent(r, LoginEventRateLimited, "", email, "rate_limited")
		return res
	}
	var knownUserID string
	// Count known database users before checking their password, including aliases
	// that compare equal under the database collation.
	if p.Auth.Authenticate == nil {
		var id int64
		q := fmt.Sprintf(`SELECT "id" FROM %s WHERE LOWER(%s) = LOWER($1) ORDER BY "id" LIMIT 1`, quoteIdent(p.Auth.table()), quoteIdent(p.Auth.emailCol()))
		q, args := dialectOf(db.From(r)).RewriteSQLWithArgs(q, email)
		lookupErr := db.From(r).QueryRowContext(r, q, args...).Scan(&id)
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			return web.Fail(lookupErr)
		}
		if lookupErr == nil {
			knownUserID = strconv.FormatInt(id, 10)
			keys = append(keys, "asaka:"+p.Prefix+":login-user|"+knownUserID+"|"+r.IPNetwork())
			if res := p.accountLimit(r, keys[2], 5); res != nil {
				p.logAuthEvent(r, LoginEventRateLimited, knownUserID, email, "rate_limited")
				return res
			}
		}
	}
	var user *AuthUser
	if p.Auth.Authenticate != nil {
		user, err = p.Auth.Authenticate(r, email, password)
	} else {
		user, err = p.defaultAuthenticate(r, email, password)
		if err != nil && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return web.Fail(err)
		}
	}
	// A custom authenticator may return an identity without using AuthConfig.Table.
	if user != nil && len(keys) == 2 {
		knownUserID = strconv.FormatInt(user.ID, 10)
		keys = append(keys, "asaka:"+p.Prefix+":login-user|"+knownUserID+"|"+r.IPNetwork())
		if res := p.accountLimit(r, keys[2], 5); res != nil {
			p.logAuthEvent(r, LoginEventRateLimited, knownUserID, user.Email, "rate_limited")
			return res
		}
	}
	if err != nil || user == nil {
		p.logAuthEvent(r, LoginEventFailed, knownUserID, email, "invalid_credentials")
		return web.JSON(map[string]any{"errors": map[string]string{"email": p.tr(r).T("authInvalid")}}).WithStatus(http.StatusUnprocessableEntity)
	}

	for i, key := range keys {
		// Successful logins still count toward the IP-wide limit.
		if i == 1 {
			continue
		}
		if err := rate.Clear(r, key); err != nil {
			return web.Fail(err)
		}
	}
	r.Session().Regenerate()
	r.Session().Put(p.authSessionKey(), user.ID)
	p.logAuthEvent(r, LoginEventSucceeded, strconv.FormatInt(user.ID, 10), user.Email, "")
	Notify(p.tr(r).T("authWelcome", "name", user.Name)).Success().Send(r)
	return accountRedirect(r, p.Prefix)
}

func (p *Panel) defaultAuthenticate(r *web.Request, email, password string) (*AuthUser, error) {
	conn := db.From(r)
	var (
		u    AuthUser
		hash string
	)
	q := fmt.Sprintf(`SELECT "id", %s, %s, %s FROM %s WHERE LOWER(%s) = LOWER($1) ORDER BY "id" LIMIT 1`,
		quoteIdent(p.Auth.nameCol()), quoteIdent(p.Auth.emailCol()), quoteIdent(p.Auth.passCol()), quoteIdent(p.Auth.table()), quoteIdent(p.Auth.emailCol()))
	q, args := dialectOf(conn).RewriteSQLWithArgs(q, email)
	if err := conn.QueryRowContext(r, q, args...).Scan(&u.ID, &u.Name, &u.Email, &hash); err != nil {
		return nil, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		// Unsupported or malformed stored hashes are authentication failures too.
		return nil, bcrypt.ErrMismatchedHashAndPassword
	}
	return &u, nil
}

func (p *Panel) handleLogout(r *web.Request) *web.Response {
	user := p.CurrentUser(r)
	if r.Session() != nil {
		r.Session().Forget(p.authSessionKey(), p.tenantSessionKey())
		r.Session().Regenerate()
	}
	if user != nil {
		p.logAuthEvent(r, LoginEventLogout, strconv.FormatInt(user.ID, 10), user.Email, "")
	}
	return accountRedirect(r, p.Prefix+"/login")
}

func (p *Panel) handleRegisterPage(r *web.Request) *web.Response {
	if p.Auth == nil || !p.Auth.Enabled || !p.Auth.EnableRegistration {
		return web.Abort(http.StatusNotFound)
	}
	if p.CurrentUser(r) != nil {
		return accountRedirect(r, p.Prefix)
	}
	return inertia.Render("Admin/Auth/Register", inertia.Props{
		"panel": p.panelMeta(r),
		"flash": r.Session().Get("flash"),
	})
}

func (p *Panel) handleRegisterSubmit(r *web.Request) *web.Response {
	if p.Auth == nil || !p.Auth.Enabled || !p.Auth.EnableRegistration {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readAccountBody(r)
	if err != nil {
		return p.accountBodyError(r)
	}
	if res := p.accountThrottle(r, "register", ""); res != nil {
		return res
	}
	name := strings.TrimSpace(fmt.Sprintf("%v", payload["name"]))
	email := strings.TrimSpace(fmt.Sprintf("%v", payload["email"]))
	password := fmt.Sprintf("%v", payload["password"])

	errs := map[string]string{}
	if name == "" || name == "<nil>" {
		errs["name"] = p.tr(r).T("authNameRequired")
	}
	if email == "" || email == "<nil>" || !strings.Contains(email, "@") {
		errs["email"] = p.tr(r).T("authEmailRequired")
	}
	if len(password) < 8 || password == "<nil>" {
		errs["password"] = p.tr(r).T("authPasswordShort")
	}
	if len(password) > 72 {
		errs["password"] = p.tr(r).T("authPasswordLength")
	}
	if utf8.RuneCountInString(name) > 255 {
		errs["name"] = p.tr(r).T("authNameLength")
	}
	if utf8.RuneCountInString(email) > 255 {
		errs["email"] = p.tr(r).T("authEmailLength")
	}
	if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}

	conn := db.From(r)
	var exists int64
	checkSQL := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE LOWER(%s) = LOWER($1)`, quoteIdent(p.Auth.table()), quoteIdent(p.Auth.emailCol()))
	checkSQL, checkArgs := dialectOf(conn).RewriteSQLWithArgs(checkSQL, email)
	if err := conn.QueryRowContext(r, checkSQL, checkArgs...).Scan(&exists); err != nil {
		return web.Fail(err)
	}
	if exists > 0 {
		return web.JSON(map[string]any{"errors": map[string]string{"email": p.tr(r).T("authEmailTaken")}}).WithStatus(http.StatusUnprocessableEntity)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return web.Fail(err)
	}
	now := time.Now()
	q := fmt.Sprintf(`INSERT INTO %s (%s, %s, %s, "created_at", "updated_at") VALUES ($1, $2, $3, $4, $5)`,
		quoteIdent(p.Auth.table()), quoteIdent(p.Auth.nameCol()), quoteIdent(p.Auth.emailCol()), quoteIdent(p.Auth.passCol()))
	uid, err := insertReturningID(r, conn, dialectOf(conn), q, name, email, string(hash), now, now)
	if err != nil {
		return web.Fail(err)
	}

	r.Session().Regenerate()
	r.Session().Put(p.authSessionKey(), uid)
	Notify(p.tr(r).T("authCreated", "title", p.Title)).Success().Send(r)
	return accountRedirect(r, p.Prefix)
}

func (p *Panel) handleProfilePage(r *web.Request) *web.Response {
	user := p.CurrentUser(r)
	if user == nil {
		return accountRedirect(r, p.Prefix+"/login")
	}
	props := p.sharedPageProps(r)
	props["user"] = user
	return inertia.Render("Admin/Auth/Profile", inertia.Props(props))
}

func validateProfilePayload(payload map[string]any) (name, email, password string, errs map[string]string) {
	return validateProfilePayloadIn(translator{}, payload)
}

func validateProfilePayloadIn(t translator, payload map[string]any) (name, email, password string, errs map[string]string) {
	if rawName, ok := payload["name"]; ok && rawName != nil {
		name = strings.TrimSpace(fmt.Sprintf("%v", rawName))
	}
	if rawEmail, ok := payload["email"]; ok && rawEmail != nil {
		email = strings.TrimSpace(fmt.Sprintf("%v", rawEmail))
	}
	// Preserve leading/trailing whitespace in passwords verbatim.
	if rawPass, ok := payload["password"]; ok && rawPass != nil {
		password = fmt.Sprintf("%v", rawPass)
	}

	errs = map[string]string{}
	if name == "" {
		errs["name"] = t.T("authNameRequired")
	}
	if email == "" || !strings.Contains(email, "@") {
		errs["email"] = t.T("authEmailRequired")
	}
	if password != "" && len(password) < 8 {
		errs["password"] = t.T("authNewPasswordShort")
	}
	if len(password) > 72 {
		errs["password"] = t.T("authPasswordLength")
	}
	if utf8.RuneCountInString(name) > 255 {
		errs["name"] = t.T("authNameLength")
	}
	if utf8.RuneCountInString(email) > 255 {
		errs["email"] = t.T("authEmailLength")
	}
	return name, email, password, errs
}

func (p *Panel) handleProfileUpdate(r *web.Request) *web.Response {
	user := p.CurrentUser(r)
	if user == nil {
		return web.Abort(http.StatusUnauthorized)
	}
	payload, err := readAccountBody(r)
	if err != nil {
		return p.accountBodyError(r)
	}
	name, email, password, errs := validateProfilePayloadIn(p.tr(r), payload)
	if !strings.EqualFold(email, user.Email) || password != "" {
		if res := p.accountLimit(r, "asaka:"+p.Prefix+":profile|"+strconv.FormatInt(user.ID, 10), 5); res != nil {
			return res
		}
		current := payloadText(payload, "current_password")
		verified, verifyErr := func() (*AuthUser, error) {
			if p.Auth.Authenticate != nil {
				return p.Auth.Authenticate(r, user.Email, current)
			}
			return p.defaultAuthenticate(r, user.Email, current)
		}()
		if verifyErr != nil || verified == nil || verified.ID != user.ID {
			errs["current_password"] = p.tr(r).T("authCurrentPassword")
		}
	}

	if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}

	conn := db.From(r)
	var exists int64
	checkQ := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE LOWER(%s) = LOWER($1) AND "id" != $2`,
		quoteIdent(p.Auth.table()), quoteIdent(p.Auth.emailCol()))
	checkQ, checkArgs := dialectOf(conn).RewriteSQLWithArgs(checkQ, email, user.ID)
	if err := conn.QueryRowContext(r, checkQ, checkArgs...).Scan(&exists); err != nil {
		return web.Fail(err)
	}
	if exists > 0 {
		return web.JSON(map[string]any{"errors": map[string]string{"email": p.tr(r).T("authEmailTaken")}}).WithStatus(http.StatusUnprocessableEntity)
	}

	if password != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return web.Fail(err)
		}
		q := fmt.Sprintf(`UPDATE %s SET %s = $1, %s = $2, %s = $3, "updated_at" = $4 WHERE "id" = $5`,
			quoteIdent(p.Auth.table()), quoteIdent(p.Auth.nameCol()), quoteIdent(p.Auth.emailCol()), quoteIdent(p.Auth.passCol()))
		q, args := dialectOf(conn).RewriteSQLWithArgs(q, name, email, string(hash), time.Now(), user.ID)
		if _, err := conn.ExecContext(r, q, args...); err != nil {
			return web.Fail(err)
		}
	} else {
		q := fmt.Sprintf(`UPDATE %s SET %s = $1, %s = $2, "updated_at" = $3 WHERE "id" = $4`,
			quoteIdent(p.Auth.table()), quoteIdent(p.Auth.nameCol()), quoteIdent(p.Auth.emailCol()))
		q, args := dialectOf(conn).RewriteSQLWithArgs(q, name, email, time.Now(), user.ID)
		if _, err := conn.ExecContext(r, q, args...); err != nil {
			return web.Fail(err)
		}
	}

	Notify(p.tr(r).T("authProfileUpdated")).Success().Send(r)
	r.Session().Flash("flash", p.tr(r).T("authProfileUpdated"))
	return accountRedirect(r, p.Prefix+"/profile")
}

package asaka

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/web"
)

func twoFactorDDL(d Dialect) []string {
	timestamp := "TIMESTAMPTZ"
	if d == DialectMySQL {
		timestamp = "DATETIME"
	}
	if d == DialectSQLite {
		timestamp = "DATETIME"
	}
	q := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS "asaka_two_factor" ("user_id" VARCHAR(120) PRIMARY KEY, "secret" TEXT NOT NULL, "confirmed_at" %s NULL, "last_used_step" BIGINT NOT NULL DEFAULT -1, "recovery_codes" TEXT NOT NULL, "created_at" %s NOT NULL, "updated_at" %s NOT NULL)`, timestamp, timestamp, timestamp)
	return []string{d.RewriteSQL(q)}
}

type twoFactorRecord struct {
	secret, recovery string
	confirmed        sql.NullTime
	step             int64
}

func loadTwoFactor(ctx context.Context, id string) (*twoFactorRecord, error) {
	c := db.From(ctx)
	d := dialectOf(c)
	for _, stmt := range twoFactorDDL(d) {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}
	q, args := d.RewriteSQLWithArgs(`SELECT "secret", "confirmed_at", "last_used_step", "recovery_codes" FROM "asaka_two_factor" WHERE "user_id"=$1`, id)
	v := &twoFactorRecord{}
	err := c.QueryRowContext(ctx, q, args...).Scan(&v.secret, &v.confirmed, &v.step, &v.recovery)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}
func twoFactorExec(ctx context.Context, q string, args ...any) (int64, error) {
	c := db.From(ctx)
	q, args = dialectOf(c).RewriteSQLWithArgs(q, args...)
	res, err := c.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
func totpCode(secret string, step int64) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return ""
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(step))
	m := hmac.New(sha1.New, key)
	m.Write(b[:])
	sum := m.Sum(nil)
	i := sum[len(sum)-1] & 15
	n := binary.BigEndian.Uint32(sum[i:i+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}
func randomTwoFactor(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}
func recoveryCodes(ctx context.Context) ([]string, string, error) {
	plain, hashed := []string{}, []string{}
	for i := 0; i < 8; i++ {
		s, err := randomTwoFactor(7)
		if err != nil {
			return nil, "", err
		}
		s = s[:10]
		h, err := hash.Make(ctx, s)
		if err != nil {
			return nil, "", err
		}
		plain = append(plain, s)
		hashed = append(hashed, h)
	}
	b, err := json.Marshal(hashed)
	return plain, string(b), err
}

// consumeTwoFactor uses conditional writes so concurrent requests cannot reuse a code.
func consumeTwoFactor(r *web.Request, id, code string, recovery bool) (bool, error) {
	v, err := loadTwoFactor(r, id)
	if err != nil || v == nil || !v.confirmed.Valid {
		return false, err
	}
	if recovery {
		var codes []string
		if err = json.Unmarshal([]byte(v.recovery), &codes); err != nil {
			return false, err
		}
		for i, h := range codes {
			if hash.Check(strings.ToUpper(strings.TrimSpace(code)), h) {
				b, _ := json.Marshal(append(codes[:i], codes[i+1:]...))
				n, err := twoFactorExec(r, `UPDATE "asaka_two_factor" SET "recovery_codes"=$1,"updated_at"=$2 WHERE "user_id"=$3 AND "recovery_codes"=$4`, string(b), date.Now(r).UTC(), id, v.recovery)
				return n == 1, err
			}
		}
		return false, nil
	}
	secret, err := crypt.DecryptString(r, v.secret)
	if err != nil {
		return false, err
	}
	now := date.Now(r).Unix() / 30
	for step := now - 1; step <= now+1; step++ {
		if step > v.step && len(code) == 6 && subtle.ConstantTimeCompare([]byte(code), []byte(totpCode(secret, step))) == 1 {
			n, err := twoFactorExec(r, `UPDATE "asaka_two_factor" SET "last_used_step"=$1,"updated_at"=$2 WHERE "user_id"=$3 AND "last_used_step"<$1`, step, date.Now(r).UTC(), id)
			return n == 1, err
		}
	}
	return false, nil
}
func (a *accounts[U, P]) pendingKey() string { return "asaka:" + a.p.Prefix + ":two_factor" }
func (a *accounts[U, P]) twoFactorManage(r *web.Request) *web.Response {
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	id := auth.ID(r)
	if res := a.p.accountLimit(r, "asaka:"+a.p.Prefix+":two-factor-manage:"+id, 5); res != nil {
		return res
	}
	action := payloadText(in, "action")
	v, err := loadTwoFactor(r, id)
	if err != nil {
		return web.Fail(err)
	}
	invalid := func() *web.Response { return accountError("code", a.p.tr(r).T("authTwoFactorInvalid"), 422) }
	if action == "enable" {
		if v != nil && v.confirmed.Valid {
			return invalid()
		}
		secret, err := randomTwoFactor(20)
		if err != nil {
			return web.Fail(err)
		}
		encrypted, err := crypt.EncryptString(r, secret)
		if err != nil {
			return web.Fail(err)
		}
		now := date.Now(r).UTC()
		if v == nil {
			_, err = twoFactorExec(r, `INSERT INTO "asaka_two_factor" ("user_id","secret","recovery_codes","created_at","updated_at") VALUES ($1,$2,$3,$4,$4)`, id, encrypted, "[]", now)
		} else {
			_, err = twoFactorExec(r, `UPDATE "asaka_two_factor" SET "secret"=$1,"last_used_step"=-1,"updated_at"=$2 WHERE "user_id"=$3 AND "confirmed_at" IS NULL`, encrypted, now, id)
		}
		if err != nil {
			return web.Fail(err)
		}
		email := a.view(auth.User[U](r))["email"].(string)
		issuer := a.cfg.TwoFactorIssuer
		if issuer == "" {
			issuer = a.p.Title
		}
		uri := "otpauth://totp/" + url.PathEscape(issuer+":"+email) + "?secret=" + secret + "&issuer=" + url.QueryEscape(issuer)
		return web.JSON(map[string]any{"secret": secret, "otpauth_uri": uri})
	}
	if v == nil {
		return invalid()
	}
	if action == "disable" {
		if !auth.CheckPassword(r, payloadText(in, "current_password")) {
			return accountError("current_password", a.p.tr(r).T("authTwoFactorInvalid"), 422)
		}
		_, err = twoFactorExec(r, `DELETE FROM "asaka_two_factor" WHERE "user_id"=$1`, id)
	} else if action == "confirm" || action == "regenerate" {
		if action == "confirm" {
			if v.confirmed.Valid {
				return invalid()
			}
			if a.cfg.TwoFactorAllowed != nil {
				if e := a.cfg.TwoFactorAllowed(r, auth.User[U](r)); e != nil {
					return accountError("code", e.Error(), 422)
				}
			}
			secret, e := crypt.DecryptString(r, v.secret)
			if e != nil {
				return web.Fail(e)
			}
			step := date.Now(r).Unix() / 30
			matched := int64(-1)
			for s := step - 1; s <= step+1; s++ {
				if len(payloadText(in, "code")) == 6 && subtle.ConstantTimeCompare([]byte(totpCode(secret, s)), []byte(payloadText(in, "code"))) == 1 {
					matched = s
				}
			}
			if matched < 0 {
				return invalid()
			}
			n, e := twoFactorExec(r, `UPDATE "asaka_two_factor" SET "confirmed_at"=$1,"last_used_step"=$2 WHERE "user_id"=$3 AND "secret"=$4 AND "confirmed_at" IS NULL`, date.Now(r).UTC(), matched, id, v.secret)
			if e != nil {
				return web.Fail(e)
			}
			if n != 1 {
				return invalid()
			}
		} else {
			if !v.confirmed.Valid {
				return invalid()
			}
			if !auth.CheckPassword(r, payloadText(in, "current_password")) {
				ok, e := consumeTwoFactor(r, id, payloadText(in, "code"), false)
				if e != nil {
					return web.Fail(e)
				}
				if !ok {
					return invalid()
				}
			}
		}
		codes, hashed, e := recoveryCodes(r)
		if e != nil {
			return web.Fail(e)
		}
		_, err = twoFactorExec(r, `UPDATE "asaka_two_factor" SET "recovery_codes"=$1,"updated_at"=$2 WHERE "user_id"=$3`, hashed, date.Now(r).UTC(), id)
		if err != nil {
			return web.Fail(err)
		}
		return web.JSON(map[string]any{"recovery_codes": codes})
	} else {
		return invalid()
	}
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"disabled": true})
}
func (a *accounts[U, P]) twoFactorChallenge(r *web.Request) *web.Response {
	key := a.pendingKey()
	raw, _ := r.Session().Get(key).(string)
	var pending struct {
		ID       string
		Remember bool
		Expires  int64
		Keys     []string
	}
	if json.Unmarshal([]byte(raw), &pending) != nil || date.Now(r).Unix() >= pending.Expires {
		r.Session().Forget(key)
		return accountRedirect(r, a.p.Prefix+"/login")
	}
	if r.Method == "GET" {
		return a.page(r, "TwoFactorChallenge", nil)
	}
	u, err := model.Query[U]().Find(r, pending.ID)
	if err != nil {
		r.Session().Forget(key)
		return accountRedirect(r, a.p.Prefix+"/login")
	}
	email := a.view(&u)["email"].(string)
	if a.cfg.AccountFailureLimit >= 0 {
		if _, e := rate.Check(r, a.failureKey(pending.ID, email), a.failureLimit()); e != nil {
			var over *rate.TooManyAttemptsError
			if !errors.As(e, &over) {
				return web.Fail(e)
			}
			dispatchAccountEvent(r, auth.LoginThrottled{Login: email, IP: r.IP(), RetryAfter: over.RetryAfter})
			return accountError("code", a.p.tr(r).T("authAccountThrottled"), 429).WithHeader("Retry-After", strconv.Itoa(max(1, int((over.RetryAfter+time.Second-1)/time.Second))))
		}
	}
	if res := a.p.accountLimit(r, "asaka:"+a.p.Prefix+":two-factor:"+pending.ID, 5); res != nil {
		loginThrottled(r, email, res)
		if a.cfg.AccountFailureLimit >= 0 {
			if err := rate.Hit(r, a.failureKey(pending.ID, email), a.failureLimit()); err != nil {
				return web.Fail(err)
			}
		}
		a.p.logAuthEvent(r, LoginEventRateLimited, pending.ID, email, "two_factor_limit")
		return res
	}
	in, err := readAccountBody(r)
	if err != nil {
		return a.p.accountBodyError(r)
	}
	recovery, _ := in["recovery"].(bool)
	ok, err := consumeTwoFactor(r, pending.ID, payloadText(in, "code"), recovery)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		dispatchAccountEvent(r, auth.LoginFailed[U]{User: &u, Login: email})
		if a.cfg.AccountFailureLimit >= 0 {
			if err = rate.Hit(r, a.failureKey(pending.ID, email), a.failureLimit()); err != nil {
				return web.Fail(err)
			}
		}
		a.p.logAuthEvent(r, LoginEventFailed, pending.ID, email, "two_factor_invalid")
		return accountError("code", a.p.tr(r).T("authTwoFactorCodeInvalid"), 422)
	}
	if challenge := accountLogin(r, &u, pending.Remember); challenge != nil {
		r.Session().Forget(key)
		return challenge
	}
	r.Session().Forget(key)
	if err = rate.Clear(r, a.failureKey(pending.ID, email)); err != nil {
		return web.Fail(err)
	}
	for i, k := range pending.Keys {
		if i != 1 {
			if err := rate.Clear(r, k); err != nil {
				return web.Fail(err)
			}
		}
	}
	if err := rate.Clear(r, "asaka:"+a.p.Prefix+":two-factor:"+pending.ID); err != nil {
		return web.Fail(err)
	}
	a.p.logAuthEvent(r, LoginEventSucceeded, pending.ID, email, "")
	return accountIntended(r, a.p.Prefix)
}

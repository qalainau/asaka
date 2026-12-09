package asaka_test

import (
	"encoding/base64"
	"strconv"
	"testing"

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
	"go.laravel.com/web"
)

type NvUser struct {
	ID            int64
	Name          string
	Email         string
	Password      string  `json:"-"`
	RememberToken *string `json:"-"`
}

func (NvUser) TableName() string           { return "nv_users" }
func (u NvUser) MailAddress() mail.Address { return mail.Address{Name: u.Name, Email: u.Email} }
func (u NvUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u NvUser) AuthPassword() string      { return u.Password }
func (u NvUser) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}
func (u NvUser) HasVerifiedEmail() bool       { return false }
func (u NvUser) EmailForVerification() string { return u.Email }

func TestAccountsNoVerifiedColumn(t *testing.T) {
	p := asaka.WithAccounts(asaka.New("A", "/a").WithDialect(asaka.DialectSQLite), asaka.Accounts[NvUser]{})
	c := laraveltest.New(t, laravel.Options{
		Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "BCRYPT_ROUNDS": "4"}),
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[NvUser]{}) },
	}).WithoutRedirects()
	ctx := c.Context()
	db.From(ctx).ExecContext(ctx, `CREATE TABLE nv_users (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT, email TEXT UNIQUE, password TEXT, remember_token TEXT NULL, created_at DATETIME NULL, updated_at DATETIME NULL)`)
	h, _ := hash.Make(ctx, "password")
	u := NvUser{Name: "T", Email: "t@example.com", Password: h}
	model.Create(ctx, &u)
	emails := mailtest.New(c)
	c.PostJSON("/a/login", map[string]any{"email": u.Email, "password": "password"})
	r := c.PutJSON("/a/profile", map[string]any{"name": "T", "email": "n@example.com", "current_password": "password"})
	r.AssertOK().AssertSee(`"redirect":"/a/profile"`)
	if n := len(emails.Queued[auth.VerificationEmail]()); n != 0 {
		t.Fatalf("verification emails without verification support: %d", n)
	}
}

type ColumnUser struct {
	ID            int64
	Name          string
	Email         string
	DisplayName   string  `db:"display_name"`
	Contact       string  `db:"contact_email"`
	Password      string  `json:"-"`
	RememberToken *string `json:"-"`
}

func (ColumnUser) TableName() string { return "column_users" }
func (u ColumnUser) MailAddress() mail.Address {
	return mail.Address{Name: u.DisplayName, Email: u.Contact}
}
func (u ColumnUser) AuthIdentifier() string { return strconv.FormatInt(u.ID, 10) }
func (u ColumnUser) AuthPassword() string   { return u.Password }
func (u ColumnUser) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}
func (u ColumnUser) HasVerifiedEmail() bool       { return false }
func (u ColumnUser) EmailForVerification() string { return u.Contact }
func TestAccountsConfiguredViewColumns(t *testing.T) {
	p := asaka.WithAccounts(asaka.New("Columns", "/columns").WithDialect(asaka.DialectSQLite), asaka.Accounts[ColumnUser]{NameColumn: "display_name", EmailColumn: "contact_email"})
	c := laraveltest.New(t, laravel.Options{
		Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": "sqlite::memory:", "SESSION_DRIVER": "memory"}),
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(p)},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(auth.Session[ColumnUser]{})
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
		},
	}).WithoutRedirects()
	u := ColumnUser{ID: 1, Name: "Wrong name", Email: "wrong@example.com", DisplayName: "Configured name", Contact: "configured@example.com"}
	c.ActingAs(&u).WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "test").Get("/columns/profile").AssertOK().AssertSee("Configured name").AssertSee("configured@example.com")
}

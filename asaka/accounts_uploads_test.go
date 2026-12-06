package asaka_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestAccountsPublicUploadsBeforeNonUploadingPanel(t *testing.T) {
	for _, disk := range []string{"", "unused"} {
		t.Run("disk="+disk, func(t *testing.T) {
			public := asaka.New("Public", "/admin").WithoutAuth().WithUploadDisk("local").Register(&asaka.Resource{
				Slug: "photos", Table: "photos", Fields: []asaka.Field{asaka.FileUploadInput("photo", "Photo")},
			})
			team := asaka.WithAccounts(asaka.New("Team", "/team").WithUploadDisk(disk), asaka.Accounts[AcUser]{})
			c := laraveltest.New(t, laravel.Options{
				Env:     config.NewEnv(map[string]string{"APP_ENV": "testing", "APP_KEY": "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "DATABASE_URL": "sqlite::memory:", "SESSION_DRIVER": "memory"}),
				Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{asaka.Package(public, team)},
				Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[AcUser]{}) },
				Configure: func(cfg *config.Config, _ *config.Env) {
					cfg.Filesystems.Disks["unused"] = config.LocalDisk{Root: t.TempDir()}
				},
			}, laraveltest.FakeDisk("local")).WithoutRedirects()
			name := udUpload(t, c, "logo.png", udPNG)
			c.Get("/uploads/asaka/" + name).AssertOK().AssertSee(string(udPNG))
			c.PostJSON("/team/upload", nil).AssertNotFound()
		})
	}
}

func TestAccountsPublicUploadsStillRefuseGuardedUploadFields(t *testing.T) {
	for _, nested := range []bool{false, true} {
		public := asaka.New("Public", "/admin").WithoutAuth().WithUploadDisk("local")
		field := asaka.FileUploadInput("photo", "Photo")
		if nested {
			field = asaka.Repeater("items", "Items", field)
		}
		team := asaka.WithAccounts(asaka.New("Team", "/team"), asaka.Accounts[AcUser]{}).Register(&asaka.Resource{Slug: "photos", Table: "photos", FormSchema: asaka.Schema(asaka.Section("Photo", field.Node()))})
		app, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(public, team)}})
		if app != nil {
			app.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "list guarded panels first") {
			t.Fatalf("guarded uploads accepted: %v", err)
		}
	}
}

func TestUploadsImplicitSecondDiskAccepted(t *testing.T) {
	first := asaka.New("First", "/first").WithoutAuth().WithUploadDisk("local")
	second := asaka.New("Second", "/second").WithoutAuth().Register(&asaka.Resource{Slug: "photos", Table: "photos", Fields: []asaka.Field{asaka.FileUploadInput("photo", "Photo")}})
	app, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(first, second)}})
	if app != nil {
		defer app.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
}
func TestCustomFieldsRequireUploadGuardOrder(t *testing.T) {
	public := asaka.New("Public", "/public").WithoutAuth()
	guarded := asaka.New("Guarded", "/guarded").WithAuthGuard(func(*web.Request) *web.Response { return nil }).Register(&asaka.Resource{Slug: "custom", Table: "custom", Fields: []asaka.Field{{Name: "custom", Type: "custom"}}})
	app, err := pkBuild(laravel.Options{Packages: []laravel.Package{asaka.Package(public, guarded)}})
	if app != nil {
		defer app.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "list guarded panels first") {
		t.Fatalf("want upload guard error, got %v", err)
	}
}
func TestCustomFieldRegistersUploadRoute(t *testing.T) {
	p := asaka.New("Custom", "/custom").WithoutAuth().Register(&asaka.Resource{Slug: "items", Table: "items", Fields: []asaka.Field{{Name: "custom", Type: "custom"}}})
	rt := routing.New()
	p.Mount(rt)
	for _, route := range rt.Routes() {
		if len(route.Methods) == 1 && route.Methods[0] == "POST" && route.URI == "/custom/upload" {
			return
		}
	}
	t.Fatal("custom field has no upload route")
}

func TestSingleGuardedPanelKeepsUploadEndpoint(t *testing.T) {
	c, _, u := acSetup(t, false, nil)
	c.PostJSON("/accounts/login", map[string]any{"email": u.Email, "password": "password"}).AssertOK()
	c.PostJSON("/accounts/upload", nil).AssertStatus(400)
}

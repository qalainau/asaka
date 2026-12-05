package asaka_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/vite"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

// buNonce is the nonce of the content security policy of buApp.
const buNonce = "n0nce-test"

// buCSP gives each request a nonce, as the framework's guide does.
type buCSP struct{}

func (buCSP) Handle(r *web.Request, next web.Next) *web.Response {
	return next(r.WithContext(vite.WithCSPNonce(r.Context(), buNonce)))
}

const buExtEntry = "resources/js/asaka-extensions.ts"

// buPublic writes an application public directory with a Vite manifest that
// builds the extension entry, and returns the application's base path.
func buPublic(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "public", "build")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"` + buExtEntry + `":{"file":"assets/asaka-extensions-abc123.js","src":"` + buExtEntry + `","isEntry":true,"css":["assets/asaka-extensions-def456.css"]}}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return base
}

// buApp serves an application whose own inertia.Middleware shares a prop and,
// when appVersion is set, has a version of its own.
func buApp(t *testing.T, base, appVersion string, build func(dialect asaka.Dialect) []*asaka.Panel, env ...map[string]string) *laraveltest.Client {
	t.Helper()
	_, dsn, dialect := mbDriver(t)
	opts := pkOptions(build(dialect)...)
	opts.Middleware = func(m *laravel.Middleware, _ *config.Config) {
		m.Global.Append(buCSP{})
		app := inertia.Middleware{Share: func(*web.Request) (inertia.Props, error) {
			return inertia.Props{"app_shared": "from-the-app"}, nil
		}}
		if appVersion != "" {
			app.Version = func(*web.Request) string { return appVersion }
		}
		m.Web.Append(app)
	}
	vars := pkEnv(dsn)
	vars["APP_BASE_PATH"] = base
	for _, more := range env {
		for k, v := range more {
			vars[k] = v
		}
	}
	return laraveltest.New(t, opts, laraveltest.RefreshDatabase, laraveltest.Env(vars))
}

func buPanel(prefix string, ui ...asaka.UIOption) func(asaka.Dialect) []*asaka.Panel {
	return pkOne(prefix, func(p *asaka.Panel) { p.WithBundledUI(ui...) })
}

func TestBundledUIPageLoadsAsakasOwnBundle(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin"))

	c.Get("/admin").AssertOK().
		AssertSee("/vendor/asaka/asaka.js?id=").
		AssertSee("/vendor/asaka/asaka.css?id=").
		AssertDontSee("/build/")
}

func TestBundledUIServesTheBundleFromVendorAsaka(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin"))

	c.Get("/vendor/asaka/asaka.js").AssertOK().AssertSee("window.Asaka")
	c.Get("/vendor/asaka/asaka.css").AssertOK()
}

// buVersion is the Inertia version that the panel answers with: a visit with
// another version gets a 409 that carries the current one.
func buVersion(t *testing.T, c *laraveltest.Client, path string) string {
	t.Helper()
	res := c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "nothing").WithoutRedirects().Get(path).AssertConflict()
	v := res.Header.Get("X-Inertia-Version")
	if v == "" {
		t.Fatal("the 409 has no X-Inertia-Version")
	}
	return v
}

func buVisit(c *laraveltest.Client, version string) *laraveltest.Client {
	return c.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", version).WithoutRedirects()
}

func TestBundledUIVersionIsTheAppsAndTheBundles(t *testing.T) {
	base := buPublic(t)
	hash, err := vite.New(filepath.Join(base, "public")).ManifestHash()
	if err != nil || hash == "" {
		t.Fatalf("manifest hash = %q, %v", hash, err)
	}
	defer asaka.SetUIBundleHashForTest("bundle-one")()

	// The app's version is its Vite manifest hash: the panel's starts with it.
	c := buApp(t, base, "", buPanel("/admin"))
	v1 := buVersion(t, c, "/admin/pk-items")
	if !strings.HasPrefix(v1, hash) || !strings.Contains(v1, "bundle-one") {
		t.Fatalf("version = %q, want the manifest hash %q and the bundle hash", v1, hash)
	}
	buVisit(c, v1).Get("/admin/pk-items").AssertOK()

	// A go get that brings another bundle changes it, so open pages reload.
	asaka.SetUIBundleHashForTest("bundle-two")
	v2 := buVersion(t, c, "/admin/pk-items")
	if v2 == v1 || !strings.Contains(v2, "bundle-two") {
		t.Fatalf("version after a new bundle = %q, was %q", v2, v1)
	}
	buVisit(c, v1).Get("/admin/pk-items").AssertConflict()
	buVisit(c, v2).Get("/admin/pk-items").AssertOK()
}

func TestBundledUIUsesTheVersionOfTheAppsMiddleware(t *testing.T) {
	app := inertia.Middleware{Version: func(*web.Request) string { return "release-7" }}
	c := buApp(t, buPublic(t), "release-7", buPanel("/admin", asaka.UIInertia(app)))

	v := buVersion(t, c, "/admin/pk-items")
	if !strings.HasPrefix(v, "release-7") || v == "release-7" {
		t.Fatalf("version = %q, want release-7 and the bundle hash", v)
	}
	buVisit(c, v).Get("/admin/pk-items").AssertOK()
}

func TestBundledUICopiesTheAppsInertiaMiddleware(t *testing.T) {
	app := inertia.Middleware{
		Share:          func(*web.Request) (inertia.Props, error) { return inertia.Props{"app_shared": "from-the-app"}, nil },
		EncryptHistory: true,
	}
	c := buApp(t, buPublic(t), "", buPanel("/admin", asaka.UIInertia(app)))

	buVisit(c, buVersion(t, c, "/admin/pk-items")).Get("/admin/pk-items").AssertOK().
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("app_shared", "from-the-app").Etc()
		}).
		AssertSee(`"encryptHistory":true`)
}

func TestBundledUIWithoutUIInertiaUsesTheDefaults(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin"))

	// The app's middleware does not run on the panel: its Share is not applied.
	res := buVisit(c, buVersion(t, c, "/admin/pk-items")).Get("/admin/pk-items").AssertOK()
	res.AssertDontSee("app_shared").AssertDontSee("encryptHistory")
}

func TestBundledUIErrorsRenderAsAsakasErrorPage(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin"))
	v := buVersion(t, c, "/admin/pk-items")

	buVisit(c, v).Get("/admin/pk-items/999999").AssertNotFound().
		AssertSee(`"component":"Admin/Error"`).
		AssertSee(`"status":404`)
	forbidden := buApp(t, buPublic(t), "", pkOne("/admin", func(p *asaka.Panel) {
		p.WithBundledUI()
		p.Guard = func(r *web.Request) *web.Response {
			if r.Header.Get("X-Inertia") != "" && r.URL.Path == "/admin/pk-items" {
				return web.Abort(http.StatusForbidden)
			}
			return nil
		}
	}))
	fv := buVersion(t, forbidden, "/admin")
	buVisit(forbidden, fv).Get("/admin/pk-items").AssertForbidden().
		AssertSee(`"component":"Admin/Error"`).
		AssertSee(`"status":403`)
}

func TestBundledUIDoesNotRenderOnTheServer(t *testing.T) {
	var hits atomic.Int32
	ssr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	defer ssr.Close()
	env := map[string]string{"INERTIA_SSR": "true", "INERTIA_SSR_URL": ssr.URL}

	// The control: a panel of the app's own UI asks the SSR server.
	buApp(t, buPublic(t), "", pkOne("/admin"), env).Get("/admin")
	if hits.Load() == 0 {
		t.Skip("this framework version did not ask the SSR server for the control page")
	}
	hits.Store(0)

	buApp(t, buPublic(t), "", buPanel("/admin"), env).Get("/admin").AssertOK()
	if n := hits.Load(); n != 0 {
		t.Fatalf("the bundled panel asked the SSR server %d times; its bundle is not server-rendered", n)
	}
}

func TestBundledUIScriptsAndStylesCarryTheNonce(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin", asaka.UIExtensions(buExtEntry)))

	res := c.Get("/admin").AssertOK()
	for _, tag := range []string{`/vendor/asaka/asaka.js`, `/vendor/asaka/asaka.css`, `__start()`} {
		i := strings.Index(res.Body, tag)
		if i < 0 {
			t.Fatalf("no %q in the page", tag)
		}
		open := strings.LastIndex(res.Body[:i], "<")
		end := strings.Index(res.Body[i:], ">")
		if !strings.Contains(res.Body[open:i+end], `nonce="`+buNonce+`"`) && !strings.Contains(res.Body[open:i+end+200], `nonce="`+buNonce+`"`) {
			t.Errorf("the tag of %q has no nonce: %s", tag, res.Body[open:i+end+1])
		}
	}
}

func TestPanelWithoutBundledUIIsUnchanged(t *testing.T) {
	c := buApp(t, buPublic(t), "release-7", pkOne("/admin"))

	c.Get("/vendor/asaka/asaka.js").AssertNotFound()
	visit := c.WithHeader("X-Inertia", "true").WithoutRedirects()
	// The app's own middleware serves the page: its version, its shared props.
	visit.WithHeader("X-Inertia-Version", "release-7").Get("/admin/pk-items").AssertOK().
		AssertInertiaMatches(func(props *webtest.JSON) {
			props.Equals("app_shared", "from-the-app").Etc()
		})
	visit.WithHeader("X-Inertia-Version", "another").Get("/admin/pk-items").AssertConflict()
}

func TestBundledUIExtensionEntryLoadsAfterTheBundle(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin", asaka.UIExtensions(buExtEntry)))

	c.Get("/admin").AssertOK().
		AssertSeeInOrder("/vendor/asaka/asaka.js", "/build/assets/asaka-extensions-abc123.js", "window.Asaka.__start()").
		AssertSee("/build/assets/asaka-extensions-def456.css")
}

func TestBundledUIWithoutExtensionsDoesNotLoadTheAppsAssets(t *testing.T) {
	c := buApp(t, buPublic(t), "", buPanel("/admin"))

	// With no extension the bundle starts by itself.
	c.Get("/admin").AssertOK().AssertDontSee("asaka-extensions").AssertDontSee("__start")
}

// buBuild starts an application that is never served, with the given debug flag.
func buBuild(t *testing.T, base string, debug bool, panel *asaka.Panel) error {
	t.Helper()
	opts := pkOptions(panel)
	opts.Env = config.NewEnv(nil)
	opts.Config = config.FromEnv(config.NewEnv(map[string]string{
		"APP_ENV":        "production",
		"APP_DEBUG":      map[bool]string{true: "true", false: "false"}[debug],
		"APP_KEY":        "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_BASE_PATH":  base,
		"SESSION_DRIVER": "memory",
		"FEATURE_STORE":  "memory",
	}))
	_, err := laravel.New(opts)
	return err
}

func TestBundledUIMissingExtensionEntryStopsTheStartupInProduction(t *testing.T) {
	// A manifest that exists but lacks the entry.
	entry := "resources/js/other.ts"
	panel := pkPanel(asaka.DialectSQLite, "/admin", func(p *asaka.Panel) { p.WithBundledUI(asaka.UIExtensions(entry)) })
	err := buBuild(t, buPublic(t), false, panel)
	if err == nil || !strings.Contains(err.Error(), entry) {
		t.Errorf("err = %v, want an error naming %q", err, entry)
	}
}

func TestBundledUINoBuildYetOnlyWarnsInProduction(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	panel := pkPanel(asaka.DialectSQLite, "/admin", func(p *asaka.Panel) { p.WithBundledUI(asaka.UIExtensions(buExtEntry)) })
	if err := buBuild(t, t.TempDir(), false, panel); err != nil {
		t.Fatalf("no manifest at all stopped the application: %v", err)
	}
	if out := logs.String(); !strings.Contains(out, "WARN") || !strings.Contains(out, buExtEntry) {
		t.Errorf("no warning about the missing build: %q", out)
	}
}

func TestBundledUIExtensionEntryIsFineWhenBuiltOrInDebug(t *testing.T) {
	panel := func() *asaka.Panel {
		return pkPanel(asaka.DialectSQLite, "/admin", func(p *asaka.Panel) { p.WithBundledUI(asaka.UIExtensions(buExtEntry)) })
	}
	if err := buBuild(t, buPublic(t), false, panel()); err != nil {
		t.Errorf("built entry in production: %v", err)
	}
	// The development server serves the entry, so there is no manifest to check.
	if err := buBuild(t, t.TempDir(), true, panel()); err != nil {
		t.Errorf("debug without a build: %v", err)
	}
}

func TestBundledUINeedsThePackage(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "WithBundledUI needs asaka.Package") {
			t.Fatalf("Mount panic = %v, want the message about asaka.Package", r)
		}
	}()
	pkPanel(asaka.DialectSQLite, "/admin", func(p *asaka.Panel) { p.WithBundledUI() }).Mount(nil)
}

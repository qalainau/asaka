package asaka

import (
	"cmp"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// uiDist is the UI bundle, built from asaka/stubs by `npm run build:asaka-ui`.
//
//go:embed ui/dist
var uiDist embed.FS

//go:embed ui/views
var uiViews embed.FS

// bundledUIRootView is the root view of the panels that serve their own UI.
const bundledUIRootView = "asaka::root"

// UIOption changes how a panel with WithBundledUI serves its screens.
type UIOption func(*bundledUI)

// bundledUI is what a panel with WithBundledUI runs on its routes.
type bundledUI struct {
	extensions string
	app        *inertia.Middleware
}

// UIExtensions names the application's own entry in its Vite build, such as
// "resources/js/asaka-extensions.ts". The page loads it after Asaka's bundle,
// so it can call window.Asaka.registerAsakaField and the like, and the bundle
// renders only when every extension script has run. Outside debug mode an entry
// that the build lacks stops the application at startup; with no build at all
// it only logs a warning.
func UIExtensions(entry string) UIOption {
	return func(u *bundledUI) { u.extensions = entry }
}

// UIInertia gives the panel the settings of the application's
// inertia.Middleware: Share, EncryptHistory, PreserveBigIntegers, AllErrors,
// RootID and the others. The panel does not run the application's own
// middleware (it has one root view, and the framework offers no way to read its
// state), so without UIInertia it has the defaults. RootView and ErrorPage are
// Asaka's own, and Version is the application's (its Version function, or the
// hash of its Vite manifest) followed by the hash of Asaka's bundle, so a
// go get that brings a new bundle makes open pages reload.
func UIInertia(m inertia.Middleware) UIOption {
	return func(u *bundledUI) { u.app = &m }
}

// WithBundledUI makes the panel serve its screens from the UI bundle that
// ships inside Asaka, at /vendor/asaka/, so the application needs no copy of
// the pages (asaka install) and no Node to run them. The panel's pages use
// Asaka's own root view and do not load the application's /build/ assets, other
// than the extension entry of UIExtensions. It needs asaka.Package, and it
// removes the application's inertia.Middleware from the panel's routes (one in
// the global middleware cannot be removed; the panel's then runs inside it).
func (p *Panel) WithBundledUI(opts ...UIOption) *Panel {
	ui := &bundledUI{}
	for _, opt := range opts {
		opt(ui)
	}
	p.bundledUI = ui
	return p
}

// panelInertia is the panel's inertia.Middleware in a type of its own:
// Router.Without(inertia.Middleware{}) removes middleware by type, and must
// remove the application's and not this one.
type panelInertia struct{ inertia.Middleware }

// uiBundleHash identifies the embedded bundle; a function so that a test can change it.
var uiBundleHash = sync.OnceValue(func() string {
	hash := sha256.New()
	for _, name := range []string{"ui/dist/asaka.js", "ui/dist/asaka.css"} {
		data, _ := uiDist.ReadFile(name)
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil))[:12]
})

// middleware returns what the panel's routes run, outermost first: the
// panel's own inertia.Middleware, then the one that prepares its root view.
func (u *bundledUI) middleware(p *Panel) []web.Middleware {
	var mw inertia.Middleware
	if u.app != nil {
		mw = *u.app
	}
	mw.RootView = bundledUIRootView
	mw.ErrorPage = "Admin/Error"
	appVersion := mw.Version
	mw.Version = func(r *web.Request) string {
		var base string
		if appVersion != nil {
			base = appVersion(r)
		} else {
			base, _ = vite.From(r).ManifestHash()
		}
		return base + "-" + uiBundleHash()
	}
	return []web.Middleware{panelInertia{mw}, bundledRoot{panel: p, extensions: u.extensions}}
}

// bundledRoot hands what the root view needs to the page, and keeps the page
// out of server-side rendering: the bundle is not the application's SSR build.
type bundledRoot struct {
	panel      *Panel
	extensions string
}

func (b bundledRoot) Handle(r *web.Request, next web.Next) *web.Response {
	inertia.WithoutSSR(r)
	inertia.ViewData(r, "lang", b.panel.defaultLocale())
	inertia.ViewData(r, "dir", b.panel.textDirection())
	if b.extensions != "" {
		inertia.ViewData(r, "extensions", b.extensions)
	}
	return next(r)
}

// register adds the bundle and its root view to the application.
func registerBundledUI(app *laravel.Registrar) error {
	dist, err := fs.Sub(uiDist, "ui/dist")
	if err != nil {
		return err
	}
	views, err := fs.Sub(uiViews, "ui/views")
	if err != nil {
		return err
	}
	app.Assets("asaka", dist)
	app.Views("asaka", views)
	return nil
}

// extensionsError reports an extension entry that the application's Vite build
// lacks. Debug mode is left alone, as the development server serves the entry,
// and so is an application with no build yet (the page then loads no extension,
// and the framework warns the same for its own assets).
func (p *Panel) extensionsError(cfg *config.Config) error {
	if p.bundledUI == nil || p.bundledUI.extensions == "" || cfg == nil || cfg.App.Debug {
		return nil
	}
	entry := p.bundledUI.extensions
	_, err := vite.New(cmp.Or(cfg.App.PublicPath(), "public")).Asset(entry)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, vite.ErrNoManifest):
		slog.Warn("asaka: the Vite build has no manifest yet, so the extension entry of the panel is not checked and not loaded: run npm run build", "panel", p.Prefix, "entry", entry, "error", err)
		return nil
	}
	return fmt.Errorf("asaka: panel %q: the extension entry %q (UIExtensions) is not in the Vite build: add it to the input of vite.config.ts and run `npm run build`: %w", p.Prefix, entry, err)
}

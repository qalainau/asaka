package asaka

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// PanelLink represents another mounted panel shown in a Multi-Panel switcher.
type PanelLink struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Prefix string `json:"prefix"`
	Color  string `json:"color,omitempty"`
}

// Panel holds registered admin resources, custom pages, widgets, clusters, auth, tenancy, and theme settings.
type Panel struct {
	savedViews         SavedViewsConfig
	collaboration      CollaborationConfig
	assistant          *AssistantConfig
	assistantLimitOnce sync.Once
	assistantLimitOK   bool
	api                *APIConfig
	mcp                *MCPConfig
	// tenantChoice caches the tenant that a request resolved (see currentTenantID).
	tenantChoice          sync.Map
	ID                    string
	Title                 string
	Prefix                string
	BrandLogo             string
	PrimaryColor          string // cyan (default), indigo, emerald, amber, rose, violet, slate
	Theme                 *ThemeConfig
	Tour                  *TourConfig
	RTL                   bool
	DefaultLocale         string
	AvailableLocales      []string
	ContentLocales        []string
	Translations          map[string]map[string]string
	LabelTranslations     map[string]map[string]string
	TopNavigation         bool
	CollapsibleNavGroups  bool
	Resources             []*Resource
	Pages                 []*Page
	Clusters              []Cluster
	Widgets               []Widget
	DashboardFilters      []Filter
	DashboardPollSec      int
	SiblingPanels         []PanelLink
	Guard                 func(*web.Request) *web.Response
	anonymous             bool
	queuedCSV             bool
	uploadsExempt         bool
	uploadDisk            string
	accounts              *accountRoutes
	logoutURL             string
	Auth                  *AuthConfig
	LoginLogs             *LoginLogConfig
	Tenancy               *TenantConfig
	TenantColumn          string
	TenantResolver        func(context.Context) (any, bool)
	NotificationRecipient func(*web.Request) string
	EnableActivityLog     bool
	recordHistory         bool
	ExposeQuerySQL        bool
	QueryTimeout          time.Duration
	// BulkLimit is the most rows one bulk delete or bulk action may take (0 means 10,000). A Resource's own BulkLimit wins.
	BulkLimit          int
	AsyncRunner        func(ctx context.Context, fn func(context.Context))
	RBAC               *RBACConfig
	Dialect            Dialect
	PDFRenderer        func(r *web.Request, res *Resource, records []map[string]any, single bool) ([]byte, error)
	PDFFontPath        string
	PDFFontBytes       []byte
	PDFFontBoldPath    string
	PDFFontBoldBytes   []byte
	ServerTiming       bool
	BackupEnabled      bool
	dbStatsFn          DBPoolStatsProvider
	changesOnce        sync.Once
	changesColumn      bool
	nullableColumns    sync.Map // table + "\x00" + column -> bool, for the cursor sort
	columnKinds        sync.Map // table + "\x00" + column -> columnKind, for the group aggregates
	jobs               *JobRunner
	systemPages        *SystemPages
	securityUpdates    *securityState
	bundledUI          *bundledUI
	Contract           *ContractConfig
	BusinessRules      []BusinessRule
	strictModelColumns bool

	broadcastNotifications bool
	externalNotifiers      []ExternalNotifier
	loginAttackAlerts      *loginAttackState
	impersonation          *ImpersonationConfig
	userDashboards         bool
	plugins                []Plugin
	pluginErrs             []error
}

const defaultQueryTimeout = 10 * time.Second

func New(title, prefix string) *Panel {
	return &Panel{
		ID:                   strings.Trim(strings.ReplaceAll(prefix, "/", "_"), "_"),
		Title:                title,
		Prefix:               prefix,
		PrimaryColor:         "cyan",
		CollapsibleNavGroups: true,
		QueryTimeout:         defaultQueryTimeout,
	}
}

func (p *Panel) findResource(slug string) *Resource {
	if p == nil || slug == "" {
		return nil
	}
	for _, res := range p.Resources {
		if res != nil && res.Slug == slug {
			return res
		}
	}
	return nil
}

func (p *Panel) idKey() string {
	if p.ID != "" {
		return p.ID
	}
	k := strings.Trim(strings.ReplaceAll(p.Prefix, "/", "_"), "_")
	if k == "" {
		return "admin"
	}
	return k
}

func (p *Panel) WithPrimaryColor(color string) *Panel {
	p.PrimaryColor = color
	return p
}

// WithTheme sets the default form-field spacing, padding, typography, and
// border radius tokens for the panel.
func (p *Panel) WithTheme(cfg ThemeConfig) *Panel {
	copyCfg := cfg
	p.Theme = &copyCfg
	return p
}

func (p *Panel) WithBrandLogo(logoURL string) *Panel {
	p.BrandLogo = logoURL
	return p
}

func (p *Panel) WithTopNavigation(enabled bool) *Panel {
	p.TopNavigation = enabled
	return p
}

// WithRTL sets the default text/layout direction of the panel to right-to-left (dir="rtl").
func (p *Panel) WithRTL(enabled bool) *Panel {
	p.RTL = enabled
	return p
}

// WithLocale sets the default UI locale for the panel (e.g. "en", "ja", "ar", "fr").
func (p *Panel) WithLocale(locale string) *Panel {
	p.DefaultLocale = strings.ToLower(strings.TrimSpace(locale))
	return p
}

// WithAvailableLocales restricts or orders the locales offered in the panel language switcher.
func (p *Panel) WithAvailableLocales(locales ...string) *Panel {
	p.AvailableLocales = nil
	for _, l := range locales {
		l = strings.ToLower(strings.TrimSpace(l))
		if l != "" {
			p.AvailableLocales = append(p.AvailableLocales, l)
		}
	}
	return p
}

// WithTranslations merges custom UI message overrides for the given locale.
func (p *Panel) WithTranslations(locale string, messages map[string]string) *Panel {
	locale = strings.ToLower(strings.TrimSpace(locale))
	if locale == "" || len(messages) == 0 {
		return p
	}
	if p.Translations == nil {
		p.Translations = make(map[string]map[string]string)
	}
	if p.Translations[locale] == nil {
		p.Translations[locale] = make(map[string]string, len(messages))
	}
	for k, v := range messages {
		p.Translations[locale][k] = v
	}
	return p
}

// WithLabelTranslations merges custom label translations (resource/column/field labels)
// for the given locale.
func (p *Panel) WithLabelTranslations(locale string, labels map[string]string) *Panel {
	locale = strings.ToLower(strings.TrimSpace(locale))
	if locale == "" || len(labels) == 0 {
		return p
	}
	if p.LabelTranslations == nil {
		p.LabelTranslations = make(map[string]map[string]string)
	}
	if p.LabelTranslations[locale] == nil {
		p.LabelTranslations[locale] = make(map[string]string, len(labels))
	}
	for k, v := range labels {
		p.LabelTranslations[locale][k] = v
	}
	return p
}

func (p *Panel) defaultLocale() string {
	if p.DefaultLocale != "" {
		return p.DefaultLocale
	}
	return "en"
}

func (p *Panel) availableLocales() []string {
	if len(p.AvailableLocales) > 0 {
		return p.AvailableLocales
	}
	seen := map[string]bool{"en": true, "ja": true}
	out := []string{"en", "ja"}
	if p.RTL || p.DefaultLocale == "ar" {
		seen["ar"] = true
		out = append(out, "ar")
	}
	if p.DefaultLocale != "" && !seen[p.DefaultLocale] {
		seen[p.DefaultLocale] = true
		out = append(out, p.DefaultLocale)
	}
	var custom []string
	for loc := range p.Translations {
		if !seen[loc] {
			seen[loc] = true
			custom = append(custom, loc)
		}
	}
	for loc := range p.LabelTranslations {
		if !seen[loc] {
			seen[loc] = true
			custom = append(custom, loc)
		}
	}
	sort.Strings(custom)
	return append(out, custom...)
}

func (p *Panel) textDirection() string {
	if p.RTL {
		return "rtl"
	}
	switch p.DefaultLocale {
	case "ar", "he", "fa", "ur":
		return "rtl"
	}
	return "ltr"
}

// Deprecated: use WithAccounts with the framework auth.Session middleware.
func (p *Panel) WithAuth(cfg AuthConfig) *Panel {
	p.accounts = nil
	cfg.Enabled = true
	p.Auth = &cfg
	return p
}

// WithAuthGuard sets the Guard middleware run before every panel route; a non-nil
// response short-circuits the request.
func (p *Panel) WithAuthGuard(fn func(*web.Request) *web.Response) *Panel {
	p.Guard = fn
	return p
}

// WithoutAuth lets Mount succeed with no Guard and no Auth. Every route (CRUD,
// import, bulk delete, uploads, backup) becomes public, so use it for demos and
// local development only.
func (p *Panel) WithoutAuth() *Panel {
	p.anonymous = true
	return p
}

func (p *Panel) WithTenancy(tenantCol string, cfg TenantConfig) *Panel {
	p.TenantColumn = tenantCol
	p.Tenancy = &cfg
	return p
}

// WithTenantScope scopes every query to column using the value returned by resolver.
// Use WithTenancy for the tenant switcher UI.
func (p *Panel) WithTenantScope(column string, resolver func(context.Context) (any, bool)) *Panel {
	p.TenantColumn = column
	p.TenantResolver = resolver
	return p
}

// WithQueuedCSV runs the asynchronous CSV import and export as queued jobs of
// the framework queue instead of goroutines of the web process, so a restart
// does not lose them, a worker runs them, and a failure lands in failed_jobs.
// It needs asaka.Package (Mount alone panics), a queue worker, and a storage
// disk that the web servers and the workers share: the uploaded CSV, the
// exports and the error-row CSVs are kept there.
func (p *Panel) WithQueuedCSV() *Panel {
	p.queuedCSV = true
	return p
}

// WithUploadDisk keeps the files that the panel's upload route receives on the
// named storage disk (asaka/uploads/<name>) instead of public/uploads/asaka.
// The URL that the upload returns, /uploads/asaka/<name>, does not change, so
// records made before and after the switch keep working. The route still runs
// behind the guard of the first panel: images and PDFs are then sent to a
// temporary URL of the disk, and every other type is streamed by the app with
// its attachment, sandbox and nosniff headers. A file that is not on the disk
// is looked for in the old local folder. All panels of an app share one disk.
func (p *Panel) WithUploadDisk(name string) *Panel {
	p.uploadDisk = strings.TrimSpace(name)
	return p
}

// WithPDFRenderer overrides the built-in PDF output for table reports (single=false)
// and single records (single=true).
func (p *Panel) WithPDFRenderer(fn func(r *web.Request, res *Resource, records []map[string]any, single bool) ([]byte, error)) *Panel {
	p.PDFRenderer = fn
	return p
}

// WithBroadcastNotifications includes broadcast rows and live notifications in
// account panels. By default WithAccounts and WithAuth show only the user's rows.
func (p *Panel) WithBroadcastNotifications() *Panel {
	p.broadcastNotifications = true
	return p
}

// WithNotificationRecipient sets how the notification center identifies the current recipient.
func (p *Panel) WithNotificationRecipient(fn func(*web.Request) string) *Panel {
	p.NotificationRecipient = fn
	return p
}

func (p *Panel) WithSiblingPanels(links ...PanelLink) *Panel {
	p.SiblingPanels = append(p.SiblingPanels, links...)
	return p
}

// WithQueryInspector enables live SQL query & execution time inspection in
// resource table responses (opt-in; disabled by default for production safety).
func (p *Panel) WithQueryInspector(enabled bool) *Panel {
	p.ExposeQuerySQL = enabled
	return p
}

// WithBulkLimit sets the most rows that one bulk delete or bulk action may
// take, whether the rows are picked or chosen with "select all matching".
// More than n is refused with 422. The default is 10,000; Resource.BulkLimit
// overrides it for one Resource.
func (p *Panel) WithBulkLimit(n int) *Panel {
	p.BulkLimit = n
	return p
}

func (p *Panel) WithQueryTimeout(d time.Duration) *Panel {
	p.QueryTimeout = d
	return p
}

func (p *Panel) WithRBAC(cfg RBACConfig) *Panel {
	cfg.Enabled = true
	if strings.TrimSpace(cfg.SuperAdminRole) == "" {
		cfg.SuperAdminRole = defaultSuperAdminRole
	}
	p.RBAC = &cfg
	for _, res := range p.Resources {
		applyRBACPolicy(p, p.RBAC, res)
		p.protectSuperAdminRole(res)
	}
	if cfg.RegisterRolesResource {
		hasRoles := false
		for _, res := range p.Resources {
			if res.Slug == "roles" {
				hasRoles = true
				break
			}
		}
		if !hasRoles {
			res := BuildRolesResource()
			p.Register(res)
		}
	}
	return p
}

// WithLoginLogs enables authentication audit logging into asaka_login_logs.
// Set RegisterResource: true to also mount the read-only Login Logs resource in the panel.
func (p *Panel) WithLoginLogs(cfg LoginLogConfig) *Panel {
	cfg.Enabled = true
	p.LoginLogs = &cfg
	if cfg.RegisterResource {
		hasLoginLogs := false
		for _, res := range p.Resources {
			if res.Slug == "login-logs" {
				hasLoginLogs = true
				break
			}
		}
		if !hasLoginLogs {
			res := BuildLoginLogsResource()
			customCanView := cfg.CanView
			res.Policy.CanView = func(r *web.Request) bool {
				if customCanView != nil && !customCanView(r) {
					return false
				}
				_ = p.ensureLoginLogsTable(r)
				return true
			}
			p.Register(res)
		}
	}
	return p
}

func (p *Panel) WithDialect(d Dialect) *Panel {
	p.Dialect = d.Normalized()
	return p
}

// WithPDFFont configures an embedded TrueType font (TTF) byte slice for UTF-8
// multilingual (e.g. Japanese/CJK) PDF exports.
func (p *Panel) WithPDFFont(ttfBytes []byte) *Panel {
	p.PDFFontBytes = ttfBytes
	return p
}

// WithPDFFontFile configures a filesystem path to a TrueType font (.ttf) file
// for UTF-8 multilingual (e.g. Japanese/CJK) PDF exports.
func (p *Panel) WithPDFFontFile(path string) *Panel {
	p.PDFFontPath = path
	return p
}

func (p *Panel) queryCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	d := p.QueryTimeout
	if d <= 0 {
		d = defaultQueryTimeout
	}
	return context.WithTimeout(ctx, d)
}

func (p *Panel) Register(resources ...*Resource) *Panel {
	for _, res := range resources {
		res.checkResumeActions()
		if res.Model != nil {
			res.checkModelBinding()
		}
		if res.PerPage <= 0 {
			res.PerPage = 12
		}
		if res.DefaultSort == "" {
			res.DefaultSort = "id"
		}
		if res.DefaultDir == "" {
			res.DefaultDir = "desc"
		}
		if p.RBAC != nil && p.RBAC.Enabled {
			applyRBACPolicy(p, p.RBAC, res)
			p.protectSuperAdminRole(res)
		}
		p.Resources = append(p.Resources, res)
	}
	return p
}

func (p *Panel) RegisterPages(pages ...*Page) *Panel {
	p.Pages = append(p.Pages, pages...)
	return p
}

func (p *Panel) RegisterClusters(clusters ...Cluster) *Panel {
	p.Clusters = append(p.Clusters, clusters...)
	return p
}

func (p *Panel) RegisterWidgets(widgets ...Widget) *Panel {
	p.Widgets = append(p.Widgets, widgets...)
	return p
}

func (p *Panel) withGuard(next func(*web.Request) *web.Response) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		r = p.localized(r)
		if p.accounts != nil {
			if res := p.accounts.guard(r, true); res != nil {
				return res
			}
		}
		if p.Auth != nil && p.Auth.Enabled {
			if p.CurrentUser(r) == nil {
				return web.Redirect(p.Prefix + "/login")
			}
		}
		if p.Guard != nil {
			if resp := p.Guard(r); resp != nil {
				return resp
			}
		}
		if p.Tenancy != nil && p.Tenancy.ListTenants != nil && r.Method == http.MethodGet && r.URL.Path != p.Prefix+"/tenant" && r.URL.Path != p.Prefix+"/profile" {
			c := p.requestTenants(r)
			if c.listErr != nil {
				return web.Fail(c.listErr)
			}
			if len(c.list) == 0 {
				return web.Redirect(p.Prefix + "/tenant")
			}
		}
		started := time.Now()
		resp := next(r)
		if p.ServerTiming && resp != nil {
			ms := float64(time.Since(started).Microseconds()) / 1000.0
			resp = resp.WithHeader("Server-Timing", fmt.Sprintf("asaka;dur=%.2f", ms))
		}
		return resp
	}
}

// WithGuard wraps a handler with the panel's configured Guard/Auth middleware.
func (p *Panel) WithGuard(next func(*web.Request) *web.Response) func(*web.Request) *web.Response {
	return p.withGuard(next)
}

// accessControlError reports a panel that has no Guard, no enabled Auth and no
// WithoutAuth, which Mount refuses to serve.
func (p *Panel) accessControlError() error {
	if p.loginAttackAlerts != nil && (len(p.externalNotifiers) == 0 || p.accounts == nil) {
		return fmt.Errorf("asaka: WithLoginAttackAlerts requires WithAccounts and external notifiers")
	}
	if p.accounts == nil && p.Guard == nil && !(p.Auth != nil && p.Auth.Enabled) && !p.anonymous {
		return fmt.Errorf("asaka: panel %q has no access control; call WithAuthGuard(...) or WithAuth(...), or WithoutAuth() to mount it publicly on purpose", p.Prefix)
	}
	return nil
}

// Mount wires dashboard, auth, notifications, tenancy, global search, custom pages,
// and full CRUD + action + relation + reactivity routes for every resource.
// It panics if the panel has no Guard, no enabled Auth and WithoutAuth was not called,
// and if the panel uses WithQueuedCSV, which needs asaka.Package to register its jobs.
func (p *Panel) Mount(route *routing.Router) {
	if len(p.pluginErrs) > 0 {
		panic(p.pluginErrs[0].Error())
	}
	if err := p.chartWidgetError(); err != nil {
		panic(err.Error())
	}
	if err := p.queuedActionError(); err != nil {
		panic(err.Error())
	}
	if p.hasQueuedActions() {
		panic("asaka: WithQueue needs asaka.Package to register the action job")
	}
	if err := p.assistantError(); err != nil {
		panic(err.Error())
	}
	if err := p.mcpError(); err != nil {
		panic(err.Error())
	}
	if p.api != nil {
		panic("asaka: WithAPI needs asaka.Package to register routes in the API group")
	}
	if p.queuedCSV {
		panic("asaka: WithQueuedCSV needs asaka.Package: list asaka.Package(panel) in laravel.Options.Packages so that the queued import and export jobs are registered")
	}
	if p.bundledUI != nil {
		panic("asaka: WithBundledUI needs asaka.Package: list asaka.Package(panel) in laravel.Options.Packages so that Asaka's UI bundle is served at /vendor/asaka/")
	}
	p.mount(route)
}

func (p *Panel) mount(route *routing.Router) {
	if err := p.accessControlError(); err != nil {
		panic(err.Error())
	}
	if errs := p.relationResourceErrors(); len(errs) > 0 {
		panic(errs[0].Error())
	}
	p.warnRelationGaps()
	p.checkModelTenants()
	for _, errs := range [][]error{p.sectionErrors(), p.replicateErrors(), p.userRolesErrors()} {
		if len(errs) > 0 {
			panic(errs[0].Error())
		}
	}
	p.checkModelPolicies()
	p.checkModelSearch()
	if err := p.systemPagesError(); err != nil {
		panic(err.Error())
	}
	if p.accounts != nil {
		p.accounts.mount(route)
	}
	// Built-in Auth routes (unauthenticated login/register)
	if p.Auth != nil && p.Auth.Enabled {
		route.Get(p.Prefix+"/login", func(r *web.Request) *web.Response { return p.handleLoginPage(p.localized(r)) })
		route.Post(p.Prefix+"/login", func(r *web.Request) *web.Response { return p.handleLoginSubmit(p.localized(r)) })
		route.Post(p.Prefix+"/logout", func(r *web.Request) *web.Response { return p.handleLogout(p.localized(r)) })
		if p.Auth.EnableRegistration {
			route.Get(p.Prefix+"/register", func(r *web.Request) *web.Response { return p.handleRegisterPage(p.localized(r)) })
			route.Post(p.Prefix+"/register", func(r *web.Request) *web.Response { return p.handleRegisterSubmit(p.localized(r)) })
		}
		if p.Auth.EnableProfile {
			route.Get(p.Prefix+"/profile", p.withGuard(func(r *web.Request) *web.Response { return p.handleProfilePage(r) }))
			route.Put(p.Prefix+"/profile", p.withGuard(func(r *web.Request) *web.Response { return p.handleProfileUpdate(r) }))
		}
	}

	if p.assistant != nil {
		route.Post(p.Prefix+"/assistant", p.withGuard(p.handleAssistant))
		route.Post(p.Prefix+"/assistant/confirm", p.withGuard(p.handleAssistantConfirm))
		route.Post(p.Prefix+"/assistant/page", p.withGuard(p.handleAssistantPage))
		route.Post(p.Prefix+"/assistant/widget", p.withGuard(p.handleAssistantWidget))
	}
	route.Get(p.Prefix+"/action-runs/{id}", p.withGuard(p.handleActionRunGet))
	route.Post(p.Prefix+"/action-runs/{id}/cancel", p.withGuard(p.handleActionRunCancel))
	// Core Panel routes
	route.Get(p.Prefix, p.withGuard(func(r *web.Request) *web.Response { return p.handleDashboard(r) }))
	route.Get(p.Prefix+"/search", p.withGuard(func(r *web.Request) *web.Response { return p.handleGlobalSearch(r) }))
	// The framework refuses a form with uploads over 16 MiB before the handler runs.
	if !p.uploadsExempt {
		route.Post(p.Prefix+"/upload", p.withGuard(func(r *web.Request) *web.Response { return p.handleUpload(r) })).
			Limits(web.Limits{Uploads: int64(hardCapMaxUploadKB)*1024 + 1<<20})
	}
	route.Get(p.Prefix+"/uploads/{filename}", p.withGuard(func(r *web.Request) *web.Response { return p.handleServeUpload(r) }))

	// Database Notifications routes
	route.Get(p.Prefix+"/notifications", p.withGuard(func(r *web.Request) *web.Response { return p.handleNotificationsIndex(r) }))
	route.Get(p.Prefix+"/notifications/stream", p.withGuard(func(r *web.Request) *web.Response { return p.handleNotificationsStream(r) }))
	route.Post(p.Prefix+"/notifications/read-all", p.withGuard(func(r *web.Request) *web.Response { return p.handleNotificationsMarkAllRead(r) }))
	route.Post(p.Prefix+"/notifications/{id}/read", p.withGuard(func(r *web.Request) *web.Response { return p.handleNotificationMarkRead(r) }))
	route.Delete(p.Prefix+"/notifications/{id}", p.withGuard(func(r *web.Request) *web.Response { return p.handleNotificationDelete(r) }))
	route.Get(p.Prefix+"/exports/{filename}", p.withGuard(func(r *web.Request) *web.Response { return p.handleServeExport(r) }))

	// Go-native observability, in-process jobs, and streaming backup routes
	route.Get(p.Prefix+"/health", p.withGuard(func(r *web.Request) *web.Response { return p.handleHealth(r) }))
	route.Get(p.Prefix+"/metrics", p.withGuard(func(r *web.Request) *web.Response { return p.handleMetrics(r) }))
	route.Get(p.Prefix+"/jobs", p.withGuard(func(r *web.Request) *web.Response { return p.handleJobsIndex(r) }))
	route.Get(p.Prefix+"/jobs/{id}/stream", p.withGuard(func(r *web.Request) *web.Response { return p.handleJobStream(r) }))
	route.Post(p.Prefix+"/jobs/{id}/cancel", p.withGuard(func(r *web.Request) *web.Response { return p.handleJobCancel(r) }))
	route.Get(p.Prefix+"/backup.sql.gz", p.withGuard(func(r *web.Request) *web.Response { return p.handleStreamingBackup(r) }))
	route.Get(p.Prefix+"/permissions-matrix", p.withGuard(func(r *web.Request) *web.Response { return p.handlePermissionMatrix(r) }))
	route.Post(p.Prefix+"/impersonate", p.withGuard(func(r *web.Request) *web.Response { return p.handleImpersonateStart(r) }))
	route.Post(p.Prefix+"/impersonate/stop", p.withGuard(func(r *web.Request) *web.Response { return p.handleImpersonateStop(r) }))
	route.Get(p.Prefix+"/manual.md", p.withGuard(func(r *web.Request) *web.Response { return p.handleManualMarkdown(r) }))
	route.Get(p.Prefix+"/_tags/{pool}", p.withGuard(p.handleSharedTagSuggestions))
	route.Post(p.Prefix+"/_media/upload", p.withGuard(p.handleMediaUpload)).
		Limits(web.Limits{Uploads: int64(hardCapMaxUploadKB)*1024 + 1<<20})
	route.Get(p.Prefix+"/_media/{id}", p.withGuard(p.handleServeMedia))
	if p.userDashboards {
		route.Get(p.Prefix+"/dashboards", p.withGuard(p.handleUserDashboardsIndex))
		route.Post(p.Prefix+"/dashboards", p.withGuard(p.handleUserDashboardsStore))
		route.Put(p.Prefix+"/dashboards/{id}", p.withGuard(p.handleUserDashboardsUpdate))
		route.Delete(p.Prefix+"/dashboards/{id}", p.withGuard(p.handleUserDashboardsDestroy))
		route.Get(p.Prefix+"/dashboards/{id}/data", p.withGuard(p.handleUserDashboardsData))
	}

	// External partner magic-link routes (HMAC-signed token auth, no panel session required)
	route.Get(p.Prefix+"/magic/{token}", func(r *web.Request) *web.Response { return p.handleMagicLinkView(r) })
	route.Get(p.Prefix+"/magic/{token}/pdf", func(r *web.Request) *web.Response { return p.handleMagicLinkPDF(r) })
	route.Post(p.Prefix+"/magic/{token}/action", func(r *web.Request) *web.Response { return p.handleMagicLinkAction(r) })

	// Multi-Tenancy switcher routes
	if p.Tenancy != nil {
		route.Get(p.Prefix+"/tenant", p.withGuard(p.handleTenantPage))
		route.Post(p.Prefix+"/tenant/switch", p.withGuard(func(r *web.Request) *web.Response { return p.handleTenantSwitch(r) }))
		route.Post(p.Prefix+"/tenant/create", p.withGuard(func(r *web.Request) *web.Response { return p.handleTenantCreate(r) }))
	}

	// Custom Pages routes
	for _, page := range p.Pages {
		page := page
		base := fmt.Sprintf("%s/pages/%s", p.Prefix, page.Slug)
		route.Get(base, p.withGuard(func(r *web.Request) *web.Response { return p.handleCustomPage(r, page) }))
		route.Post(base, p.withGuard(func(r *web.Request) *web.Response { return p.handleCustomPageSubmit(r, page) }))
		route.Post(base+"/actions/{action}", p.withGuard(func(r *web.Request) *web.Response { return p.handleCustomPageAction(r, page) }))
	}

	p.mountSystemPages(route)
	p.mountSecurityUpdates(route)
	p.mountContract(route)
	p.mountCollaboration(route)

	// Resource routes
	for _, res := range p.Resources {
		res := res
		// A handler gets the Resource as the user of the request may see it (VisibleFor, EditableFor).
		forRes := func(handle func(*web.Request, *Resource) *web.Response) func(*web.Request) *web.Response {
			return func(r *web.Request) *web.Response {
				// A panel that cannot tell the tenant shows nothing and writes nothing.
				if r.Method != http.MethodGet && p.tenantUnknown(r, res) {
					return web.Abort(http.StatusForbidden)
				}
				return handle(r, p.requestResource(r, res))
			}
		}
		forHistory := func(handle func(*web.Request, *Resource) *web.Response) func(*web.Request) *web.Response {
			return func(r *web.Request) *web.Response {
				if !p.hasRecordHistory(r, res) {
					return web.Abort(http.StatusNotFound)
				}
				return forRes(handle)(r)
			}
		}
		base := fmt.Sprintf("%s/%s", p.Prefix, res.Slug)
		route.Get(base, p.withGuard(forRes(p.handleIndex)))
		route.Post(base+"/views/ai", p.withGuard(forRes(p.handleAISavedView)))
		if p.savedViews.Enabled {
			route.Get(base+"/views", p.withGuard(forRes(p.handleSavedViews)))
			route.Post(base+"/views", p.withGuard(forRes(p.handleSavedViews)))
			route.Put(base+"/views/{id}", p.withGuard(forRes(p.handleSavedViews)))
			route.Delete(base+"/views/{id}", p.withGuard(forRes(p.handleSavedViews)))
		}
		route.Get(base+"/create", p.withGuard(forRes(p.handleCreatePage)))
		route.Get(base+"/export.csv", p.withGuard(forRes(p.handleExportCSV)))
		route.Get(base+"/export.pdf", p.withGuard(forRes(p.handleExportPDF)))
		route.Post(base+"/export-async", p.withGuard(forRes(p.handleAsyncExportCSV)))
		route.Post(base+"/import.csv", p.withGuard(forRes(p.handleImportCSV)))
		route.Post(base+"/import-async", p.withGuard(forRes(p.handleAsyncImportCSV)))
		route.Post(base+"/actions/{action}", p.withGuard(forRes(p.handleAction)))
		route.Post(base+"/bulk-delete", p.withGuard(forRes(p.handleBulkDelete)))
		route.Post(base+"/reorder", p.withGuard(forRes(p.handleReorder)))
		route.Post(base+"/live", p.withGuard(forRes(p.handleLiveFormUpdate)))
		route.Get(base+"/_api/options/{field}", p.withGuard(forRes(p.handleFieldOptions)))
		route.Post(base+"/_api/options/{field}/create", p.withGuard(forRes(p.handleCreateOption)))
		route.Post(base+"/_api/restore/{id}", p.withGuard(forRes(p.handleRestore)))
		route.Delete(base+"/_api/force-delete/{id}", p.withGuard(forRes(p.handleForceDelete)))
		route.Post(base, p.withGuard(forRes(p.handleStore))).Precognitive()
		route.Get(base+"/{id}", p.withGuard(forRes(p.handleViewPage)))
		if res.Approval != nil {
			route.Get(base+"/{id}/approval", p.withGuard(forRes(p.handleApprovalShow)))
			route.Post(base+"/{id}/approval/{op}", p.withGuard(forRes(p.handleApprovalAction)))
		}
		route.Get(base+"/{id}/history", p.withGuard(forHistory(p.handleRecordHistory)))
		route.Post(base+"/{id}/history/{entry}/restore", p.withGuard(forHistory(p.handleHistoryRestore)))
		route.Get(base+"/{id}/pdf", p.withGuard(forRes(p.handleRecordPDF)))
		route.Get(base+"/{id}/edit", p.withGuard(forRes(p.handleEditPage)))
		route.Put(base+"/{id}", p.withGuard(forRes(p.handleUpdate))).Precognitive()
		route.Patch(base+"/{id}/inline", p.withGuard(forRes(p.handleInlineUpdate)))
		route.Get(base+"/{id}/related/{relSlug}", p.withGuard(forRes(p.handleRelatedList)))
		route.Get(base+"/{id}/related/{relSlug}/attachable", p.withGuard(forRes(p.handleRelatedAttachableOptions)))
		route.Post(base+"/{id}/related/{relSlug}", p.withGuard(forRes(p.handleRelatedCreate)))
		route.Post(base+"/{id}/related/{relSlug}/attach", p.withGuard(forRes(p.handleRelatedAttach)))
		route.Put(base+"/{id}/related/{relSlug}/{childId}", p.withGuard(forRes(p.handleRelatedUpdate)))
		route.Delete(base+"/{id}/related/{relSlug}/detach/{childId}", p.withGuard(forRes(p.handleRelatedDetach)))
		route.Delete(base+"/{id}/related/{relSlug}/{childId}", p.withGuard(forRes(p.handleRelatedDestroy)))
		route.Delete(base+"/{id}", p.withGuard(forRes(p.handleDestroy)))
	}
	route.Get(p.Prefix+"/business-doctor", p.withGuard(p.handleBusinessDoctor))
	route.Post(p.Prefix+"/business-doctor/run", p.withGuard(p.handleBusinessDoctor))
	p.mountPlugins(route)
}

// PanelMeta returns the Inertia `panel` prop that AdminLayout expects, for
// custom handlers (such as the Pro views) that render outside the CRUD handlers.
func (p *Panel) PanelMeta(r *web.Request) map[string]any {
	return p.panelMeta(r)
}

func (p *Panel) panelMeta(r *web.Request) map[string]any {
	color := p.PrimaryColor
	if color == "" {
		color = "cyan"
	}
	meta := map[string]any{
		"id":                     p.idKey(),
		"title":                  p.Title,
		"prefix":                 p.Prefix,
		"primary_color":          color,
		"dir":                    p.textDirection(),
		"locale":                 p.defaultLocale(),
		"available_locales":      p.availableLocales(),
		"brand_logo":             p.BrandLogo,
		"top_navigation":         p.TopNavigation,
		"collapsible_nav_groups": p.CollapsibleNavGroups,
		"auth_enabled":           p.accounts != nil || (p.Auth != nil && p.Auth.Enabled),
		"logout_url":             p.logoutEndpoint(),
		"profile_enabled":        p.accounts != nil || (p.Auth != nil && p.Auth.Enabled && p.Auth.EnableProfile),
		"clusters":               p.Clusters,
		"sibling_panels":         p.SiblingPanels,
		"server_timing":          p.ServerTiming,
	}
	if p.Theme != nil {
		if themeMeta := p.Theme.metaMap(); len(themeMeta) > 0 {
			meta["theme"] = themeMeta
		}
	}
	if len(p.Translations) > 0 {
		meta["translations"] = p.Translations
	}
	if len(p.ContentLocales) > 0 {
		meta["content_locales"] = p.ContentLocales
	}
	if p.userDashboards {
		meta["user_dashboards"] = true
	}
	if len(p.LabelTranslations) > 0 {
		meta["label_translations"] = p.LabelTranslations
	}
	if cm := p.collaborationMeta(r); cm != nil {
		meta["collaboration"] = cm
	}
	if p.accounts != nil {
		if u := p.accounts.user(r); u != nil {
			meta["user"] = u
		}
	}
	if u := p.CurrentUser(r); u != nil {
		meta["user"] = u
	}
	if !p.hasNotificationAccounts() || meta["user"] != nil || (r != nil && auth.ID(r) != "") {
		meta["goroutines"] = runtime.NumGoroutine()
		meta["backup_enabled"] = p.BackupEnabled
	}
	if p.Tenancy != nil && ((p.accounts == nil && !(p.Auth != nil && p.Auth.Enabled)) || meta["user"] != nil) {
		label := p.Tenancy.Label
		if label == "" {
			label = "Workspace"
		}
		var tenants []TenantOption
		if c := p.requestTenants(r); c.listErr == nil {
			tenants = c.list
		}
		currentID, _ := p.currentTenantID(r)
		meta["tenancy"] = map[string]any{
			"label":      label,
			"current_id": currentID,
			"tenants":    tenants,
			"can_create": p.canCreateTenant(r),
		}
	}
	if tourMeta := p.tourMeta(r, meta["tenancy"] != nil); tourMeta != nil {
		meta["tour"] = tourMeta
	}
	if v := p.securityProps(r); v != nil {
		meta["security_updates"] = v
	}
	return meta
}

// PageProps returns the props every panel page shares (`panel`, `nav`, `flash`,
// `notifications` and, with WithAssistant, `asaka.assistant`), for an
// application's own Inertia page rendered inside AdminLayout. Add the page's
// own props as new top-level keys (do not change the nested values: some are
// the panel's own state, and `asaka` is set when the assistant is on);
// without them the assistant launcher, notifications and flash messages are
// missing on that page. Call it only inside panel.WithGuard: the props include
// navigation counts and the tenant list, which the guard keeps from visitors
// the panel would refuse.
func (p *Panel) PageProps(r *web.Request) map[string]any {
	return p.sharedPageProps(r)
}

func (p *Panel) sharedPageProps(r *web.Request) map[string]any {
	var flash any
	if r != nil && r.Session() != nil {
		flash = r.Session().Get("flash")
	}
	props := map[string]any{
		"panel":         p.panelMeta(r),
		"nav":           p.navigation(r),
		"flash":         flash,
		"notifications": p.popSessionNotifications(r),
	}
	if p.assistant != nil {
		props["asaka"] = map[string]any{"assistant": p.assistantProps(r)}
	}
	return props
}

// allTenants is the type of AllTenants.
type allTenants struct{}

// AllTenants is what a tenant resolver (WithTenantScope) returns, as
// (asaka.AllTenants, true), to say that the user may read every tenant: the
// panel does not scope that request. A resolver that returns false, or a
// panel that cannot tell the tenant, reads no rows and refuses writes.
var AllTenants any = allTenants{}

type tenantMode int

const (
	tenantOff tenantMode = iota
	tenantOn
	// tenantUnresolved is a panel that scopes by tenant but cannot tell which:
	// it fails closed, with no rows and no writes.
	tenantUnresolved
)

// tenantState is the tenant column name and resolved value, and how the
// request stands: scoped, not scoped, or scoped by a tenant that is not known.
func (p *Panel) tenantState(ctx context.Context, res *Resource) (string, any, tenantMode) {
	if p.TenantColumn == "" {
		return "", nil, tenantOff
	}
	if res != nil && res.SkipTenant {
		return "", nil, tenantOff
	}
	// A queued job has no request: its tenant is in the context (only Asaka sets it).
	if t, ok := ctx.Value(queuedTenantKey{}).(queuedTenant); ok && t.column == p.TenantColumn {
		if t.all {
			return "", nil, tenantOff
		}
		return t.column, t.value, tenantOn
	}
	if p.TenantResolver != nil {
		if val, ok := p.TenantResolver(ctx); ok {
			if _, all := val.(allTenants); all {
				return "", nil, tenantOff
			}
			return p.TenantColumn, val, tenantOn
		}
	}
	if req, ok := ctx.(*web.Request); ok && p.Tenancy != nil {
		if tid, ok := p.currentTenantID(req); ok {
			return p.TenantColumn, tid, tenantOn
		}
	}
	return "", nil, tenantUnresolved
}

// tenantScope returns the tenant column name, resolved value, and true
// when multi-tenant scoping applies to the given resource and context.
func (p *Panel) tenantScope(ctx context.Context, res *Resource) (string, any, bool) {
	col, val, mode := p.tenantState(ctx, res)
	return col, val, mode == tenantOn
}

// tenantUnknown reports whether the panel scopes res by tenant and cannot tell which.
func (p *Panel) tenantUnknown(ctx context.Context, res *Resource) bool {
	_, _, mode := p.tenantState(ctx, res)
	return mode == tenantUnresolved
}

// appendTenantWhere appends a tenant equality predicate to whereParts/args and returns the updated argIdx.
func (p *Panel) appendTenantWhere(
	ctx context.Context,
	res *Resource,
	tableAlias string,
	whereParts []string,
	args []any,
	argIdx int,
) ([]string, []any, int) {
	col, val, mode := p.tenantState(ctx, res)
	if mode == tenantUnresolved {
		return append(whereParts, "1 = 0"), args, argIdx
	}
	if mode == tenantOff {
		return whereParts, args, argIdx
	}
	if tableAlias != "" {
		whereParts = append(whereParts, fmt.Sprintf(`%s.%s = $%d`, tableAlias, quoteIdent(col), argIdx))
	} else {
		whereParts = append(whereParts, fmt.Sprintf(`%s = $%d`, quoteIdent(col), argIdx))
	}
	args = append(args, val)
	return whereParts, args, argIdx + 1
}

// Navigation returns the sidebar/topbar navigation items (resources + custom pages) with live counts/badges.
func (p *Panel) Navigation(ctx context.Context) []NavItem {
	return p.navigation(ctx)
}

func (p *Panel) navigation(ctx context.Context) []NavItem {
	items := make([]NavItem, 0, len(p.Resources)+len(p.Pages))
	conn := db.From(ctx)
	counts := make([]int64, len(p.Resources))
	// A Resource the user may not view is not in the menu, and its rows are not counted.
	viewable := make([]bool, len(p.Resources))
	anyViewable := false
	req, _ := ctx.(*web.Request)
	for i, res := range p.Resources {
		viewable[i] = req == nil || res.Policy.AllowsView(req)
		anyViewable = anyViewable || viewable[i]
	}
	if conn != nil && anyViewable {
		subqueries := make([]string, 0, len(p.Resources))
		args := make([]any, 0, len(p.Resources))
		argIdx := 1
		for i, res := range p.Resources {
			if !viewable[i] {
				continue
			}
			whereParts := []string{"1=1"}
			if res.SoftDeletes {
				whereParts = append(whereParts, `"deleted_at" IS NULL`)
			}
			whereParts, args, argIdx = p.appendReadWhere(ctx, res, "", whereParts, args, argIdx)
			subqueries = append(subqueries, fmt.Sprintf(
				`SELECT %d AS idx, COUNT(*) AS cnt FROM %s WHERE %s`,
				i, quoteIdent(res.Table), strings.Join(whereParts, " AND "),
			))
		}
		q := fmt.Sprintf(`SELECT idx, cnt FROM (%s) AS nav_counts`, strings.Join(subqueries, " UNION ALL "))
		q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
		qctx, cancel := p.queryCtx(ctx)
		defer cancel()
		if rows, err := conn.QueryContext(qctx, q, args...); err == nil {
			for rows.Next() {
				var idx int
				var cnt int64
				if err := rows.Scan(&idx, &cnt); err == nil && idx >= 0 && idx < len(counts) {
					counts[idx] = cnt
				}
			}
			_ = rows.Close()
		}
	}
	for i, res := range p.Resources {
		if !viewable[i] {
			continue
		}
		var badge, badgeColor string
		if res.NavigationBadge != nil {
			badge, badgeColor = res.NavigationBadge(ctx)
		}
		items = append(items, NavItem{
			Slug:       res.Slug,
			Label:      res.Label,
			Icon:       res.Icon,
			Group:      res.Group,
			Count:      counts[i],
			Badge:      badge,
			BadgeColor: badgeColor,
			Sort:       res.NavigationSort,
			Cluster:    res.Cluster,
			Kind:       "resource",
		})
	}
	for _, page := range p.Pages {
		if req != nil && page.CanAccess != nil && !page.CanAccess(req) {
			continue
		}
		items = append(items, NavItem{
			Slug:    page.Slug,
			Label:   page.Title,
			Icon:    page.Icon,
			Group:   page.Group,
			Sort:    page.NavigationSort,
			Cluster: page.Cluster,
			Kind:    "page",
		})
	}
	items = append(items, p.systemNav(ctx)...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Sort != items[j].Sort {
			return items[i].Sort < items[j].Sort
		}
		return false
	})
	return items
}

// pinTenantColumn makes the INSERT of a scoped panel write the tenant it
// resolved, whatever the user submitted for the tenant column: the column is
// set when it is there and added when it is not. A panel with no resolved tenant
// (none, or AllTenants) leaves the columns as they are.
func (p *Panel) pinTenantColumn(ctx context.Context, res *Resource, cols, placeholders []string, vals []any) ([]string, []string, []any) {
	tCol, tVal, ok := p.tenantScope(ctx, res)
	if !ok {
		return cols, placeholders, vals
	}
	return pinColumn(quoteIdent(tCol), tVal, cols, placeholders, vals)
}

func pinColumn(quoted string, val any, cols, placeholders []string, vals []any) ([]string, []string, []any) {
	for i, c := range cols {
		if c == quoted {
			vals[i] = val
			return cols, placeholders, vals
		}
	}
	vals = append(vals, val)
	return append(cols, quoted), append(placeholders, fmt.Sprintf("$%d", len(vals))), vals
}

// withoutTenantColumn drops the tenant column from the columns of an UPDATE of
// a scoped panel: the user does not move a row to another tenant. A field that
// a hidden rule hides is dropped the same way.
func (p *Panel) withoutTenantColumn(ctx context.Context, res *Resource, cols []string, vals []any) ([]string, []any) {
	tCol, _, ok := p.tenantScope(ctx, res)
	if !ok {
		return cols, vals
	}
	quoted := quoteIdent(tCol)
	outCols, outVals := make([]string, 0, len(cols)), make([]any, 0, len(vals))
	for i, c := range cols {
		if c != quoted {
			outCols, outVals = append(outCols, c), append(outVals, vals[i])
		}
	}
	return outCols, outVals
}

func (p *Panel) logoutEndpoint() string {
	if p.accounts != nil || (p.Auth != nil && p.Auth.Enabled) {
		return p.Prefix + "/logout"
	}
	return p.logoutURL
}

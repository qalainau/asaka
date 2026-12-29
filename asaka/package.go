package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"
)

// Package installs Asaka's panels in a Laravel application. List it in
// laravel.Options.Packages:
//
//	Packages: []laravel.Package{asaka.Package(admin.NewPanel())},
//
// It mounts every panel, adds the migrations of Asaka's tables (notifications,
// roles, the activity log) and the asaka:doctor command. Register returns an
// error, and the application does not start, for a panel with no access
// control, a prefix that two panels share, or a Model the panel cannot serve.
// A panel with WithBundledUI also gets Asaka's own UI bundle, served at
// /vendor/asaka/. Panel.Mount still works for an application that mounts its
// panels itself.
func Package(panels ...*Panel) laravel.Package {
	return &asakaPackage{panels: slices.Clone(panels)}
}

type asakaPackage struct {
	panels []*Panel
}

// Register checks the panels first, then adds their routes, Asaka's migrations
// and the doctor command. It changes nothing in the panels, so it gives the
// same result however often it is called.
func (a *asakaPackage) Register(app *laravel.Registrar) error {
	if err := errors.Join(a.validate(), a.uploadDiskError(app.Config()), a.extensionsError(app.Config())); err != nil {
		return err
	}
	for _, p := range a.panels {
		if err := p.assistantError(app.Config()); err != nil {
			return err
		}
		if err := p.mcpError(app.Config()); err != nil {
			return err
		}
	}
	queued, bundled := false, false
	deferPanels := false
	for _, p := range a.panels {
		deferPanels = deferPanels || p.accounts != nil
	}
	for _, p := range a.panels {
		if p.api != nil {
			app.API(func(route *routing.Router, _ *config.Config) { p.mountAPI(route) })
		}
		var webRoutes *routing.Router
		app.Web(func(route *routing.Router, _ *config.Config) {
			if p.bundledUI != nil {
				// The application's inertia.Middleware has the one root view of the application.
				route = route.Without(inertia.Middleware{}).Middleware(p.bundledUI.middleware(p)...)
			}
			if deferPanels {
				webRoutes = route
			} else {
				p.mount(route)
			}
		})
		if deferPanels {
			app.Bare(func(_ *routing.Router, _ *config.Config) { p.mount(webRoutes) })
		}
		queued = queued || (p != nil && p.queuedCSV)
		bundled = bundled || (p != nil && p.bundledUI != nil)
	}
	if bundled {
		if err := registerBundledUI(app); err != nil {
			return err
		}
	}
	// Runs outlive configuration changes: workers must still recognize a run
	// after its panel, resource, or last queued action was removed.
	app.Services(a)
	app.Jobs(RunAction{})
	app.Schedule(func(_ context.Context, s *schedule.Schedule) {
		s.Call("asaka-action-runs-cleanup", func(ctx context.Context) error { return cleanupActionRuns(ctx, time.Now()) }).EveryFiveMinutes()
	})
	if queued {
		// The queued CSV jobs find their panel and Resource through the package.
		app.Jobs(ImportCSV{}, ExportCSV{})
		app.Schedule(func(_ context.Context, s *schedule.Schedule) {
			s.Call("asaka-csv-cleanup", func(ctx context.Context) error {
				return cleanupQueuedCSV(ctx, time.Now().Add(-queuedCSVKeepFor))
			}).Daily()
		})
	}
	app.NotificationChannels(bellChannel)
	app.Migrations(packageMigrations()...)
	app.Commands(&doctorCommand{panels: a.panels}, &skillCommand{}, &manualCommand{panels: a.panels})
	return nil
}

// validate returns every reason that the panels cannot be served, the ones that
// Mount and Register panic for on the older path.
func (a *asakaPackage) validate() error {
	if len(a.panels) == 0 {
		return errors.New("asaka: Package has no panel; pass the panels to serve, as in asaka.Package(admin.NewPanel())")
	}
	var errs []error
	prefixes := map[string]bool{}
	public := ""
	accountsPanel := ""
	first := a.panels[0]
	if first == nil {
		first = &Panel{}
	}
	for i, p := range a.panels {
		if p == nil {
			errs = append(errs, fmt.Errorf("asaka: panel %d passed to Package is nil", i+1))
			continue
		}
		if err := p.chartWidgetError(); err != nil {
			errs = append(errs, err)
		}
		errs = append(errs, p.definitionErrors()...)
		if err := p.queuedActionError(); err != nil {
			errs = append(errs, err)
		}
		if err := p.apiError(); err != nil {
			errs = append(errs, err)
		}
		p.uploadsExempt = false
		if p.accounts != nil {
			if accountsPanel != "" {
				errs = append(errs, fmt.Errorf("asaka: only one WithAccounts panel is supported: %q and %q share password reset and verification route names", accountsPanel, p.Prefix))
			}
			accountsPanel = p.Prefix
		}
		if prefixes[p.Prefix] {
			errs = append(errs, fmt.Errorf("asaka: two panels share the prefix %q; give each panel a Prefix of its own", p.Prefix))
		}
		prefixes[p.Prefix] = true
		if err := p.accessControlError(); err != nil {
			errs = append(errs, err)
		} else if p.accounts == nil && p.Guard == nil && !(p.Auth != nil && p.Auth.Enabled) {
			if public == "" {
				public = p.Prefix
			}
		} else if public != "" && !p.usesUploads() {
			p.uploadsExempt = true
		} else if public != "" && p.usesUploads() {
			errs = append(errs, fmt.Errorf("asaka: panel %q is public (WithoutAuth) and listed before the guarded panel %q: list guarded panels first: the shared uploads route uses the first panel's guard", public, p.Prefix))
			public = ""
		}
		for _, res := range p.Resources {
			if res == nil {
				continue
			}
			if err := res.resumeActionError(); err != nil {
				errs = append(errs, err)
			}
			if res.Model == nil {
				continue
			}
			if res.Table == "" {
				errs = append(errs, fmt.Errorf("asaka: resource %q: it has a Model but no Table, because it did not go through Panel.Register; add it with Register, which fills Table from the Model", res.Slug))
			}
			if err := res.modelBindingError(); err != nil {
				errs = append(errs, err)
			}
		}
		errs = append(errs, p.pluginErrs...)
		errs = append(errs, p.modelColumnsError()...)
		errs = append(errs, p.modelTenantErrors()...)
		errs = append(errs, p.dissociateErrors()...)
		errs = append(errs, p.sectionErrors()...)
		errs = append(errs, p.replicateErrors()...)
		errs = append(errs, p.relationResourceErrors()...)
		errs = append(errs, p.modelPolicyErrors()...)
		errs = append(errs, p.userRolesErrors()...)
		errs = append(errs, p.modelSearchErrors()...)
		if err := p.systemPagesError(); err != nil {
			errs = append(errs, err)
		}
		if p.usesUploads() && p.uploadDisk != "" && p.uploadDisk != first.uploadDisk {
			errs = append(errs, fmt.Errorf("asaka: panel %q has WithUploadDisk(%q) but the first panel %q has %q: the uploads route is shared and the first panel serves it, so give both the same disk", p.Prefix, p.uploadDisk, first.Prefix, first.uploadDisk))
		}
	}
	return errors.Join(errs...)
}

// uploadDiskError reports a WithUploadDisk name that the application's
// filesystem config does not have. cfg is nil when the registrar has none.
func (a *asakaPackage) uploadDiskError(cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	var errs []error
	for _, p := range a.panels {
		if p == nil || p.uploadDisk == "" {
			continue
		}
		if _, err := uploadDiskPolicy(cfg, p.uploadDisk); err != nil {
			errs = append(errs, fmt.Errorf("panel %q: %w", p.Prefix, err))
		}
	}
	return errors.Join(errs...)
}

// extensionsError reports the panels whose UIExtensions entry is not in the
// application's Vite build.
func (a *asakaPackage) extensionsError(cfg *config.Config) error {
	var errs []error
	for _, p := range a.panels {
		if p != nil {
			errs = append(errs, p.extensionsError(cfg))
		}
	}
	return errors.Join(errs...)
}

// packageMigrations are the asaka_* tables, and only those: activity_logs is
// the application's own table (DoctorNotes says when it lacks the changes
// column). Each migration is safe to run on a database where Asaka's runtime
// already made the table.
func packageMigrations() []db.Migration {
	return []db.Migration{
		{Name: "2026_12_06_000001_create_asaka_notifications_table", Run: execDDL(notificationsDDL)},
		{Name: "2026_12_06_000002_create_asaka_roles_tables", Run: execDDL(rbacDDL)},
		{Name: "2026_12_07_000001_create_asaka_action_runs_table", Run: execDDL(actionRunsDDL)},
		{Name: "2026_12_11_000001_create_asaka_saved_views_table", Run: execDDL(savedViewsDDL)},
		{Name: "2026_12_13_000001_create_asaka_comments_table", Run: execDDL(commentsDDL)},
		{Name: "2026_12_13_000002_add_panel_to_asaka_notifications", Run: func(ctx context.Context) error {
			return migrateNotificationsPanelColumn(ctx, db.From(ctx))
		}},
		{Name: "2026_12_15_000001_create_asaka_sequences_table", Run: execDDL(sequencesDDL)},
		{Name: "2026_12_15_000002_create_asaka_settings_table", Run: execDDL(settingsDDL)},
		{Name: "2026_12_16_000001_create_asaka_login_logs_table", Run: execDDL(loginLogsDDL)},
		{Name: "2026_12_16_000002_create_asaka_two_factor_table", Run: execDDL(twoFactorDDL)},
		{Name: "2026_12_17_000001_add_fingerprint_to_asaka_action_runs", Run: func(ctx context.Context) error { return migrateActionFingerprint(ctx, db.From(ctx)) }},
		{Name: "2026_12_30_000001_create_asaka_shared_tags_tables", Run: execDDL(sharedTagsDDL)},
		{Name: "2026_12_30_000002_create_asaka_media_table", Run: execDDL(mediaDDL)},
		{Name: "2026_12_30_000003_create_asaka_user_dashboards_table", Run: execDDL(userDashboardsDDL)},
	}
}

func execDDL(ddl func(Dialect) []string) func(context.Context) error {
	return func(ctx context.Context) error {
		conn := db.From(ctx)
		for _, stmt := range ddl(dialectOf(conn)) {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}
}

// doctorCommand is asaka:doctor: the schema check and the notes of Panel.Doctor
// and Panel.DoctorNotes for every panel of the package.
type doctorCommand struct {
	panels []*Panel
	asJSON bool
}

func (*doctorCommand) Name() string { return "asaka:doctor" }
func (*doctorCommand) Description() string {
	return "Validate Asaka admin resources against the database schema"
}

func (d *doctorCommand) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&d.asJSON, "json", false, "Output schema issues and notes as JSON")
}

type doctorPanelJSON struct {
	Prefix string        `json:"prefix"`
	Issues []DoctorIssue `json:"issues"`
	Notes  []string      `json:"notes,omitempty"`
}

type doctorReportJSON struct {
	OK         bool              `json:"ok"`
	ErrorCount int               `json:"error_count"`
	Panels     []doctorPanelJSON `json:"panels"`
}

func (d *doctorCommand) Run(ctx context.Context, c *console.Console) error {
	errCount := 0
	var jsonPanels []doctorPanelJSON
	for i, p := range d.panels {
		issues, err := p.Doctor(ctx)
		if err != nil {
			return err
		}
		notes := p.DoctorNotes(ctx)
		for _, issue := range issues {
			if strings.EqualFold(issue.Severity, "error") {
				errCount++
			}
		}
		if d.asJSON {
			if issues == nil {
				issues = []DoctorIssue{}
			}
			jsonPanels = append(jsonPanels, doctorPanelJSON{
				Prefix: p.Prefix,
				Issues: issues,
				Notes:  notes,
			})
			continue
		}
		if len(d.panels) > 1 {
			if i > 0 {
				c.Line("")
			}
			c.Line("Panel " + p.Prefix)
		}
		c.Line(FormatDoctorReportForDialect(issues, p.effectiveDialect(ctx)))
		for _, note := range notes {
			c.Line("- [NOTE] " + note)
		}
	}
	if d.asJSON {
		out, err := json.MarshalIndent(doctorReportJSON{
			OK:         errCount == 0,
			ErrorCount: errCount,
			Panels:     jsonPanels,
		}, "", "  ")
		if err != nil {
			return err
		}
		c.Line(string(out))
	}
	if errCount > 0 {
		return fmt.Errorf("asaka:doctor found %d schema error(s)", errCount)
	}
	return nil
}

// manualCommand is asaka:manual: generates a Markdown operations manual from
// every registered panel and writes it to stdout or --out=<path>.
type manualCommand struct {
	panels  []*Panel
	outPath string
}

func (*manualCommand) Name() string { return "asaka:manual" }
func (*manualCommand) Description() string {
	return "Generate a Markdown operations manual from registered Asaka panels"
}
func (m *manualCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&m.outPath, "out", "", "Write the generated manual to a file instead of stdout")
}

func (m *manualCommand) Run(ctx context.Context, c *console.Console) error {
	var parts []string
	for _, p := range m.panels {
		if p != nil {
			parts = append(parts, p.GenerateManualMarkdown())
		}
	}
	md := strings.Join(parts, "\n---\n\n")
	outPath := strings.TrimSpace(m.outPath)
	if outPath != "" {
		if dir := filepath.Dir(outPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(outPath, []byte(md), 0o644); err != nil {
			return err
		}
		c.Info("Wrote operations manual to " + outPath)
		return nil
	}
	c.Line(md)
	return nil
}

// Custom fields and page components may upload too. Inspect nested forms.
func (p *Panel) usesUploads() bool {
	var fields func([]Field) bool
	fields = func(fs []Field) bool {
		for _, f := range fs {
			if f.Type == "file_upload" || f.Type == "custom" || fields(f.SubFields) {
				return true
			}
			for _, block := range f.Blocks {
				if fields(block.Fields) {
					return true
				}
			}
			var nested []Field
			collectSchemaFields(f.CreateOptionForm, &nested)
			if fields(nested) {
				return true
			}
		}
		return false
	}
	actions := func(as []Action) bool {
		for _, action := range as {
			var fs []Field
			collectSchemaFields(action.Form, &fs)
			if fields(fs) {
				return true
			}
		}
		return false
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		if fields(res.EffectiveFields()) || actions(res.HeaderActions) || actions(res.RowActions) || actions(res.BulkActions) {
			return true
		}
		for _, rel := range res.Relations {
			if fields(rel.EffectiveFields()) || fields(rel.PivotFields) {
				return true
			}
		}
	}
	for _, page := range p.Pages {
		if page == nil {
			continue
		}
		var fs []Field
		collectSchemaFields(page.FormSchema, &fs)
		if page.Component != "" || fields(fs) || actions(page.HeaderActions) {
			return true
		}
	}

	return false
}

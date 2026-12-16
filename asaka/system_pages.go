package asaka

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/feature"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"go.laravel.com/workflow"
)

// SystemPages adds read-and-act screens for what the framework keeps about
// workflows, failed queue jobs and feature flags. Asaka stores nothing of its
// own for them: it reads the framework's workflow store, the failed jobs table
// and the feature definitions.
//
// The abilities that Authorize receives, and that an RBAC panel also needs as a
// permission (resource "system.workflows", ability "cancel", and so on):
//
//	system.workflows.view   system.workflows.cancel   system.workflows.retry
//	system.jobs.view        system.jobs.retry         system.jobs.forget
//	system.jobs.payload     (the data of a failed job on its detail page)
//	system.features.view    system.features.update
//
// On an RBAC panel a "*" resource in a role grants none of them (a role that
// is allowed "*" for the panel's resources is not allowed to cancel runs or
// retry jobs); only the named resource, such as "system.workflows", does. The
// super admin role passes, as everywhere else.
//
// A panel with a tenant column shows every tenant's runs, failed jobs and
// features on these screens, so Register and Mount refuse it unless
// AcrossTenants is true. The one exception is a panel that shows only Workflows
// with a TenantAttribute: the runs are then limited to those whose attribute of
// that name is the current tenant, and another tenant's run is not found.
type SystemPages struct {
	Workflows  bool
	FailedJobs bool
	Features   bool
	// Authorize is required. It decides, for each ability, whether the user may
	// do it; every ability is refused when it returns false.
	Authorize func(r *web.Request, ability string) bool
	// AcrossTenants accepts that the screens show every tenant's data.
	AcrossTenants bool
	// TenantAttribute is the workflow attribute that holds the tenant. Only the
	// Workflows screen can use it, and it is not applied when AcrossTenants is
	// true: every run is then shown.
	TenantAttribute string
	// FeatureStore is the store the application keeps its feature values in
	// (the one FEATURE_STORE names). With it the Features screen reads the stored
	// values without deciding any; without it the screen shows no values.
	FeatureStore feature.Store
}

// WithSystemPages adds the Workflows, Failed jobs and Feature flags screens
// under {prefix}/system. It is not part of any panel by default.
func (p *Panel) WithSystemPages(s SystemPages) *Panel {
	p.systemPages = &s
	for _, c := range p.Clusters {
		if c.Slug == systemCluster {
			return p
		}
	}
	p.Clusters = append(p.Clusters, Cluster{Slug: systemCluster, Label: "System", Group: "System"})
	return p
}

const (
	systemCluster = "system"
	systemLimit   = 100  // rows of a list
	systemBytes   = 2048 // bytes of a payload, an output or an error on a detail page
	systemCell    = 200  // characters of an error in a list
)

const (
	abilityWorkflowsView   = "system.workflows.view"
	abilityWorkflowsCancel = "system.workflows.cancel"
	abilityWorkflowsRetry  = "system.workflows.retry"
	abilityJobsView        = "system.jobs.view"
	abilityJobsRetry       = "system.jobs.retry"
	abilityJobsForget      = "system.jobs.forget"
	abilityJobsPayload     = "system.jobs.payload"
	abilityFeaturesView    = "system.features.view"
	abilityFeaturesUpdate  = "system.features.update"
)

// systemPagesError reports a SystemPages that Register and Mount refuse.
func (p *Panel) systemPagesError() error {
	if p.securityUpdates != nil && p.securityUpdates.config.Authorize == nil {
		return fmt.Errorf("asaka: panel %q: SecurityUpdates needs Authorize", p.Prefix)
	}
	s := p.systemPages
	if s == nil {
		return nil
	}
	if s.Authorize == nil {
		return fmt.Errorf("asaka: panel %q: SystemPages needs Authorize, which says who may use the workflow, failed job and feature screens", p.Prefix)
	}
	if p.TenantColumn != "" && !s.AcrossTenants {
		onlyWorkflows := s.Workflows && !s.FailedJobs && !s.Features
		if !onlyWorkflows || s.TenantAttribute == "" {
			return fmt.Errorf("asaka: panel %q scopes by tenant column %q, but its SystemPages show every tenant's data; set AcrossTenants to accept that, or show only Workflows with a TenantAttribute", p.Prefix, p.TenantColumn)
		}
	}
	return nil
}

// systemAllowed is Authorize and, on an RBAC panel, the RBAC permission of the
// same name: both must say yes.
func (p *Panel) systemAllowed(r *web.Request, ability string) bool {
	s := p.systemPages
	if s == nil || s.Authorize == nil || !s.Authorize(r, ability) {
		return false
	}
	if p.RBAC != nil && p.RBAC.Enabled {
		dot := strings.LastIndex(ability, ".")
		slug, action := ability[:dot], ability[dot+1:]
		return systemRBAC(p, r, slug, action)
	}
	return true
}

// systemRBAC is checkRBACPermission without the "*" resource: only a role that
// names the system resource, or the super admin role, grants it.
func systemRBAC(p *Panel, r *web.Request, slug, action string) bool {
	userID := resolveRBACUserID(p, p.RBAC, r)
	if userID == "" {
		return false
	}
	qctx, cancel := p.queryCtx(r)
	defer cancel()
	roleNames, permMaps, err := loadUserRBACRoles(qctx, db.From(r), userID)
	if err != nil {
		return false
	}
	for i, perms := range permMaps {
		perms = maps.Clone(perms)
		delete(perms, "*")
		permMaps[i] = perms
	}
	return evaluateRBACPermissions(roleNames, permMaps, p.RBAC.superAdminRole(), slug, action)
}

// systemCan remembers the answers of one request, so a list that asks for the
// same ability on every row asks once.
func (p *Panel) systemCan(r *web.Request) func(ability string) bool {
	known := map[string]bool{}
	return func(ability string) bool {
		if v, ok := known[ability]; ok {
			return v
		}
		v := p.systemAllowed(r, ability)
		known[ability] = v
		return v
	}
}

func (p *Panel) systemRoute(ability string, h func(r *web.Request) *web.Response) func(*web.Request) *web.Response {
	return p.withGuard(func(r *web.Request) *web.Response {
		if !p.systemAllowed(r, ability) {
			return systemError(http.StatusForbidden, p.tr(r).T("sysNotAllowed"))
		}
		return h(r)
	})
}

func (p *Panel) mountSystemPages(route *routing.Router) {
	s := p.systemPages
	if s == nil {
		return
	}
	base := p.Prefix + "/system"
	if s.Workflows {
		route.Get(base+"/workflows", p.systemRoute(abilityWorkflowsView, p.systemWorkflowsIndex))
		route.Get(base+"/workflows/{id}", p.systemRoute(abilityWorkflowsView, p.systemWorkflowShow))
		route.Post(base+"/workflows/{id}/cancel", p.systemRoute(abilityWorkflowsCancel, p.systemWorkflowCancel))
		route.Post(base+"/workflows/{id}/retry", p.systemRoute(abilityWorkflowsRetry, p.systemWorkflowRetry))
	}
	if s.FailedJobs {
		route.Get(base+"/jobs", p.systemRoute(abilityJobsView, p.systemJobsIndex))
		route.Get(base+"/jobs/{id}", p.systemRoute(abilityJobsView, p.systemJobShow))
		route.Post(base+"/jobs/{id}/retry", p.systemRoute(abilityJobsRetry, p.systemJobRetry))
		route.Post(base+"/jobs/{id}/forget", p.systemRoute(abilityJobsForget, p.systemJobForget))
	}
	if s.Features {
		route.Get(base+"/features", p.systemRoute(abilityFeaturesView, p.systemFeaturesIndex))
		route.Post(base+"/features", p.systemRoute(abilityFeaturesUpdate, p.systemFeatureUpdate))
	}
}

// systemNav lists the screens that the request's user may open.
func (p *Panel) systemNav(ctx any) []NavItem {
	s := p.systemPages
	if s == nil {
		return nil
	}
	r, ok := ctx.(*web.Request)
	if !ok {
		return nil // without a request nobody is known to be allowed
	}
	visible := func(ability string) bool { return p.systemAllowed(r, ability) }
	var items []NavItem
	add := func(on bool, ability, slug, label, icon string, sort int) {
		if on && visible(ability) {
			items = append(items, NavItem{Slug: "system/" + slug, Label: label, Icon: icon, Group: "System", Sort: 900 + sort, Cluster: systemCluster, Kind: "system"})
		}
	}
	add(s.Workflows, abilityWorkflowsView, "workflows", "Workflows", "activity", 0)
	add(s.FailedJobs, abilityJobsView, "jobs", "Failed jobs", "package", 1)
	add(s.Features, abilityFeaturesView, "features", "Feature flags", "sliders", 2)
	return items
}

// --- responses ---------------------------------------------------------------

type systemAction struct {
	Name     string         `json:"name"`
	Label    string         `json:"label"`
	Tone     string         `json:"tone,omitempty"`
	Confirm  string         `json:"confirm,omitempty"`
	Endpoint string         `json:"endpoint"`
	Body     map[string]any `json:"body,omitempty"`
	// Prompt asks for the value of Body["value"] before it posts.
	Prompt string `json:"prompt,omitempty"`
}

type systemColumn struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type systemRow struct {
	ID      string            `json:"id"`
	Href    string            `json:"href,omitempty"`
	Cells   map[string]string `json:"cells"`
	Actions []systemAction    `json:"actions"`
}

type systemField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type systemFilter struct {
	Name    string         `json:"name"`
	Label   string         `json:"label"`
	Current string         `json:"current"`
	Options []systemOption `json:"options"`
}

type systemOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// systemView is the one prop of Admin/SystemPage: a table, or a detail page
// (kind "detail") with fields, text blocks, actions and an optional table.
type systemView struct {
	Slug        string         `json:"slug"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	Kind        string         `json:"kind"`
	Back        string         `json:"back,omitempty"`
	Notice      string         `json:"notice,omitempty"`
	Filters     []systemFilter `json:"filters"`
	Columns     []systemColumn `json:"columns"`
	Rows        []systemRow    `json:"rows"`
	Fields      []systemField  `json:"fields"`
	Blocks      []systemField  `json:"blocks"`
	Actions     []systemAction `json:"actions"`
}

func (p *Panel) renderSystem(r *web.Request, activeSlug string, v systemView) *web.Response {
	if v.Filters == nil {
		v.Filters = []systemFilter{}
	}
	if v.Columns == nil {
		v.Columns = []systemColumn{}
	}
	if v.Rows == nil {
		v.Rows = []systemRow{}
	}
	if v.Fields == nil {
		v.Fields = []systemField{}
	}
	if v.Blocks == nil {
		v.Blocks = []systemField{}
	}
	if v.Actions == nil {
		v.Actions = []systemAction{}
	}
	for i := range v.Rows {
		if v.Rows[i].Actions == nil {
			v.Rows[i].Actions = []systemAction{}
		}
	}
	props := p.sharedPageProps(r)
	props["system"] = v
	props["active_slug"] = activeSlug
	return inertia.Render("Admin/SystemPage", inertia.Props(props))
}

func systemError(status int, message string) *web.Response {
	return web.JSON(map[string]any{"error": message}).WithStatus(status)
}

// systemDone logs the action and answers the button that posted it.
// The activity log keeps the English text; the screen gets the language on screen.
func (p *Panel) systemDone(r *web.Request, ability, key string, kv ...any) *web.Response {
	p.RecordActivity(r, "system", nil, "system:"+ability, translator{}.T(key, kv...))
	message := p.tr(r).T(key, kv...)
	Notify(message).Success().Send(r)
	if r.Session() != nil {
		r.Session().Flash("flash", message)
	}
	return web.JSON(map[string]any{"message": message})
}

func systemTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// systemClip cuts s to at most max characters.
func systemClip(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

// systemClipBytes cuts s to at most max bytes, on a character boundary.
func systemClipBytes(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// --- workflows -----------------------------------------------------------------

var runIDShape = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

var systemStatuses = []workflow.Status{workflow.Pending, workflow.Running, workflow.Waiting, workflow.Completed, workflow.Failed, workflow.Cancelled}

// systemTenantAttributes is the attribute filter of the current tenant, or nil
// when the screen is not limited. It answers false when the panel is limited by
// tenant and no tenant is known.
func (p *Panel) systemTenantAttributes(r *web.Request) (map[string]string, bool) {
	attr := p.systemPages.TenantAttribute
	if attr == "" || p.TenantColumn == "" || p.systemPages.AcrossTenants {
		return nil, true
	}
	_, val, ok := p.tenantScope(r, nil)
	if !ok {
		return nil, false
	}
	return map[string]string{attr: fmt.Sprint(val)}, true
}

func (p *Panel) systemWorkflowsIndex(r *web.Request) *web.Response {
	attrs, ok := p.systemTenantAttributes(r)
	if !ok {
		return systemError(http.StatusForbidden, p.tr(r).T("sysNoTenant"))
	}
	status := workflow.Status(r.URL.Query().Get("status"))
	if !validStatus(status) {
		status = ""
	}
	runs, err := workflow.From(r).Store().List(r, workflow.Filter{Status: status, Attributes: attrs, Limit: systemLimit})
	if err != nil {
		return web.Fail(err)
	}
	can := p.systemCan(r)
	base := p.Prefix + "/system/workflows"
	rows := make([]systemRow, 0, len(runs))
	for _, run := range runs {
		rows = append(rows, systemRow{
			ID:   string(run.ID),
			Href: base + "/" + string(run.ID),
			Cells: map[string]string{
				"workflow": run.Workflow,
				"status":   string(run.Status),
				"created":  systemTime(run.CreatedAt),
				"finished": systemTime(run.FinishedAt),
				"error":    systemClip(run.Error, systemCell),
			},
			Actions: p.workflowActions(base, string(run.ID), run.Status, can),
		})
	}
	opts := []systemOption{{Value: "", Label: "All"}}
	for _, s := range systemStatuses {
		opts = append(opts, systemOption{Value: string(s), Label: strings.ToUpper(string(s[:1])) + string(s[1:])})
	}
	return p.renderSystem(r, "system/workflows", systemView{
		Slug: "workflows", Title: "Workflows", Kind: "list",
		Description: "The newest 100 runs of the workflows.",
		Filters:     []systemFilter{{Name: "status", Label: "Status", Current: string(status), Options: opts}},
		Columns: []systemColumn{
			{"workflow", "Workflow"}, {"status", "Status"}, {"created", "Started"}, {"finished", "Finished"}, {"error", "Error"},
		},
		Rows: rows,
	})
}

func validStatus(s workflow.Status) bool {
	for _, v := range systemStatuses {
		if v == s {
			return true
		}
	}
	return false
}

func (p *Panel) workflowActions(base, id string, status workflow.Status, can func(string) bool) []systemAction {
	var acts []systemAction
	if !status.Ended() && can(abilityWorkflowsCancel) {
		acts = append(acts, systemAction{Name: "cancel", Label: "Cancel", Tone: "rose", Confirm: "Cancel this run?", Endpoint: base + "/" + id + "/cancel"})
	}
	if status == workflow.Failed && can(abilityWorkflowsRetry) {
		acts = append(acts, systemAction{Name: "retry", Label: "Retry", Tone: "sky", Confirm: "Retry this run from the step that failed?", Endpoint: base + "/" + id + "/retry"})
	}
	return acts
}

// systemRun finds the run of the URL. A run of another tenant is not found.
func (p *Panel) systemRun(r *web.Request) (workflow.RunInfo, *web.Response) {
	attrs, ok := p.systemTenantAttributes(r)
	if !ok {
		return workflow.RunInfo{}, systemError(http.StatusForbidden, p.tr(r).T("sysNoTenant"))
	}
	raw := r.PathValue("id")
	if !runIDShape.MatchString(raw) {
		return workflow.RunInfo{}, web.Abort(http.StatusNotFound)
	}
	info, found, err := workflow.Find(r, workflow.RunID(raw))
	if err != nil {
		return workflow.RunInfo{}, web.Fail(err)
	}
	if !found {
		return workflow.RunInfo{}, web.Abort(http.StatusNotFound)
	}
	for name, want := range attrs {
		if info.Attributes[name] != want {
			return workflow.RunInfo{}, web.Abort(http.StatusNotFound)
		}
	}
	return info, nil
}

func (p *Panel) systemWorkflowShow(r *web.Request) *web.Response {
	info, resp := p.systemRun(r)
	if resp != nil {
		return resp
	}
	base := p.Prefix + "/system/workflows"
	v := systemView{
		Slug: "workflows", Title: "Workflow run", Kind: "detail", Back: base,
		Fields: []systemField{
			{"ID", string(info.ID)}, {"Workflow", info.Workflow}, {"Status", string(info.Status)},
			{"Started", systemTime(info.CreatedAt)}, {"Finished", systemTime(info.FinishedAt)}, {"Wakes at", systemTime(info.WakeAt)},
		},
		Actions: p.workflowActions(base, string(info.ID), info.Status, p.systemCan(r)),
		Columns: []systemColumn{{"kind", "Kind"}, {"name", "Step"}, {"status", "Status"}, {"tries", "Tries"}, {"error", "Error"}},
	}
	for name, value := range info.Attributes {
		v.Fields = append(v.Fields, systemField{"Attribute " + name, value})
	}
	if info.Error != "" {
		v.Blocks = append(v.Blocks, systemField{"Error", systemClipBytes(info.Error, systemBytes)})
	}
	if len(info.Output) > 0 {
		v.Blocks = append(v.Blocks, systemField{"Output", systemClipBytes(string(info.Output), systemBytes)})
	}
	for i, step := range info.Steps {
		v.Rows = append(v.Rows, systemRow{ID: fmt.Sprint(i), Cells: map[string]string{
			"kind": string(step.Kind), "name": step.Name, "status": string(step.Status),
			"tries": fmt.Sprint(step.Tries), "error": systemClip(step.Error, systemCell),
		}})
	}
	return p.renderSystem(r, "system/workflows", v)
}

func (p *Panel) systemWorkflowCancel(r *web.Request) *web.Response {
	info, resp := p.systemRun(r)
	if resp != nil {
		return resp
	}
	cancelled, err := workflow.Cancel(r, info.ID, "Cancelled from the admin panel")
	if err != nil {
		return web.Fail(err)
	}
	if !cancelled {
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysRunEnded"))
	}
	return p.systemDone(r, abilityWorkflowsCancel, "sysCancelled", "id", string(info.ID))
}

func (p *Panel) systemWorkflowRetry(r *web.Request) *web.Response {
	info, resp := p.systemRun(r)
	if resp != nil {
		return resp
	}
	if info.Status != workflow.Failed {
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysRetryFailedOnly"))
	}
	retried, err := workflow.From(r).Retry(r, info.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !retried {
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysRetryFailed"))
	}
	return p.systemDone(r, abilityWorkflowsRetry, "sysRetried", "id", string(info.ID))
}

// --- failed jobs ---------------------------------------------------------------

func (p *Panel) jobActions(base, id string, can func(string) bool) []systemAction {
	var acts []systemAction
	if can(abilityJobsRetry) {
		acts = append(acts, systemAction{Name: "retry", Label: "Retry", Tone: "sky", Confirm: "Put this job back on its queue?", Endpoint: base + "/" + id + "/retry"})
	}
	if can(abilityJobsForget) {
		acts = append(acts, systemAction{Name: "forget", Label: "Forget", Tone: "rose", Confirm: "Delete this failed job?", Endpoint: base + "/" + id + "/forget"})
	}
	return acts
}

func (p *Panel) systemJobsIndex(r *web.Request) *web.Response {
	v := systemView{
		Slug: "jobs", Title: "Failed jobs", Kind: "list",
		Description: "The newest 100 jobs that failed for good.",
		Columns: []systemColumn{
			{"job", "Job"}, {"connection", "Connection"}, {"queue", "Queue"}, {"error", "Error"}, {"failed_at", "Failed at"},
		},
	}
	store := queue.From(r).Failed()
	if store == nil {
		v.Notice = "Failed jobs are not kept: the queue discards them."
		return p.renderSystem(r, "system/jobs", v)
	}
	jobs, err := store.All(r)
	if err != nil {
		return web.Fail(err)
	}
	if len(jobs) > systemLimit {
		jobs = jobs[:systemLimit]
	}
	can := p.systemCan(r)
	base := p.Prefix + "/system/jobs"
	for _, j := range jobs {
		v.Rows = append(v.Rows, systemRow{
			ID:   string(j.ID),
			Href: base + "/" + string(j.ID),
			Cells: map[string]string{
				"job": j.Name(), "connection": j.Connection, "queue": j.Queue,
				"error": systemClip(j.Error, systemCell), "failed_at": systemTime(j.FailedAt),
			},
			Actions: p.jobActions(base, string(j.ID), can),
		})
	}
	return p.renderSystem(r, "system/jobs", v)
}

// systemFailedJob finds the failed job of the URL.
func (p *Panel) systemFailedJob(r *web.Request) (queue.FailedJob, *web.Response) {
	store := queue.From(r).Failed()
	if store == nil {
		return queue.FailedJob{}, web.Abort(http.StatusNotFound)
	}
	job, found, err := store.Find(r, queue.JobID(r.PathValue("id")))
	if err != nil {
		return queue.FailedJob{}, web.Fail(err)
	}
	if !found {
		return queue.FailedJob{}, web.Abort(http.StatusNotFound)
	}
	return job, nil
}

func (p *Panel) systemJobShow(r *web.Request) *web.Response {
	job, resp := p.systemFailedJob(r)
	if resp != nil {
		return resp
	}
	base := p.Prefix + "/system/jobs"
	can := p.systemCan(r)
	blocks := []systemField{{"Error", systemClipBytes(job.Error, systemBytes)}}
	if can(abilityJobsPayload) {
		if data := jobData(job.Payload); data != "" {
			blocks = append(blocks, systemField{"Payload", systemClipBytes(data, systemBytes)})
		}
	}
	return p.renderSystem(r, "system/jobs", systemView{
		Slug: "jobs", Title: "Failed job", Kind: "detail", Back: base,
		Fields: []systemField{
			{"ID", string(job.ID)}, {"Job", job.Name()}, {"Connection", job.Connection}, {"Queue", job.Queue}, {"Failed at", systemTime(job.FailedAt)},
		},
		Blocks:  blocks,
		Actions: p.jobActions(base, string(job.ID), can),
	})
}

// jobData is the job's own data, never the rest of the payload: the context
// and hidden context that the dispatching request carried stay out of the page.
// It is empty when the payload cannot be read.
func jobData(payload []byte) string {
	var p struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return ""
	}
	return string(p.Data)
}

func (p *Panel) systemJobRetry(r *web.Request) *web.Response {
	job, resp := p.systemFailedJob(r)
	if resp != nil {
		return resp
	}
	if err := queue.Retry(r, job); err != nil {
		slog.ErrorContext(r, "asaka: a failed job could not be retried", "job", string(job.ID), "error", err)
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysJobRetryFailed"))
	}
	return p.systemDone(r, abilityJobsRetry, "sysJobRetried", "id", string(job.ID))
}

func (p *Panel) systemJobForget(r *web.Request) *web.Response {
	job, resp := p.systemFailedJob(r)
	if resp != nil {
		return resp
	}
	forgotten, err := queue.From(r).Failed().Forget(r, job.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !forgotten {
		return web.Abort(http.StatusNotFound)
	}
	return p.systemDone(r, abilityJobsForget, "sysJobForgot", "id", string(job.ID))
}

// --- features ------------------------------------------------------------------

// featureIsBool reports whether the feature's value is a bool, from the type of
// its function's result.
func featureIsBool(def feature.Definition) bool {
	t := reflect.TypeOf(def)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	f, ok := t.FieldByName("resolve")
	if !ok || f.Type.Kind() != reflect.Func || f.Type.NumOut() == 0 {
		return false
	}
	return f.Type.Out(0).Kind() == reflect.Bool
}

// featureStored is the value that the store keeps for a global feature, or
// "Not decided" when it keeps none. It reads and never decides.
func featureStored(raw []byte, found, isBool bool) string {
	switch {
	case !found:
		return "Not decided"
	case string(raw) == "false":
		return "off"
	case isBool:
		return "on"
	}
	return string(raw)
}

func (p *Panel) systemFeaturesIndex(r *web.Request) *web.Response {
	can := p.systemCan(r)
	endpoint := p.Prefix + "/system/features"
	v := systemView{
		Slug: "features", Title: "Feature flags", Kind: "list",
		Description: "Application-wide features can be changed here. Features of a user or a team are listed only.",
		Columns:     []systemColumn{{"name", "Feature"}, {"scope", "Scope"}, {"value", "Value"}},
	}
	store := p.systemPages.FeatureStore
	var stored map[feature.Pair][]byte
	if store != nil {
		var names []string
		for _, def := range feature.Defined(r) {
			if def.IsGlobal() {
				names = append(names, def.Name())
			}
		}
		if len(names) > 0 {
			var err error
			if stored, err = store.Get(r, names, []string{feature.Global{}.FeatureScope()}); err != nil {
				return web.Fail(err)
			}
		}
	}
	for _, def := range feature.Defined(r) {
		row := systemRow{ID: def.Name(), Cells: map[string]string{"name": def.Name(), "scope": "Scoped", "value": "—"}}
		if def.IsGlobal() {
			row.Cells["scope"] = "Global"
			isBool := featureIsBool(def)
			state := ""
			if store != nil {
				raw, found := stored[feature.Pair{Feature: def.Name(), Scope: feature.Global{}.FeatureScope()}]
				state = featureStored(raw, found, isBool)
				row.Cells["value"] = state
			}
			if can(abilityFeaturesUpdate) {
				row.Actions = featureActions(endpoint, def.Name(), isBool, state)
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return p.renderSystem(r, "system/features", v)
}

// featureActions offers a switch for a bool feature (the one that its stored
// state does not already show), and a value to type for any other.
func featureActions(endpoint, name string, isBool bool, state string) []systemAction {
	if !isBool {
		return []systemAction{{Name: "set", Label: "Set value", Tone: "default", Endpoint: endpoint, Prompt: "Value as JSON, such as 10 or true", Body: map[string]any{"name": name}}}
	}
	on := systemAction{Name: "turn-on", Label: "Turn on", Tone: "emerald", Confirm: "Turn on this feature for everyone?", Endpoint: endpoint, Body: map[string]any{"name": name, "value": true}}
	off := systemAction{Name: "turn-off", Label: "Turn off", Tone: "rose", Confirm: "Turn off this feature for everyone?", Endpoint: endpoint, Body: map[string]any{"name": name, "value": false}}
	switch state {
	case "on":
		return []systemAction{off}
	case "off":
		return []systemAction{on}
	}
	return []systemAction{on, off}
}

func (p *Panel) systemFeatureUpdate(r *web.Request) *web.Response {
	body, err := readJSONBody(r)
	if err != nil {
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysNoNameValue"))
	}
	name, _ := body["name"].(string)
	def, found := feature.Find(r, name)
	if !found {
		return web.Abort(http.StatusNotFound)
	}
	value, hasValue := body["value"]
	if !hasValue {
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysNoValue"))
	}
	if !def.IsGlobal() {
		return systemError(http.StatusUnprocessableEntity, p.tr(r).T("sysNotAppFeature", "name", name))
	}
	if err := feature.For(feature.Global{}).Set(r, def, value); err != nil {
		var invalid *feature.ValueError
		if errors.As(err, &invalid) {
			return systemError(http.StatusUnprocessableEntity, invalid.Error())
		}
		return web.Fail(err)
	}
	return p.systemDone(r, abilityFeaturesUpdate, "sysFeatureSet", "name", name, "value", featureShown(value))
}

// featureShown writes a value for a message.
func featureShown(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "on"
		}
		return "off"
	case nil:
		return "off"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

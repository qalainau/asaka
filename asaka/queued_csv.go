package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

const (
	queuedImportDir = "asaka/imports"
	queuedExportDir = "asaka/exports"
)

// ImportCSV is the queued job of the CSV import of a Panel with WithQueuedCSV.
// The panel queues it; its fields are what a worker needs to run the import
// without the request. The CSV itself waits in storage at Path. The job deletes
// it when the import worked and keeps it when the job failed, so a retry from
// the failed jobs screen has a file to import; the scheduled cleanup removes
// the files that nobody retried.
//
// A job has no request, so the model events of a row see the application and
// the tenant column and value of these fields, but not the other values that a
// request carries (the logged-in user, the values of a middleware).
type ImportCSV struct {
	// Panel is the Prefix of the panel; Resource is the Slug of the Resource.
	Panel    string
	Resource string
	// Path is the CSV in the default storage disk: asaka/imports/<32 hex>.csv.
	Path    string
	Mapping map[string]string
	// TenantColumn is empty when the import is not scoped to a tenant.
	// TenantValue is the value as text, and TenantKind says how to read it
	// ("int" or "string"), so that a large id is not rounded on the queue.
	TenantColumn string
	TenantValue  string
	TenantKind   string
	// Recipient gets the notification; Owner may download the error-rows CSV.
	Recipient      string
	Owner          string
	DispatchEvents bool
	// Locale is the language on screen when the import was queued: the job
	// writes its notification in it. Empty, as in a job queued by an earlier
	// version, is the default locale of the panel.
	Locale string
	// Hidden and NotEditable are the fields that VisibleFor hides from, and
	// EditableFor does not let, the user who started the import: a job has no
	// user, so the request says them.
	Hidden      []string
	NotEditable []string
	// FKGates say which rows of the targets of its belongs_to fields the user
	// who started the import may point to: a job has no user to ask.
	FKGates []queuedGate
}

// JobName keeps the name of the job stable when the type moves.
func (ImportCSV) JobName() string { return "asaka.import_csv" }

// JobOptions gives the job the time of the goroutine path. One try: the import
// is one transaction, so a failure rolled everything back, and a person decides
// whether to retry it from the failed jobs screen.
func (ImportCSV) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: asyncImportTimeout}
}

// Handle runs the import as the goroutine of a panel without WithQueuedCSV
// does. It returns the error that stopped the import, which the queue records
// in failed_jobs; rows that were rejected are not an error.
func (j ImportCSV) Handle(ctx context.Context) error {
	if !queuedImportPath.MatchString(j.Path) {
		// Nothing is read, written or deleted for a path that Asaka did not make.
		_ = notifyQueuedFailure(ctx, "notifyCSVImportFailed", j.Panel, j.Locale, "the job names a file that is not an import", j.Recipient)
		return handleFailed(queue.Fail(fmt.Errorf("asaka: CSV import: %q is not a queued import path", j.Path)))
	}
	p, res, tenant, err := queuedResource(ctx, j.Panel, j.Resource, j.TenantColumn, j.TenantValue, j.TenantKind)
	if err != nil {
		_ = notifyQueuedFailure(ctx, "notifyCSVImportFailed", j.Panel, j.Locale, err.Error(), j.Recipient)
		return handleFailed(queue.Fail(err))
	}
	if tenant != nil {
		ctx = withQueuedTenant(ctx, j.TenantColumn, tenant)
	}
	res = res.withFieldNames(j.Hidden, j.NotEditable)
	ctx = withLocale(ctx, p.trIn(j.Locale).loc)

	fkGates, err := decodeGates(j.FKGates)
	if err != nil {
		_ = notifyQueuedFailure(ctx, "notifyCSVImportFailed", j.Panel, j.Locale, err.Error(), j.Recipient)
		return handleFailed(queue.Fail(err))
	}
	conn := db.From(ctx)
	data, err := storage.Get(ctx, j.Path)
	if err != nil {
		t := p.trIn(j.Locale)
		notify := Notify(t.T("notifyImportFailed", "label", t.L(res.Label))).
			Danger().
			WithBody(t.T("notifyImportMissingFile"))
		_ = sendNotificationWithDB(ctx, conn, notify, j.Recipient)
		return handleFailed(fmt.Errorf("asaka: CSV import: read %s: %w", j.Path, err))
	}

	err = p.runAsyncImport(ctx, asyncImportJob{
		res:            res,
		csvText:        string(data),
		mapping:        j.Mapping,
		tenantCol:      j.TenantColumn,
		tenantVal:      tenant,
		hasTenant:      j.TenantColumn != "",
		recipient:      j.Recipient,
		owner:          j.Owner,
		conn:           conn,
		dispatchEvents: j.DispatchEvents,
		locale:         j.Locale,
		stored:         true,
		values:         ctx,
		fkGates:        fkGates,
	})
	if err != nil {
		return handleFailed(err)
	}
	_ = storage.Delete(ctx, j.Path)
	return nil
}

// ExportCSV is the queued job of the CSV export of a Panel with WithQueuedCSV.
// It writes the file to storage at asaka/exports/<Filename>, where the
// download route of the panel reads it.
type ExportCSV struct {
	LockKey string
	// Panel is the Prefix of the panel; Resource is the Slug of the Resource.
	Panel    string
	Resource string
	// Query is the query string of the request: its filters.
	Query  url.Values
	Search string
	// TenantColumn is empty when the export is not scoped to a tenant. See
	// ImportCSV for TenantValue and TenantKind.
	TenantColumn string
	TenantValue  string
	TenantKind   string
	Recipient    string
	Filename     string
	// Locale is the language on screen when the export was queued: the job
	// writes its notification in it. Empty is the default locale of the panel.
	Locale string
	// HasScope says that the Resource has a Scope. A job has no user, so the
	// SQL of the Scope and its arguments are made when the export is asked
	// for. ScopeDeny says that no row may be read.
	HasScope  bool
	ScopeDeny bool
	ScopeSQL  string
	ScopeArgs []taggedArg
	// Hidden names the columns that VisibleFor hid from the user who asked.
	Hidden []string
	// Gates say which rows of the target tables of its relation columns the
	// user who asked may read: the job shows no other label.
	Gates []queuedGate
}

// queuedGate is a labelGate in a queue payload.
type queuedGate struct {
	Table string
	FKCol string
	SQL   string
	Args  []taggedArg
}

func encodeGates(gates []labelGate) ([]queuedGate, error) {
	out := make([]queuedGate, len(gates))
	for i, g := range gates {
		args, err := encodeScopeArgs(g.Args)
		if err != nil {
			return nil, err
		}
		out[i] = queuedGate{Table: g.Table, FKCol: g.FKCol, SQL: g.SQL, Args: args}
	}
	return out, nil
}

func decodeGates(in []queuedGate) ([]labelGate, error) {
	out := make([]labelGate, len(in))
	for i, g := range in {
		args, err := decodeScopeArgs(g.Args)
		if err != nil {
			return nil, err
		}
		out[i] = labelGate{Table: g.Table, FKCol: g.FKCol, SQL: g.SQL, Args: args}
	}
	return out, nil
}

// JobName keeps the name of the job stable when the type moves.
func (ExportCSV) JobName() string { return "asaka.export_csv" }

// JobOptions gives the job the time of the goroutine path, and one try.
func (ExportCSV) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: asyncExportTimeout}
}

// Handle writes the CSV as the goroutine of a panel without WithQueuedCSV does.
// It returns the error that stopped the export, which the queue records in
// failed_jobs.
func (j ExportCSV) Handle(ctx context.Context) error {
	defer forgetWorkLock(ctx, j.LockKey)
	if _, ok := validateExportFilename(j.Filename); !ok {
		_ = notifyQueuedFailure(ctx, "notifyCSVExportFailed", j.Panel, j.Locale, "the job names a file that is not an export", j.Recipient)
		return handleFailed(queue.Fail(fmt.Errorf("asaka: CSV export: %q is not an export file name", j.Filename)))
	}
	p, res, tenant, err := queuedResource(ctx, j.Panel, j.Resource, j.TenantColumn, j.TenantValue, j.TenantKind)
	if err != nil {
		_ = notifyQueuedFailure(ctx, "notifyCSVExportFailed", j.Panel, j.Locale, err.Error(), j.Recipient)
		_ = storage.Delete(ctx, queuedExportDir+"/"+j.Filename+exportOwnerSuffix)
		return handleFailed(queue.Fail(err))
	}
	if tenant != nil {
		ctx = withQueuedTenant(ctx, j.TenantColumn, tenant)
	}
	ctx = withLocale(ctx, p.trIn(j.Locale).loc)
	var scope *exportScope
	if j.HasScope {
		scope = &exportScope{deny: j.ScopeDeny, sql: j.ScopeSQL, dialect: p.Dialect}
		if scope.args, err = decodeScopeArgs(j.ScopeArgs); err != nil {
			_ = notifyQueuedFailure(ctx, "notifyCSVExportFailed", j.Panel, j.Locale, err.Error(), j.Recipient)
			return handleFailed(queue.Fail(err))
		}
	}
	gates, err := decodeGates(j.Gates)
	if err != nil {
		_ = notifyQueuedFailure(ctx, "notifyCSVExportFailed", j.Panel, j.Locale, err.Error(), j.Recipient)
		return handleFailed(queue.Fail(err))
	}
	err = p.runAsyncExport(ctx, asyncExportJob{
		scope:     scope,
		gates:     gates,
		res:       res.withoutNames(j.Hidden),
		query:     j.Query,
		search:    j.Search,
		tenantCol: j.TenantColumn,
		tenantVal: tenant,
		hasTenant: j.TenantColumn != "",
		recipient: j.Recipient,
		conn:      db.From(ctx),
		filename:  j.Filename,
		locale:    j.Locale,
		stored:    true,
	})
	if err != nil {
		return handleFailed(err)
	}
	return nil
}

var queuedImportPath = regexp.MustCompile(`^asaka/imports/[0-9a-f]{32}\.csv$`)

// handleError marks an error that Handle returned, so that a dispatch on the
// sync connection, which returns the error of the job, can tell a job that ran
// and failed (the user was told) from a job that could not be dispatched.
type handleError struct{ err error }

func (e *handleError) Error() string { return e.err.Error() }
func (e *handleError) Unwrap() error { return e.err }

func handleFailed(err error) error { return &handleError{err} }

// dispatchQueued pushes the job. An error that comes from the job itself is
// not an error of the request.
func dispatchQueued(ctx context.Context, job any) error {
	_, err := queue.Dispatch(ctx, job)
	var ran *handleError
	if errors.As(err, &ran) {
		return nil
	}
	return err
}

// notifyQueuedFailure tells the recipient of a job that failed before it could
// name its resource. The panel is found by its prefix when it can be, so that the
// panel's translations and default language apply; an empty locale is that default.
func notifyQueuedFailure(ctx context.Context, titleKey, prefix, locale, why, recipient string) error {
	t := translator{loc: locale}
	if p := queuedPanel(ctx, prefix); p != nil {
		t = p.trIn(locale)
	}
	n := Notify(t.T(titleKey)).Danger().WithBody(t.T("notifyJobFailedBody", "why", why))
	return sendNotificationWithDB(ctx, db.From(ctx), n, recipient)
}

// queuedPanel is the panel of the application that has the prefix, or nil.
func queuedPanel(ctx context.Context, prefix string) *Panel {
	pkg := laravel.ServicesOf[*asakaPackage](ctx)
	if pkg == nil {
		return nil
	}
	for _, p := range pkg.panels {
		if p != nil && p.Prefix == prefix {
			return p
		}
	}
	return nil
}

// queuedResource finds the panel and the Resource that a job names, among the
// panels of the package of the application that runs the job, and checks that
// the tenant of the job is the one that the panel would scope the Resource to.
// The tenant value comes back typed.
func queuedResource(ctx context.Context, prefix, slug, tenantCol, tenantVal, tenantKind string) (*Panel, *Resource, any, error) {
	pkg := laravel.ServicesOf[*asakaPackage](ctx)
	for _, p := range pkg.panels {
		if p == nil || p.Prefix != prefix || !p.queuedCSV {
			continue
		}
		for _, res := range p.Resources {
			if res == nil || res.Slug != slug {
				continue
			}
			want := ""
			if p.TenantColumn != "" && !res.SkipTenant {
				want = p.TenantColumn
			}
			if tenantCol != "" && tenantCol != want {
				return nil, nil, nil, fmt.Errorf("asaka: the job is scoped to column %q, which is not the tenant column of the resource %q", tenantCol, slug)
			}
			if tenantCol == "" {
				return p, res, nil, nil
			}
			val, err := decodeTenant(tenantVal, tenantKind)
			return p, res, val, err
		}
		return nil, nil, nil, fmt.Errorf("asaka: the panel %q has no resource %q", prefix, slug)
	}
	return nil, nil, nil, fmt.Errorf("asaka: no panel %q with WithQueuedCSV: the job was queued by a panel that the application no longer lists", prefix)
}

// encodeTenant writes a tenant value so that it survives the queue: integers
// as decimal text, strings as they are. A queue decodes JSON numbers as
// float64, which rounds an id above 2^53, so a number never travels as one.
func encodeTenant(v any) (val, kind string, err error) {
	switch n := v.(type) {
	case string:
		return n, "string", nil
	case int:
		return strconv.FormatInt(int64(n), 10), "int", nil
	case int8:
		return strconv.FormatInt(int64(n), 10), "int", nil
	case int16:
		return strconv.FormatInt(int64(n), 10), "int", nil
	case int32:
		return strconv.FormatInt(int64(n), 10), "int", nil
	case int64:
		return strconv.FormatInt(n, 10), "int", nil
	case uint:
		return encodeUintTenant(uint64(n))
	case uint8:
		return encodeUintTenant(uint64(n))
	case uint16:
		return encodeUintTenant(uint64(n))
	case uint32:
		return encodeUintTenant(uint64(n))
	case uint64:
		return encodeUintTenant(n)
	}
	return "", "", fmt.Errorf("asaka: WithQueuedCSV cannot carry a tenant value of type %T: return a string or an integer from the tenant resolver", v)
}

func encodeUintTenant(n uint64) (string, string, error) {
	if n > math.MaxInt64 {
		return "", "", fmt.Errorf("asaka: WithQueuedCSV cannot carry the tenant id %d: it does not fit an int64", n)
	}
	return strconv.FormatUint(n, 10), "int", nil
}

func decodeTenant(val, kind string) (any, error) {
	switch kind {
	case "string":
		return val, nil
	case "int":
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("asaka: the job has the tenant id %q, which is not an integer", val)
		}
		return n, nil
	}
	return nil, fmt.Errorf("asaka: the job has the tenant kind %q, not int or string", kind)
}

// queueImportCSV keeps the CSV in storage and queues the job, which carries
// the path and not the text, so a large file does not outgrow a queue payload.
func (p *Panel) queueImportCSV(r *web.Request, res *Resource, csvText string, mapping map[string]string, tenantCol string, tenantVal any, hasTenant bool) error {
	var tenantText, tenantKind string
	if hasTenant {
		var err error
		if tenantText, tenantKind, err = encodeTenant(tenantVal); err != nil {
			return err
		}
	}
	path := queuedImportDir + "/" + randomHex(16) + ".csv"
	if err := storage.Put(r, path, []byte(csvText)); err != nil {
		return err
	}
	job := ImportCSV{
		Panel:          p.Prefix,
		Resource:       res.Slug,
		Path:           path,
		Mapping:        mapping,
		Recipient:      p.notificationRecipient(r),
		Owner:          p.requestOwner(r),
		DispatchEvents: res.ImportDispatchesEvents,
		Locale:         p.localeOf(r),
		Hidden:         p.hiddenNames(r, res.Slug),
		NotEditable:    p.notEditableNames(r, res.Slug),
	}
	var err error
	if job.FKGates, err = encodeGates(p.importGatesOf(r, res)); err != nil {
		_ = storage.Delete(r, path)
		return err
	}
	if hasTenant {
		job.TenantColumn, job.TenantValue, job.TenantKind = tenantCol, tenantText, tenantKind
	}
	if err := dispatchQueued(r, job); err != nil {
		_ = storage.Delete(r, path)
		return err
	}
	return nil
}

// queueExportCSV writes the sidecar that says who may download the file, then
// queues the job. The sidecar comes first, so a file is never served unowned.
func (p *Panel) queueExportCSV(r *web.Request, res *Resource, query url.Values, tenantCol string, tenantVal any, scope *exportScope, gates []labelGate, owner exportOwnerRecord, filename string) error {
	var scopeArgs []taggedArg
	if scope != nil {
		var err error
		if scopeArgs, err = encodeScopeArgs(scope.args); err != nil {
			return err
		}
	}
	queuedGates, err := encodeGates(gates)
	if err != nil {
		return err
	}
	var tenantText, tenantKind string
	if owner.HasTenant {
		var err error
		if tenantText, tenantKind, err = encodeTenant(tenantVal); err != nil {
			return err
		}
	}
	if err := writeStoredExportOwner(r, filename, owner); err != nil {
		return err
	}
	job := ExportCSV{
		LockKey:   p.exportWorkKey(r, res),
		Panel:     p.Prefix,
		Resource:  res.Slug,
		Query:     query,
		Search:    strings.TrimSpace(query.Get("search")),
		Recipient: p.notificationRecipient(r),
		Filename:  filename,
		Locale:    p.localeOf(r),
		Hidden:    p.hiddenNames(r, res.Slug),
		Gates:     queuedGates,
	}
	if scope != nil {
		job.HasScope, job.ScopeDeny, job.ScopeSQL, job.ScopeArgs = true, scope.deny, scope.sql, scopeArgs
	}
	if owner.HasTenant {
		job.TenantColumn, job.TenantValue, job.TenantKind = tenantCol, tenantText, tenantKind
	}
	if err := dispatchQueued(r, job); err != nil {
		_ = storage.Delete(r, queuedExportDir+"/"+filename+exportOwnerSuffix)
		return err
	}
	return nil
}

func writeStoredExportOwner(ctx context.Context, filename string, rec exportOwnerRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return storage.Put(ctx, queuedExportDir+"/"+filename+exportOwnerSuffix, data)
}

func readStoredExportOwner(ctx context.Context, filename string) (exportOwnerRecord, bool) {
	var rec exportOwnerRecord
	data, err := storage.Get(ctx, queuedExportDir+"/"+filename+exportOwnerSuffix)
	if err != nil || json.Unmarshal(data, &rec) != nil {
		return exportOwnerRecord{}, false
	}
	return rec, true
}

// storeExportFile has write make the CSV in a temporary file, which the
// writers of the local path need, and moves it to the storage disk next to its
// sidecar.
func storeExportFile(ctx context.Context, name string, rec exportOwnerRecord, write func(path string) error) error {
	if err := writeStoredExportOwner(ctx, name, rec); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "asaka-csv-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, name)
	if err := write(local); err != nil {
		return err
	}
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	return storage.WriteStream(ctx, queuedExportDir+"/"+name, f)
}

// streamResourceCSVToStorage is streamResourceCSVToFile for the storage disk.
func streamResourceCSVToStorage(ctx context.Context, job asyncExportJob) (int, error) {
	// The sidecar is already there: the request wrote it before queuing.
	dir, err := os.MkdirTemp("", "asaka-csv-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	local := filepath.Join(dir, job.filename)
	rows, err := streamResourceCSVToFile(ctx, job.conn, job.res, job, local)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(local)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if err := storage.WriteStream(ctx, queuedExportDir+"/"+job.filename, f); err != nil {
		return 0, err
	}
	return rows, nil
}

// serveStoredExport is the download route of a panel with WithQueuedCSV. Every
// refusal is a 404, as for a local file. A file that is not in storage may be
// one that an older version wrote to the local folder, so it is looked for there.
func (p *Panel) serveStoredExport(r *web.Request, filename string) *web.Response {
	rec, ok := readStoredExportOwner(r, filename)
	if !ok {
		return p.serveLocalExport(r, filename)
	}
	if !p.exportVisibleTo(r, rec) {
		return web.Abort(http.StatusNotFound)
	}
	file, err := storage.ReadStream(r, queuedExportDir+"/"+filename)
	if err != nil {
		return p.serveLocalExport(r, filename)
	}
	return web.Attachment(filename, file).
		WithHeader("Content-Type", "text/csv; charset=utf-8").
		WithHeader("X-Content-Type-Options", "nosniff")
}

// cleanupQueuedCSV deletes what a panel with WithQueuedCSV left in storage and
// nobody used: uploaded CSVs of failed imports that nobody retried, and old
// exports with their sidecars. It keeps the files modified at cutoff or later.
func cleanupQueuedCSV(ctx context.Context, cutoff time.Time) error {
	var errs []error
	for _, dir := range []string{queuedImportDir, queuedExportDir} {
		var old []string
		for f, err := range storage.Files(ctx, dir) {
			if err != nil {
				errs = append(errs, err)
				break
			}
			if modified, err := storage.LastModified(ctx, f); err == nil && modified.Before(cutoff) {
				old = append(old, f)
			}
		}
		for _, f := range old {
			if err := storage.Delete(ctx, f); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// queuedCSVKeepFor is how long the cleanup keeps a file.
const queuedCSVKeepFor = 7 * 24 * time.Hour

// queuedTenantKey carries the tenant of a queued job in its context.
type queuedTenantKey struct{}

type queuedTenant struct {
	column string
	value  any
	// all says that the request could read every tenant (AllTenants).
	all bool
}

// withQueuedTenant is the tenant of a job as a request would have it: the
// checks that read the tenant from the context (unique fields, for one) see it.
func withQueuedTenant(ctx context.Context, column string, value any) context.Context {
	return context.WithValue(ctx, queuedTenantKey{}, queuedTenant{column: column, value: value})
}

// withRequestTenant is ctx with the tenant that the request resolved, for work
// that leaves the request (a transaction, a background run): a context that is
// not the request cannot ask the resolver, so the answer travels in it.
func (p *Panel) withRequestTenant(ctx context.Context, r *web.Request) context.Context {
	switch col, val, mode := p.tenantState(r, nil); mode {
	case tenantOn:
		return context.WithValue(ctx, queuedTenantKey{}, queuedTenant{column: col, value: val})
	case tenantOff:
		if p.TenantColumn != "" {
			return context.WithValue(ctx, queuedTenantKey{}, queuedTenant{column: p.TenantColumn, all: true})
		}
	}
	return ctx
}

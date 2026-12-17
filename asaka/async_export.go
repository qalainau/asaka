package asaka

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	asyncExportMaxRows = 100000
	asyncExportTimeout = 2 * time.Minute
)

// exportStorageRoot is where exports are written; tests point it at a temp dir.
var exportStorageRoot = filepath.Join("storage", "app", "private", "asaka-exports")

func exportStorageDir() string {
	return exportStorageRoot
}

const exportOwnerSuffix = ".owner.json"

// exportOwnerRecord is the sidecar stored next to each export CSV. Downloads are
// served only to the user (and tenant) that queued the export.
type exportOwnerRecord struct {
	Owner     string `json:"owner"`
	Tenant    string `json:"tenant,omitempty"`
	HasTenant bool   `json:"has_tenant"`
}

func writeExportOwner(dir, filename string, rec exportOwnerRecord) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, filename+exportOwnerSuffix), data, 0o600)
}

func readExportOwner(dir, filename string) (exportOwnerRecord, bool) {
	var rec exportOwnerRecord
	data, err := os.ReadFile(filepath.Join(dir, filename+exportOwnerSuffix))
	if err != nil || json.Unmarshal(data, &rec) != nil {
		return exportOwnerRecord{}, false
	}
	return rec, true
}

func sanitizeExportSlug(slug string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(slug) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		case r == '-' || r == '_':
			b.WriteRune(r)
		}
		if b.Len() >= 60 {
			break
		}
	}
	cleaned := strings.Trim(b.String(), "-_")
	if cleaned == "" {
		return "export"
	}
	return cleaned
}

func generateExportFilename(slug string, now time.Time) string {
	return fmt.Sprintf("%s-%s-%s.csv", sanitizeExportSlug(slug), now.UTC().Format("20060102-150405"), randomHex(16))
}

func validateExportFilename(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" ||
		strings.Contains(trimmed, "..") ||
		strings.ContainsAny(trimmed, `/\`) ||
		strings.ContainsRune(trimmed, 0) {
		return "", false
	}
	base := filepath.Base(trimmed)
	if base != trimmed || len(base) <= 4 || !strings.HasSuffix(strings.ToLower(base), ".csv") {
		return "", false
	}
	return base, true
}

type asyncExportJob struct {
	releaseLock func()
	res         *Resource
	query       url.Values
	search      string
	tenantCol   string
	tenantVal   any
	hasTenant   bool
	recipient   string
	conn        *db.DB
	filename    string
	storageDir  string
	// stored keeps the CSV in the application's storage disk, for a Panel
	// with WithQueuedCSV, instead of storageDir.
	stored bool
	// scope is the Scope of the Resource for the user who asked; nil when it has none.
	scope *exportScope
	// gates say which rows of the target tables the user who asked may read, so the job shows no other label.
	gates []labelGate
	// locale is the language on screen when the export was asked for; the
	// notification is written in it.
	locale string
}

func (p *Panel) handleAsyncExportCSV(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	if res.Policy.CanViewRecord != nil {
		// Background exports run without the caller's request context, so per-record
		// CanViewRecord policies cannot be evaluated safely; use Scope or sync export.
		return web.Abort(http.StatusForbidden)
	}

	filename, err := p.queueAsyncExport(r, res, db.From(r))
	if errors.Is(err, errScopeArgType) {
		slog.ErrorContext(r, "asaka: the export was refused", "resource", res.Slug, "error", err)
		return web.JSON(map[string]any{"error": p.tr(r).T("exportScopeArg")}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errors.Is(err, errExportAlreadyRunning) {
		return web.JSON(map[string]any{"error": p.tr(r).T("exportAlreadyRunning")}).WithStatus(http.StatusConflict)
	}
	if errors.Is(err, errAsyncCSVBusy) {
		return web.JSON(map[string]any{"error": "Too many background CSV jobs running; please retry shortly."}).WithStatus(http.StatusTooManyRequests)
	}
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"ok":       true,
		"message":  p.tr(r).T("exportQueuedFlash"),
		"filename": filename,
	}).WithStatus(http.StatusAccepted)
}

func (p *Panel) queueAsyncExport(r *web.Request, res *Resource, conn *db.DB) (string, error) {
	rawQuery := r.URL.Query()
	queryCopy := make(url.Values, len(rawQuery))
	for k, vals := range rawQuery {
		cp := make([]string, len(vals))
		copy(cp, vals)
		queryCopy[k] = cp
	}

	tenantCol, tenantVal, hasTenant := p.tenantScope(r, res)
	scope, err := p.exportScopeOf(r, res)
	if err != nil {
		return "", err
	}
	lockKey := p.exportWorkKey(r, res)
	added, lockErr := addWorkLock(r, lockKey, asyncExportTimeout+time.Minute)
	if !added && lockErr == nil {
		return "", errExportAlreadyRunning
	}
	accepted := false
	defer func() {
		if added && !accepted {
			forgetWorkLock(r, lockKey)
		}
	}()
	filename := generateExportFilename(res.Slug, time.Now())
	gates := p.labelGatesOf(r, res)

	// The sidecar must exist before the CSV can, so a download is never served unowned.
	owner := exportOwnerRecord{Owner: p.requestOwner(r), HasTenant: hasTenant}
	if hasTenant {
		owner.Tenant = fmt.Sprintf("%v", tenantVal)
	}
	if p.queuedCSV {
		err := p.queueExportCSV(r, res, queryCopy, tenantCol, tenantVal, scope, gates, owner, filename)
		accepted = err == nil
		return filename, err
	}
	if err := writeExportOwner(exportStorageDir(), filename, owner); err != nil {
		return "", err
	}

	job := asyncExportJob{
		releaseLock: func() {
			if added {
				forgetWorkLock(r, lockKey)
			}
		},
		res:        res,
		query:      queryCopy,
		search:     strings.TrimSpace(queryCopy.Get("search")),
		tenantCol:  tenantCol,
		tenantVal:  tenantVal,
		hasTenant:  hasTenant,
		recipient:  p.notificationRecipient(r),
		conn:       conn,
		filename:   filename,
		storageDir: exportStorageDir(),
		scope:      scope,
		gates:      gates,
		locale:     p.localeOf(r),
	}

	run := func(bgCtx context.Context) {
		_ = p.runAsyncExport(bgCtx, job)
	}
	if p.AsyncRunner != nil {
		p.AsyncRunner(context.Background(), run)
	} else {
		select {
		case asyncCSVSlots <- struct{}{}:
		default:
			return "", errAsyncCSVBusy
		}
		go func() {
			defer func() { <-asyncCSVSlots }()
			sweepStaleLocalExports(job.storageDir, 24*time.Hour)
			bgCtx, cancel := context.WithTimeout(context.Background(), asyncExportTimeout)
			defer cancel()
			run(bgCtx)
		}()
	}

	accepted = true
	return filename, nil
}

var (
	asyncCSVSlots           = make(chan struct{}, 8)
	errExportAlreadyRunning = errors.New("asaka: duplicate background export")
	errAsyncCSVBusy         = errors.New("asaka: too many concurrent async CSV jobs")
)

func sweepStaleLocalExports(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

// runAsyncExport writes the CSV and tells the recipient how it went. It returns
// the error that stopped the export, so a queued job can fail; a notification
// that cannot be stored after the file is written is not an error.
func (p *Panel) runAsyncExport(ctx context.Context, job asyncExportJob) error {
	if job.releaseLock != nil {
		defer job.releaseLock()
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var rowCount int
	var err error
	if job.stored {
		rowCount, err = streamResourceCSVToStorage(ctx, job)
	} else {
		destDir := job.storageDir
		if destDir == "" {
			destDir = exportStorageDir()
		}
		rowCount, err = streamResourceCSVToFile(ctx, job.conn, job.res, job, filepath.Join(destDir, job.filename))
	}

	notifyCtx := ctx
	var cancel context.CancelFunc
	if notifyCtx.Err() != nil {
		notifyCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}
	t := p.trIn(job.locale)
	notify := func(n *Notification) {
		if nerr := sendNotificationWithDB(notifyCtx, job.conn, n, job.recipient); nerr != nil {
			slog.ErrorContext(notifyCtx, "asaka: could not store the notification of a CSV export", "error", nerr)
		}
	}

	if err != nil {
		notify(Notify(t.T("notifyExportFailed", "label", t.L(job.res.Label))).
			Danger().
			WithBody(t.T("notifyExportBody", "error", err)))
		return fmt.Errorf("asaka: CSV export: %w", err)
	}

	notify(Notify(t.T("notifyExportReady", "label", t.L(job.res.Label))).
		Success().
		WithBody(t.T("notifyExportRows", "count", rowCount)).
		WithAction(t.T("notifyDownloadCSV"), fmt.Sprintf("%s/exports/%s", p.Prefix, job.filename), true))
	return nil
}

func buildAsyncExportQuery(res *Resource, job asyncExportJob) (string, []any) {
	joins, joinMap := res.relationJoins()
	var dialect Dialect
	if job.conn != nil {
		dialect = dialectOf(job.conn)
	}
	joinSQL, args := buildJoinSQL(dialect, joins, job.gates)
	selectCols := res.selectColumnsAliased(joins)

	whereParts := []string{"1=1"}
	argIdx := len(args) + 1

	if job.hasTenant && job.tenantCol != "" {
		whereParts = append(whereParts, fmt.Sprintf(`base.%s = $%d`, quoteIdent(job.tenantCol), argIdx))
		args = append(args, job.tenantVal)
		argIdx++
	}
	if job.scope != nil {
		cond, scopeArgs := job.scope.condition("base", argIdx)
		whereParts = append(whereParts, cond)
		args = append(args, scopeArgs...)
		argIdx += len(scopeArgs)
	}

	_, whereParts, args, argIdx = buildFilterWhereFor(dialect, res, job.query, whereParts, args, argIdx)

	if job.search != "" {
		var searchCols []string
		for _, c := range res.Columns {
			if c.Searchable {
				if rj, ok := joinMap[c.Name]; ok {
					searchCols = append(searchCols, dialect.ILIKE(fmt.Sprintf("%s.%s", rj.alias, quoteIdent(rj.labelCol)), fmt.Sprintf("$%d", argIdx)))
				} else {
					searchCols = append(searchCols, dialect.ILIKE("base."+quoteIdent(c.Name), fmt.Sprintf("$%d", argIdx)))
				}
			}
		}
		if len(searchCols) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchCols, " OR ")+")")
			args = append(args, "%"+escapeLike(job.search)+"%")
			argIdx++
		}
	}

	whereClause := " WHERE " + strings.Join(whereParts, " AND ")
	sqlStr := fmt.Sprintf(
		`SELECT %s FROM %s AS base%s%s ORDER BY base."id" DESC LIMIT %d`,
		strings.Join(selectCols, ", "),
		quoteIdent(res.Table),
		joinSQL,
		whereClause,
		asyncExportMaxRows,
	)
	return sqlStr, args
}

func formatExportCellValue(raw any) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case []byte:
		return string(v)
	case time.Time:
		if v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 {
			return v.Format("2006-01-02")
		}
		return v.Format("2006-01-02 15:04:05")
	default:
		return fmt.Sprint(v)
	}
}

func writeCSVExportFile(destPath string, res *Resource, stream func(emit func(row map[string]any) error) error) (int, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return 0, err
	}

	tmpPath := destPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	bw := bufio.NewWriterSize(f, 64*1024)
	if _, err := bw.WriteString("\xEF\xBB\xBF"); err != nil {
		cleanup()
		return 0, err
	}

	cw := csv.NewWriter(bw)
	headers := make([]string, 0, len(res.Columns)+1)
	headers = append(headers, "ID")
	for _, c := range res.Columns {
		headers = append(headers, neutralizeCSVCell(c.Label))
	}
	if err := cw.Write(headers); err != nil {
		cleanup()
		return 0, err
	}

	rowCount := 0
	line := make([]string, len(res.Columns)+1)
	if err := stream(func(row map[string]any) error {
		line[0] = neutralizeCSVCell(formatExportCellValue(row["id"]))
		for i, c := range res.Columns {
			var v any
			if c.RelationTable != "" {
				v = row[c.Name+"__label"]
			} else {
				v = row[c.Name]
			}
			if v == nil {
				line[i+1] = ""
			} else {
				line[i+1] = neutralizeCSVCell(formatExportCellValue(v))
			}
		}
		if err := cw.Write(line); err != nil {
			return err
		}
		rowCount++
		return nil
	}); err != nil {
		cleanup()
		return 0, err
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		cleanup()
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		cleanup()
		return 0, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}

	return rowCount, nil
}

func streamResourceCSVToFile(ctx context.Context, conn *db.DB, res *Resource, job asyncExportJob, destPath string) (int, error) {
	if conn == nil {
		return 0, fmt.Errorf("database connection unavailable")
	}

	sqlStr, args := buildAsyncExportQuery(res, job)
	// The query is written for PostgreSQL, as the others of the panel are.
	sqlStr, args = dialectOf(conn).RewriteSQLWithArgs(sqlStr, args...)
	sqlRows, err := conn.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return 0, err
	}
	defer sqlRows.Close()

	colNames, err := sqlRows.Columns()
	if err != nil {
		return 0, err
	}

	return writeCSVExportFile(destPath, res, func(emit func(row map[string]any) error) error {
		rawVals := make([]any, len(colNames))
		ptrs := make([]any, len(colNames))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		rowMap := make(map[string]any, len(colNames))

		for sqlRows.Next() {
			if err := sqlRows.Scan(ptrs...); err != nil {
				return err
			}
			for i, name := range colNames {
				rowMap[name] = rawVals[i]
			}
			if err := emit(rowMap); err != nil {
				return err
			}
		}
		return sqlRows.Err()
	})
}

func sendNotificationWithDB(ctx context.Context, conn *db.DB, n *Notification, recipientID string) error {
	if n == nil {
		return nil
	}
	if conn == nil {
		conn = db.From(ctx)
	}
	if conn == nil {
		return nil
	}
	if err := ensureNotificationsTable(ctx, conn); err != nil {
		return err
	}
	actionsJSON, _ := json.Marshal(n.Actions)
	if len(actionsJSON) == 0 || string(actionsJSON) == "null" {
		actionsJSON = []byte("[]")
	}
	now := time.Now()
	insertedID, err := insertReturningID(ctx, conn, dialectOf(conn), `
		INSERT INTO "asaka_notifications" ("recipient_id", "title", "body", "tone", "icon", "actions_json", "created_at")
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, recipientID, n.Title, n.Body, n.Tone, n.Icon, string(actionsJSON), now)
	if err != nil {
		return err
	}
	published := *n
	if insertedID > 0 {
		published.ID = insertedID
	}
	if published.CreatedAt == "" {
		published.CreatedAt = now.Format("2006-01-02 15:04")
	}
	defaultNotificationHub.publish(recipientID, published)
	return nil
}

// exportVisibleTo reports whether the sidecar of a file names the user (and
// tenant) of the request.
func (p *Panel) exportVisibleTo(r *web.Request, rec exportOwnerRecord) bool {
	if rec.Owner != p.requestOwner(r) {
		return false
	}
	if rec.HasTenant {
		_, val, has := p.tenantScope(r, nil)
		return has && fmt.Sprintf("%v", val) == rec.Tenant
	}
	return true
}

func (p *Panel) handleServeExport(r *web.Request) *web.Response {
	filename, ok := validateExportFilename(r.PathValue("filename"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	if p.queuedCSV {
		return p.serveStoredExport(r, filename)
	}
	return p.serveLocalExport(r, filename)
}

// serveLocalExport serves a file of the local export folder to the user and
// tenant that its sidecar names.
func (p *Panel) serveLocalExport(r *web.Request, filename string) *web.Response {
	fullPath := filepath.Join(exportStorageDir(), filename)
	absPath, err := filepath.Abs(fullPath)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return web.Abort(http.StatusNotFound)
	}

	// 404 (not 403) for every refusal so a guessed name never confirms a file exists.
	rec, ok := readExportOwner(exportStorageDir(), filename)
	if !ok || !p.exportVisibleTo(r, rec) {
		return web.Abort(http.StatusNotFound)
	}

	return web.File(absPath).
		WithHeader("Content-Type", "text/csv; charset=utf-8").
		WithHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename)).
		WithHeader("X-Content-Type-Options", "nosniff")
}

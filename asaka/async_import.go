package asaka

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	asyncImportMaxRows      = 50000
	asyncImportMaxBodyBytes = 10 << 20 // 10 MB
	asyncImportTimeout      = 2 * time.Minute
)

type mappedCSVRow struct {
	Line    int
	Raw     []string
	Payload map[string]any
}

type failedImportRow struct {
	Line  int
	Error string
	Raw   []string
}

type asyncImportJob struct {
	res        *Resource
	csvText    string
	mapping    map[string]string
	tenantCol  string
	tenantVal  any
	hasTenant  bool
	recipient  string
	owner      string
	conn       *db.DB
	storageDir string
	// dispatchEvents lets the model events of the rows run, as
	// Resource.ImportDispatchesEvents asks.
	dispatchEvents bool
	// stored keeps the error-rows CSV in the application's storage disk, for
	// a Panel with WithQueuedCSV, instead of storageDir.
	stored bool
	// values carries the application and other values of the request that
	// queued the import, for the model events of a Resource with a Model.
	values context.Context
	// fkGates are the conditions of the targets of the belongs_to fields, made by the request.
	fkGates []labelGate
	// locale is the language on screen when the import was asked for; the
	// notification and the error rows are written in it.
	locale string
}

func generateImportErrorFilename(slug string, now time.Time) string {
	return fmt.Sprintf("%s-import-errors-%s-%s.csv", sanitizeExportSlug(slug), now.UTC().Format("20060102-150405"), randomHex(16))
}

func parseMappedCSV(res *Resource, reader io.Reader, mapping map[string]string, maxRows int) ([]mappedCSVRow, error) {
	_, rows, err := parseMappedCSVWithHeaders(res, reader, mapping, maxRows)
	return rows, err
}

func parseMappedCSVWithHeaders(res *Resource, reader io.Reader, mapping map[string]string, maxRows int) ([]string, []mappedCSVRow, error) {
	cr := csv.NewReader(reader)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	headers, err := cr.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("empty or unreadable CSV")
	}
	if len(headers) == 0 {
		return nil, nil, fmt.Errorf("missing CSV header row")
	}
	headers[0] = strings.TrimPrefix(headers[0], "\xEF\xBB\xBF")

	cleanHeaders := make([]string, len(headers))
	for i, h := range headers {
		cleanHeaders[i] = strings.TrimSpace(h)
	}

	fields := res.EffectiveFields()
	fieldLookup := make(map[string]string, len(fields)*2)
	for _, f := range fields {
		fieldLookup[strings.ToLower(strings.TrimSpace(f.Name))] = f.Name
		if lbl := strings.ToLower(strings.TrimSpace(f.Label)); lbl != "" {
			fieldLookup[lbl] = f.Name
		}
	}

	colIndexToField := make(map[int]string)
	if len(mapping) > 0 {
		for idx, h := range headers {
			target, ok := mapping[h]
			if !ok {
				target, ok = mapping[cleanHeaders[idx]]
			}
			if !ok {
				continue
			}
			target = strings.TrimSpace(target)
			if target == "" {
				continue
			}
			canonical, known := fieldLookup[strings.ToLower(target)]
			if !known {
				continue
			}
			colIndexToField[idx] = canonical
		}
	} else {
		for idx, h := range cleanHeaders {
			key := strings.ToLower(h)
			if fieldName, ok := fieldLookup[key]; ok {
				colIndexToField[idx] = fieldName
			}
		}
	}

	if len(colIndexToField) == 0 {
		return cleanHeaders, nil, fmt.Errorf("no CSV headers matched resource fields")
	}
	if err := notEditableMapped(fields, colIndexToField); err != nil {
		return cleanHeaders, nil, err
	}

	var rows []mappedCSVRow
	lineNum := 1 // header is line 1
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		lineNum++
		if err != nil {
			continue
		}

		allBlank := true
		for _, cell := range rec {
			if strings.TrimSpace(cell) != "" {
				allBlank = false
				break
			}
		}
		if allBlank {
			continue
		}
		if maxRows > 0 && len(rows) >= maxRows {
			break
		}

		payload := make(map[string]any, len(fields))
		for _, f := range fields {
			if f.Default != nil {
				payload[f.Name] = f.Default
			}
		}
		for idx, fieldName := range colIndexToField {
			if idx < len(rec) {
				cell := strings.TrimSpace(rec[idx])
				if cell != "" {
					payload[fieldName] = cell
				}
			}
		}

		rawCopy := make([]string, len(rec))
		copy(rawCopy, rec)
		rows = append(rows, mappedCSVRow{
			Line:    lineNum,
			Raw:     rawCopy,
			Payload: payload,
		})
	}

	return cleanHeaders, rows, nil
}

func formatFieldErrorsSummary(errs map[string]string) string {
	keys := make([]string, 0, len(errs))
	for k := range errs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %s", k, errs[k]))
	}
	return strings.Join(parts, "; ")
}

func writeImportErrorsCSV(destPath string, headers []string, failed []failedImportRow) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}

	tmpPath := destPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	bw := bufio.NewWriterSize(f, 64*1024)
	if _, err := bw.WriteString("\xEF\xBB\xBF"); err != nil {
		cleanup()
		return err
	}

	cw := csv.NewWriter(bw)
	outHeaders := make([]string, 0, len(headers)+2)
	outHeaders = append(outHeaders, "Line", "Error")
	for _, h := range headers {
		outHeaders = append(outHeaders, neutralizeCSVCell(h))
	}
	if err := cw.Write(outHeaders); err != nil {
		cleanup()
		return err
	}

	rowBuf := make([]string, len(headers)+2)
	for _, fr := range failed {
		rowBuf[0] = strconv.Itoa(fr.Line)
		rowBuf[1] = neutralizeCSVCell(fr.Error)
		for i := range headers {
			if i < len(fr.Raw) {
				rowBuf[i+2] = neutralizeCSVCell(fr.Raw[i])
			} else {
				rowBuf[i+2] = ""
			}
		}
		if err := cw.Write(rowBuf); err != nil {
			cleanup()
			return err
		}
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		cleanup()
		return err
	}
	if err := bw.Flush(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (p *Panel) handleAsyncImportCSV(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsCreate(r) {
		return web.Abort(http.StatusForbidden)
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, asyncImportMaxBodyBytes+1))
	if err != nil {
		return web.JSON(map[string]any{"error": p.tr(r).T("errBodyRead")}).WithStatus(http.StatusBadRequest)
	}
	if len(rawBody) > asyncImportMaxBodyBytes {
		return web.JSON(map[string]any{"error": p.tr(r).T("errCSVTooLarge")}).WithStatus(http.StatusRequestEntityTooLarge)
	}

	var body struct {
		CSV     string            `json:"csv"`
		Mapping map[string]string `json:"mapping"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		return web.JSON(map[string]any{"error": p.tr(r).T("errJSONInvalid")}).WithStatus(http.StatusBadRequest)
	}
	if strings.TrimSpace(body.CSV) == "" {
		return web.JSON(map[string]any{"error": p.tr(r).T("errCSVRequired")}).WithStatus(http.StatusUnprocessableEntity)
	}

	mappingCopy := make(map[string]string, len(body.Mapping))
	for k, v := range body.Mapping {
		mappingCopy[k] = v
	}

	tCol, tVal, hasTenant := p.tenantScope(r, res)
	if p.queuedCSV {
		if err := p.queueImportCSV(r, res, body.CSV, mappingCopy, tCol, tVal, hasTenant); err != nil {
			return web.Fail(err)
		}
		return p.importQueuedResponse(r)
	}
	job := asyncImportJob{
		res:            res,
		csvText:        body.CSV,
		mapping:        mappingCopy,
		tenantCol:      tCol,
		tenantVal:      tVal,
		hasTenant:      hasTenant,
		recipient:      p.notificationRecipient(r),
		owner:          p.requestOwner(r),
		conn:           db.From(r),
		storageDir:     exportStorageDir(),
		dispatchEvents: res.ImportDispatchesEvents,
		values:         p.withRequestTenant(context.WithoutCancel(r.Context()), r),
		fkGates:        p.importGatesOf(r, res),
		locale:         p.localeOf(r),
	}

	run := func(bgCtx context.Context) {
		_ = p.runAsyncImport(bgCtx, job)
	}
	if p.AsyncRunner != nil {
		p.AsyncRunner(context.Background(), run)
	} else {
		select {
		case asyncCSVSlots <- struct{}{}:
		default:
			return web.JSON(map[string]any{"error": "Too many background CSV jobs running; please retry shortly."}).WithStatus(http.StatusTooManyRequests)
		}
		go func() {
			defer func() { <-asyncCSVSlots }()
			sweepStaleLocalExports(job.storageDir, 24*time.Hour)
			bgCtx, cancel := context.WithTimeout(context.Background(), asyncImportTimeout)
			defer cancel()
			run(bgCtx)
		}()
	}

	return p.importQueuedResponse(r)
}

func (p *Panel) importQueuedResponse(r *web.Request) *web.Response {
	return web.JSON(map[string]any{
		"ok":      true,
		"message": p.tr(r).T("importQueuedFlash"),
	}).WithStatus(http.StatusAccepted)
}

// runAsyncImport runs the import and tells the recipient how it went. It
// returns the error that stopped the import (nothing was imported), so a queued
// job can fail; a rejected row is not an error, and neither is a notification
// that cannot be stored after the commit.
func (p *Panel) runAsyncImport(bgCtx context.Context, job asyncImportJob) error {
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	if job.hasTenant && job.tenantCol != "" {
		bgCtx = withQueuedTenant(bgCtx, job.tenantCol, job.tenantVal)
	}

	t := p.trIn(job.locale)
	failedTitle := t.T("notifyImportFailed", "label", t.L(job.res.Label))
	notify := func(n *Notification) {
		notifyCtx := bgCtx
		var cancel context.CancelFunc
		if notifyCtx.Err() != nil {
			notifyCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
		}
		if err := sendNotificationWithDB(notifyCtx, job.conn, n, job.recipient); err != nil {
			slog.ErrorContext(notifyCtx, "asaka: could not store the notification of a CSV import", "error", err)
		}
	}

	if job.conn == nil {
		notify(Notify(failedTitle).
			Danger().
			WithBody(t.T("notifyImportNoDB")))
		return errors.New("asaka: CSV import: database connection unavailable")
	}

	headers, rows, err := parseMappedCSVWithHeaders(job.res, strings.NewReader(job.csvText), job.mapping, asyncImportMaxRows)
	if err != nil {
		notify(Notify(failedTitle).
			Danger().
			WithBody(t.T("notifyImportParse", "error", err)))
		return fmt.Errorf("asaka: CSV import: could not parse CSV: %w", err)
	}

	imported := 0
	var failedRows []failedImportRow

	if len(rows) > 0 && job.res.Model != nil {
		var err error
		imported, failedRows, err = p.importModelAsync(bgCtx, job, rows)
		if err != nil {
			notify(Notify(failedTitle).
				Danger().
				WithBody(t.T("notifyImportCommit", "error", err)))
			return fmt.Errorf("asaka: CSV import: could not commit import transaction: %w", err)
		}
	} else if len(rows) > 0 {
		tx, err := job.conn.Begin(bgCtx)
		if err != nil {
			notify(Notify(failedTitle).
				Danger().
				WithBody(t.T("notifyImportBegin", "error", err)))
			return fmt.Errorf("asaka: CSV import: could not start transaction: %w", err)
		}
		committed := false
		defer func() {
			if !committed {
				_ = tx.Rollback(bgCtx)
			}
		}()
		fkKeys := newJobFKCache(job.fkGates)

		for _, row := range rows {
			if bgCtx.Err() != nil {
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: t.T("importTimedOut"),
					Raw:   row.Raw,
				})
				continue
			}

			payload := row.Payload
			if job.res.Hooks.BeforeCreate != nil {
				var hookErr error
				payload, hookErr = job.res.Hooks.BeforeCreate(bgCtx, payload)
				if hookErr != nil {
					failedRows = append(failedRows, failedImportRow{
						Line:  row.Line,
						Error: hookErr.Error(),
						Raw:   row.Raw,
					})
					continue
				}
			}

			cols, placeholders, vals, fieldErrs := extractFieldValuesIn(p.trIn(job.locale), job.res, payload, "create")
			if len(fieldErrs) > 0 {
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: formatFieldErrorsSummary(fieldErrs),
					Raw:   row.Raw,
				})
				continue
			}

			sp, err := tx.Begin(bgCtx)
			if err != nil {
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: err.Error(),
					Raw:   row.Raw,
				})
				continue
			}

			if uniqueErrs, err := p.checkUniqueFieldsCached(bgCtx, sp, job.res, cols, vals, 0, fkKeys); err != nil {
				_ = sp.Rollback(bgCtx)
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: err.Error(),
					Raw:   row.Raw,
				})
				continue
			} else if len(uniqueErrs) > 0 {
				_ = sp.Rollback(bgCtx)
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: formatFieldErrorsSummary(uniqueErrs),
					Raw:   row.Raw,
				})
				continue
			}

			if job.hasTenant && job.tenantCol != "" {
				cols, placeholders, vals = pinColumn(quoteIdent(job.tenantCol), job.tenantVal, cols, placeholders, vals)
			}

			now := time.Now()
			cols = append(cols, `"created_at"`, `"updated_at"`)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)+1), fmt.Sprintf("$%d", len(vals)+2))
			vals = append(vals, now, now)

			sqlStr := fmt.Sprintf(
				`INSERT INTO %s (%s) VALUES (%s)`,
				quoteIdent(job.res.Table), strings.Join(cols, ", "), strings.Join(placeholders, ", "),
			)
			insertedID, err := insertReturningID(bgCtx, sp, dialectOf(sp), sqlStr, vals...)
			if err != nil {
				_ = sp.Rollback(bgCtx)
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: err.Error(),
					Raw:   row.Raw,
				})
				continue
			}
			if err := sp.Commit(bgCtx); err != nil {
				_ = sp.Rollback(bgCtx)
				failedRows = append(failedRows, failedImportRow{
					Line:  row.Line,
					Error: err.Error(),
					Raw:   row.Raw,
				})
				continue
			}

			if job.res.Hooks.AfterCreate != nil {
				_ = job.res.Hooks.AfterCreate(bgCtx, insertedID, payload)
			}
			imported++
		}

		if err := tx.Commit(bgCtx); err != nil {
			notify(Notify(failedTitle).
				Danger().
				WithBody(t.T("notifyImportCommit", "error", err)))
			return fmt.Errorf("asaka: CSV import: could not commit import transaction: %w", err)
		}
		committed = true
	}

	p.recordActivity(job.conn.Context(bgCtx), job.res.Slug, nil, "import_csv", fmt.Sprintf("Imported %d rows (%d skipped)", imported, len(failedRows)))

	errorFile := ""
	if len(failedRows) > 0 {
		destDir := job.storageDir
		if destDir == "" {
			destDir = exportStorageDir()
		}
		if job.stored {
			errorFile = saveStoredImportErrors(bgCtx, job, headers, failedRows)
		} else {
			errorFile = saveImportErrors(destDir, job, headers, failedRows)
		}
	}

	notif := Notify(t.T("notifyImportComplete", "label", t.L(job.res.Label))).
		WithBody(t.T("notifyImportCounts", "imported", imported, "failed", len(failedRows)))
	if errorFile != "" {
		notif.Warning().WithAction(t.T("notifyDownloadErrors"), fmt.Sprintf("%s/exports/%s", p.Prefix, errorFile), true)
	} else if len(failedRows) > 0 {
		notif.Warning()
	} else {
		notif.Success()
	}
	notify(notif)
	return nil
}

// saveImportErrors writes the error-row CSV with an owner sidecar, because it is
// served by the same owner-checked route as exports. It returns "" on failure.
func saveImportErrors(dir string, job asyncImportJob, headers []string, failedRows []failedImportRow) string {
	name := generateImportErrorFilename(job.res.Slug, time.Now())
	rec := importErrorsOwner(job)
	if err := writeExportOwner(dir, name, rec); err != nil {
		return ""
	}
	if err := writeImportErrorsCSV(filepath.Join(dir, name), headers, failedRows); err != nil {
		return ""
	}
	return name
}

func importErrorsOwner(job asyncImportJob) exportOwnerRecord {
	rec := exportOwnerRecord{Owner: job.owner}
	if job.hasTenant {
		rec.HasTenant = true
		rec.Tenant = fmt.Sprintf("%v", job.tenantVal)
	}
	return rec
}

// saveStoredImportErrors is saveImportErrors for the storage disk.
func saveStoredImportErrors(ctx context.Context, job asyncImportJob, headers []string, failedRows []failedImportRow) string {
	name := generateImportErrorFilename(job.res.Slug, time.Now())
	err := storeExportFile(ctx, name, importErrorsOwner(job), func(path string) error {
		return writeImportErrorsCSV(path, headers, failedRows)
	})
	if err != nil {
		return ""
	}
	return name
}

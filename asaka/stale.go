package asaka

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

// This file holds the stale-data check (v0.25). The edit page hands out the
// version of the record that it shows; a save that carries an older version is
// refused with a 409 instead of overwriting what someone else saved. A version
// is a hash of the whole row, read the same way that a save reads it, so a save
// compares what it is about to overwrite and not a timestamp.

// staleMessage is the English of the "stale" text; staleResponse writes it in the language on screen.
const staleMessage = "Someone else changed this record after you opened it."

// staleChange is one field that differs from what the form opened with.
type staleChange struct {
	Field   string `json:"field"`
	Label   string `json:"label"`
	Current any    `json:"current"`
}

// staleError is returned from inside a save's transaction when the row is no
// longer the one that the form was opened on. It rolls the transaction back.
type staleError struct {
	version string
	changed []staleChange
}

func (e *staleError) Error() string { return staleMessage }

func isNotFound(err error) bool {
	var nf *db.NotFoundError
	return errors.As(err, &nf)
}

// errRecordGone is returned from inside a save's transaction when the row is
// not there (or not in the tenant) any more.
var errRecordGone = errors.New("asaka: the record is gone")

func staleResponse(t translator, e *staleError) *web.Response {
	changed := make([]staleChange, 0, len(e.changed))
	for _, c := range e.changed {
		c.Label = t.L(c.Label)
		changed = append(changed, c)
	}
	return web.JSON(map[string]any{
		"code":    "stale",
		"message": t.T("stale"),
		"version": e.version,
		"changed": changed,
	}).WithStatus(http.StatusConflict)
}

// versionGuard runs inside a Model write's transaction, after the row is
// locked and read and before anything is written. A non-nil error stops the write.
type versionGuard func(ctx context.Context, version string) error

// saveMeta is what a form adds to its body besides the fields.
type saveMeta struct {
	version string
	// original holds the form's values when it opened. They only name the
	// changed fields in a 409; the decision never looks at them.
	original map[string]any
	client   string
	// section names the Section of the form that a save of one section
	// writes (v0.27); "" is a save of the whole form.
	section     string
	sectionSent bool
}

// takeSaveMeta removes the keys of the check from a form body, so that hooks
// and the field extraction never see them.
func takeSaveMeta(payload map[string]any) saveMeta {
	var m saveMeta
	if v, ok := payload["_version"].(string); ok {
		m.version = v
	}
	m.original, _ = payload["_original"].(map[string]any)
	if v, ok := payload["_client"].(string); ok {
		m.client = v
	}
	if v, ok := payload["_section"].(string); ok {
		m.section = v
	}
	_, m.sectionSent = payload["_section"]
	delete(payload, "_section")
	delete(payload, "_version")
	delete(payload, "_original")
	delete(payload, "_client")
	return m
}

// checks reports whether a save of res must compare versions.
func (m saveMeta) checks(res *Resource) bool {
	return m.version != "" && !res.LastWriteWins
}

// hashRow is the version of a row: an HMAC-SHA256 of its columns in key order
// (the first 16 bytes, in hex), keyed with the application's key so that a
// column of little entropy that the page does not show (BeforeFill may hide it)
// cannot be guessed from a version. Without a key in ctx it is a plain
// SHA-256. A text and the same bytes hash alike, and bytes are hashed as they
// are. The internal __ap columns of a ModelPolicy are left out, and so are the
// columns in skip: the ones that VisibleFor hides from the user, whose changes
// the user could otherwise tell by a version that moved. Changing
// APP_KEY changes every version, so a form opened before the change is
// refused once.
func hashRow(ctx context.Context, row map[string]any, skip map[string]bool) string {
	var mac hash.Hash
	if key := appKey(ctx); key != nil {
		mac = hmac.New(sha256.New, append([]byte("asaka:record-version:"), key...))
	} else {
		mac = sha256.New()
	}
	keys := make([]string, 0, len(row))
	for k := range row {
		if !strings.HasPrefix(k, policyAlias) && !skip[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	put := func(tag byte, b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		mac.Write([]byte{tag})
		mac.Write(n[:])
		mac.Write(b)
	}
	for _, k := range keys {
		put('k', []byte(k))
		switch v := row[k].(type) {
		case nil:
			put('n', nil)
		case string:
			put('s', []byte(v))
		case []byte:
			put('s', v)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				raw = []byte(fmt.Sprint(v))
			}
			put('j', raw)
		}
	}
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// appKey is the application's current encryption key, or nil when ctx has none
// (crypt.From panics for a context that is not the application's).
func appKey(ctx context.Context) (key []byte) {
	defer func() {
		if recover() != nil {
			key = nil
		}
	}()
	enc, err := crypt.From(ctx)
	if err != nil || len(enc.Keys()) == 0 {
		return nil
	}
	return enc.Keys()[0]
}

// tenantCond is the tenant predicate of a request, resolved once before a
// transaction starts: inside it the context is not the request any more.
type tenantCond struct {
	column string
	value  any
	ok     bool
	// scope is the Scope of the Resource's ModelPolicy, built from the
	// request; nil when there is none.
	scope *readScope
	// deny reads no row: the tenant is not known.
	deny bool
}

func (p *Panel) tenantCondOf(r *web.Request, res *Resource) tenantCond {
	col, val, mode := p.tenantState(r, res)
	return tenantCond{col, val, mode == tenantOn, p.readScopeOf(r, res), mode == tenantUnresolved}
}

// readRecordRow reads the whole row of a record the way a save reads it: every
// column of the table, in the tenant tc. lock asks the database to hold the row
// until the transaction ends (PostgreSQL and MySQL: FOR UPDATE). SQLite has no
// row locks; the framework's driver opens every transaction with BEGIN
// IMMEDIATE, so two saves already run one after the other.
func (p *Panel) readRecordRow(ctx context.Context, tc tenantCond, res *Resource, key any, lock bool) (map[string]any, error) {
	conn := db.From(ctx)
	whereParts := []string{`base."id" = $1`}
	args := []any{sqlKey(key)}
	if tc.ok {
		whereParts = append(whereParts, fmt.Sprintf(`base.%s = $2`, quoteIdent(tc.column)))
		args = append(args, tc.value)
	}
	if tc.deny {
		whereParts = append(whereParts, "1 = 0")
	}
	if tc.scope != nil {
		whereParts, args, _ = appendScopeCond(ctx, tc.scope, res, "base", whereParts, args, len(args)+1)
	}
	q := fmt.Sprintf(`SELECT base.* FROM %s AS base WHERE %s LIMIT 1`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
	if lock && dialectOf(conn) != DialectSQLite {
		q += " FOR UPDATE"
	}
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	rows, err := queryRowsAsMaps(ctx, conn, q, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// recordVersion is the version that a form opened on key would carry, or ""
// when the Resource turns the check off or the record is not there.
func (p *Panel) recordVersion(r *web.Request, res *Resource, key any) (string, error) {
	if res.LastWriteWins {
		return "", nil
	}
	if res.Model != nil {
		v, err := res.Model.version(r, key, p.modelScope(r, res))
		if isNotFound(err) {
			return "", nil
		}
		return v, err
	}
	row, err := p.readRecordRow(r, p.tenantCondOf(r, res), res, key, false)
	if err != nil || row == nil {
		return "", err
	}
	return hashRow(r, row, res.hiddenFields), nil
}

// precheckVersion refuses a save early, before any hook runs, when its version
// is already out of date. It is not the decision: the transaction compares
// again with the row locked. It answers 404 for a record that the tenant does not have.
func (p *Panel) precheckVersion(r *web.Request, res *Resource, key any, meta saveMeta) *web.Response {
	if !meta.checks(res) {
		return nil
	}
	row, err := p.readRecordRow(r, p.tenantCondOf(r, res), res, key, false)
	if err != nil {
		return web.Fail(err)
	}
	if row == nil {
		return web.Abort(http.StatusNotFound)
	}
	version := hashRow(r, row, res.hiddenFields)
	if res.Model != nil {
		if version, err = res.Model.version(r, key, p.modelScope(r, res)); err != nil {
			if isNotFound(err) {
				return web.Abort(http.StatusNotFound)
			}
			return web.Fail(err)
		}
	}
	if version == meta.version {
		return nil
	}
	return staleResponse(p.tr(r), p.newStale(res, version, row, meta.original))
}

// newStale builds the 409 for row, the record as it is now.
func (p *Panel) newStale(res *Resource, version string, row map[string]any, original map[string]any) *staleError {
	e := &staleError{version: version}
	for _, f := range res.EffectiveFields() {
		if !f.showsOnEdit() {
			continue
		}
		was, ok := original[f.Name]
		now, inRow := row[f.Name]
		if !ok || !inRow {
			continue
		}
		if !sameCell(was, now) {
			e.changed = append(e.changed, staleChange{Field: f.Name, Label: f.Label, Current: f.displayed(now)})
		}
	}
	return e
}

// showsOnEdit reports whether the edit form shows the field's value. A 409
// never tells the current value of a password or a hidden field.
func (f Field) showsOnEdit() bool {
	return f.Type != "password" && f.Type != "hidden" && f.HiddenOn != "edit"
}

// displayed is a value as the 409 shows it: the label of the option that a
// select, a radio or a toggle-buttons field stored, and the value itself for
// anything else (a belongs_to field shows its id: the label would cost a query).
func (f Field) displayed(v any) any {
	for _, o := range f.Options {
		if sameCell(o.Value, v) {
			return o.Label
		}
	}
	return jsonSafe(v)
}

// cellStale compares what an inline edit expected with the row as it is now.
func (p *Panel) cellStale(res *Resource, field string, expected any, version string, row map[string]any) *staleError {
	current, ok := row[field]
	if !ok || sameCell(expected, current) {
		return nil
	}
	label, shown := field, jsonSafe(current)
	for _, f := range res.EffectiveFields() {
		if f.Name == field {
			label, shown = f.Label, f.displayed(current)
		}
	}
	return &staleError{version: version, changed: []staleChange{{Field: field, Label: label, Current: shown}}}
}

// sameCell compares a value that a page showed with the one in the database. A
// number may come back as text (decimals), an empty value as null, a boolean
// as true, "true", "1" or 1 (by driver and column), and a JSON column as text
// or as decoded values; the two are brought to one form first.
func sameCell(a, b any) bool {
	na, nb := normalizeCell(a), normalizeCell(b)
	if na == nb {
		return true
	}
	fa, errA := strconv.ParseFloat(na, 64)
	fb, errB := strconv.ParseFloat(nb, 64)
	_, aIsText := a.(string)
	_, bIsText := b.(string)
	// Two texts are equal only when they are the same text ("007" is not "7").
	return errA == nil && errB == nil && !(aIsText && bIsText) && fa == fb
}

// decodedJSON decodes the text of a JSON object or array, and returns any
// other value as it is.
func decodedJSON(v any) any {
	var raw []byte
	switch x := v.(type) {
	case string:
		raw = []byte(strings.TrimSpace(x))
	case []byte:
		raw = bytes.TrimSpace(x)
	default:
		return v
	}
	if len(raw) < 2 || (raw[0] != '[' && raw[0] != '{') {
		return v
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

func normalizeCell(v any) string {
	switch x := decodedJSON(v).(type) {
	case nil:
		return ""
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true":
			return "1"
		case "false":
			return "0"
		}
		return strings.TrimSpace(x)
	case []byte:
		return strings.TrimSpace(string(x))
	case bool:
		if x {
			return "1"
		}
		return "0"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case int:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(raw)
	}
}

// --- Telling the other editors ---------------------------------------------

// recordEvent says that a record was saved: which one, and its new version.
type recordEvent struct {
	Resource string `json:"resource"`
	Key      string `json:"key"`
	Version  string `json:"version"`
	// Client is the per-tab id that the saving page sent, so that the tab that
	// saved does not show a banner for its own save.
	Client string `json:"client,omitempty"`
}

type recordSub struct {
	resource, key string
	tenant        string
	scoped        bool
}

// recordHub hands saves to the edit pages that listen for them. It lives in
// the process: with several servers a page hears only the saves of its own
// server, and the 409 of a save is what covers the rest.
type recordHub struct {
	mu   sync.RWMutex
	subs map[chan recordEvent]recordSub
}

var defaultRecordHub = &recordHub{subs: map[chan recordEvent]recordSub{}}

func (h *recordHub) subscribe(resource, key string, tenant any, scoped bool) (<-chan recordEvent, func()) {
	ch := make(chan recordEvent, 8)
	sub := recordSub{resource: resource, key: key, scoped: scoped}
	if scoped {
		sub.tenant = fmt.Sprint(tenant)
	}
	h.mu.Lock()
	h.subs[ch] = sub
	h.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			close(ch)
			h.mu.Unlock()
		})
	}
}

func (h *recordHub) listening(resource, key string, tenant any, scoped bool) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, sub := range h.subs {
		if sub.matches(resource, key, tenant, scoped) {
			return true
		}
	}
	return false
}

func (s recordSub) matches(resource, key string, tenant any, scoped bool) bool {
	if s.resource != resource || s.key != key || s.scoped != scoped {
		return false
	}
	return !scoped || s.tenant == fmt.Sprint(tenant)
}

func (h *recordHub) publish(ev recordEvent, tenant any, scoped bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch, sub := range h.subs {
		if sub.matches(ev.Resource, ev.Key, tenant, scoped) {
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// publishSaved tells the pages that edit the record that it was saved. It does
// nothing when no page listens, so the version is not read for nobody.
func (p *Panel) publishSaved(r *web.Request, res *Resource, key any, client string) {
	_, tenant, scoped := p.tenantScope(r, res)
	skey := fmt.Sprint(sqlKey(key))
	var version string
	versionLoaded := false
	if defaultRecordHub.listening(res.Slug, skey, tenant, scoped) {
		version, _ = p.recordVersion(r, res, key)
		versionLoaded = true
		defaultRecordHub.publish(recordEvent{Resource: res.Slug, Key: skey, Version: version, Client: client}, tenant, scoped)
	}
	if p.hasCollaboration() {
		tenantStr, tenantKind, hasTenant, err := p.collabTenantEncoding(r, res)
		if err == nil {
			canonical := res.Slug + "/" + skey
			scopeKey := collabScopeKeyOf(p.idKey(), canonical, tenantStr, tenantKind, hasTenant)
			defaultCollabDocHub.markScopeSaved(scopeKey, time.Now())
			if !versionLoaded {
				version, _ = p.recordVersion(r, res, key)
			}
			ev := recordEvent{Resource: res.Slug, Key: skey, Version: version, Client: client}
			defaultCollabStreamHub.publish(scopeKey, "collab-saved", func(collabSSESub) (any, bool) {
				return ev, true
			})
		}
	}
}

// recordWatch is a record that the notifications stream was asked to report on.
type recordWatch struct {
	resource, key string
	tenant        any
	scoped        bool
}

// watchFromRequest reads ?watch=<slug>/<id> of the notifications stream. A
// watch that cannot be served (a malformed value, an unknown Resource, a record
// the user may not edit, one that is not in the user's tenant or not there) is
// ignored, and the stream goes on with the bell's notifications alone: the
// answer must not tell which of those it was.
func (p *Panel) watchFromRequest(r *web.Request) *recordWatch {
	raw := r.URL.Query().Get("watch")
	if raw == "" {
		return nil
	}
	slug, id, ok := strings.Cut(raw, "/")
	if !ok {
		return nil
	}
	var res *Resource
	for _, candidate := range p.Resources {
		if candidate != nil && candidate.Slug == slug {
			res = candidate
			break
		}
	}
	if res == nil || res.LastWriteWins || !res.Policy.AllowsView(r) || !res.Policy.AllowsUpdate(r) {
		return nil
	}
	key, ok := res.routeKey(id)
	if !ok {
		return nil
	}
	record, err := p.fetchRecordByID(r, res, key, res.SoftDeletes)
	if err != nil || record == nil || !res.Policy.AllowsUpdateRecord(r, record) {
		return nil
	}
	_, tenant, scoped := p.tenantScope(r, res)
	return &recordWatch{resource: res.Slug, key: fmt.Sprint(sqlKey(key)), tenant: tenant, scoped: scoped}
}

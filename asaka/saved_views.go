package asaka

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// SavedViewsConfig enables named list states. Owner overrides only the saved
// view identity; notifications and background actions keep their own identity.
type SavedViewsConfig struct {
	Enabled bool
	Owner   func(*web.Request) string
}

func (p *Panel) WithSavedViews(cfg SavedViewsConfig) *Panel { p.savedViews = cfg; return p }

func savedViewsDDL(d Dialect) []string {
	q := d.RewriteSQL(`CREATE TABLE IF NOT EXISTS "asaka_saved_views" (
 "id" BIGSERIAL PRIMARY KEY, "panel" VARCHAR(191) NOT NULL, "resource" VARCHAR(191) NOT NULL,
 "owner" TEXT NOT NULL, "tenant" TEXT NULL, "tenant_kind" VARCHAR(16) NOT NULL,
 "name" VARCHAR(100) NOT NULL, "shared" BOOLEAN NOT NULL, "is_default" BOOLEAN NOT NULL,
 "query" TEXT NOT NULL, "hidden_columns" TEXT NOT NULL,
 "created_at" TIMESTAMPTZ NOT NULL, "updated_at" TIMESTAMPTZ NOT NULL)`)
	if d.IsMySQL() {
		q = strings.ReplaceAll(q, " TEXT", " LONGTEXT")
	}
	return []string{q}
}

// Serializes validation and writes in this process, including runtime DDL.
var savedViewsMu sync.Mutex

// ensureSavedViews probes without savedViewsMu, so opening a list does not
// wait on other requests; the lock is taken only to create the table.
func ensureSavedViews(ctx context.Context) error {
	if ok, err := savedViewsExist(ctx); ok || err != nil {
		return err
	}
	savedViewsMu.Lock()
	defer savedViewsMu.Unlock()
	if ok, err := savedViewsExist(ctx); ok || err != nil {
		return err
	}
	for _, q := range savedViewsDDL(dialectOf(db.From(ctx))) {
		if _, err := db.From(ctx).ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func savedViewsExist(ctx context.Context) (bool, error) {
	conn := db.From(ctx)
	// PostgreSQL must not probe a missing table in a transaction.
	if dialectOf(conn) == DialectPostgres {
		var name sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_saved_views')`).Scan(&name)
		return name.Valid, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM asaka_saved_views WHERE 1=0`)
	if err != nil {
		return false, nil
	}
	return true, rows.Close()
}

type savedView struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	Shared        bool              `json:"shared"`
	IsDefault     bool              `json:"is_default"`
	Mine          bool              `json:"mine"`
	Query         map[string]string `json:"query"`
	HiddenColumns []string          `json:"hidden_columns"`
	URL           string            `json:"url"`
	owner         string
}

type savedViewScope struct {
	owner, tenant, kind string
	hasTenant           bool
}

func (p *Panel) savedViewScope(r *web.Request) (s savedViewScope, err error) {
	s.owner, _, s.hasTenant = p.jobViewer(r)
	if p.savedViews.Owner != nil {
		s.owner = p.savedViews.Owner(r)
	}
	if s.hasTenant {
		_, val, _ := p.tenantScope(r, nil)
		s.tenant, s.kind, err = encodeTenant(val)
	}
	return
}
func (p *Panel) savedViewWhere(res *Resource, s savedViewScope) (string, []any) {
	args := []any{p.Prefix, res.Slug}
	where := `"panel"=$1 AND "resource"=$2`
	if s.hasTenant {
		where += ` AND "tenant"=$3 AND "tenant_kind"=$4`
		args = append(args, s.tenant, s.kind)
	} else {
		where += ` AND "tenant" IS NULL AND "tenant_kind"=''`
	}
	return where, args
}

// Only names read by the list handler survive, also when reading an older view
// after an application's Resource definition has changed.
func sanitizeSavedView(res *Resource, query map[string]string, hidden []string) (map[string]string, []string) {
	allowed := map[string]bool{"search": true, "dir": true, "per_page": true}
	for _, f := range res.EffectiveFilters() {
		key := "filter_" + f.Name
		switch f.Type {
		case "date_range":
			allowed[key+"_from"], allowed[key+"_to"] = true, true
		case "number_range":
			allowed[key+"_min"], allowed[key+"_max"] = true, true
		default:
			allowed[key] = true
		}
	}
	for _, c := range res.Columns {
		if c.Sortable && c.Name == query["sort"] {
			allowed["sort"] = true
		}
	}
	// id is explicitly accepted by handleIndex even without a column definition.
	if query["sort"] == "id" {
		allowed["sort"] = true
	}
	for _, t := range res.Tabs {
		if t.Key == query["tab"] {
			allowed["tab"] = true
		}
	}
	for _, g := range res.Groups {
		if g.Column == query["group"] {
			allowed["group"] = true
		}
	}
	out := map[string]string{}
	for k, v := range query {
		if allowed[k] {
			out[k] = v
		}
	}
	cols := []string{}
	seen := map[string]bool{}
	for _, name := range hidden {
		for _, c := range res.Columns {
			if c.Toggleable && c.Name == name && !seen[name] {
				cols = append(cols, name)
				seen[name] = true
			}
		}
	}
	return out, cols
}

func (p *Panel) readSavedViews(ctx context.Context, res *Resource, s savedViewScope) ([]savedView, error) {
	where, args := p.savedViewWhere(res, s)
	q, args := p.Dialect.RewriteSQLWithArgs(`SELECT "id", "name", "shared", "is_default", "owner", "query", "hidden_columns" FROM "asaka_saved_views" WHERE `+where, args...)
	rows, err := db.From(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []savedView{}
	for rows.Next() {
		var v savedView
		var query, hidden string
		if err := rows.Scan(&v.ID, &v.Name, &v.Shared, &v.IsDefault, &v.owner, &query, &hidden); err != nil {
			return nil, err
		}
		v.Mine = v.owner == s.owner
		if !v.Mine && !v.Shared {
			continue
		}
		// Another user's default is theirs alone.
		if !v.Mine {
			v.IsDefault = false
		}
		// A row that does not decode is skipped, so it cannot hide the others.
		if json.Unmarshal([]byte(query), &v.Query) != nil || json.Unmarshal([]byte(hidden), &v.HiddenColumns) != nil {
			continue
		}
		v.Query, v.HiddenColumns = sanitizeSavedView(res, v.Query, v.HiddenColumns)
		values := url.Values{}
		for k, val := range v.Query {
			values.Set(k, val)
		}
		values.Set("view", strconv.FormatInt(v.ID, 10))
		v.URL = p.Prefix + "/" + res.Slug + "?" + values.Encode()
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Mine != out[j].Mine {
			return out[i].Mine
		}
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out, rows.Err()
}
func (p *Panel) listSavedViews(r *web.Request, res *Resource) ([]savedView, error) {
	s, err := p.savedViewScope(r)
	if err != nil {
		return nil, err
	}
	if s.owner == "" && p.hasNotificationAccounts() || p.tenantUnknown(r, res) {
		return []savedView{}, nil
	}
	if err := ensureSavedViews(r); err != nil {
		return nil, err
	}
	return p.readSavedViews(r, res, s)
}

func (p *Panel) handleSavedViews(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	if r.Method == http.MethodGet {
		views, err := p.listSavedViews(r, res)
		if err != nil {
			return web.Fail(err)
		}
		return web.JSON(views)
	}
	s, err := p.savedViewScope(r)
	if err != nil {
		return web.Fail(err)
	}
	if s.owner == "" && p.hasNotificationAccounts() || p.tenantUnknown(r, res) {
		return web.Abort(http.StatusForbidden)
	}
	if err := ensureSavedViews(r); err != nil {
		return web.Fail(err)
	}
	savedViewsMu.Lock()
	defer savedViewsMu.Unlock()
	id := int64(0)
	if r.Method != http.MethodPost {
		id, err = strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			return web.Abort(http.StatusNotFound)
		}
		where, args := p.savedViewWhere(res, s)
		args = append(args, id)
		q, args := p.Dialect.RewriteSQLWithArgs(`SELECT "owner" FROM "asaka_saved_views" WHERE `+where+` AND "id"=$`+strconv.Itoa(len(args)), args...)
		var owner string
		err = db.From(r).QueryRowContext(r, q, args...).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return web.Abort(http.StatusNotFound)
		}
		if err != nil {
			return web.Fail(err)
		}
		if owner != s.owner {
			return web.Abort(http.StatusForbidden)
		}
	}
	if r.Method == http.MethodDelete {
		q, args := p.Dialect.RewriteSQLWithArgs(`DELETE FROM "asaka_saved_views" WHERE "id"=$1`, id)
		if _, err := db.From(r).ExecContext(r, q, args...); err != nil {
			return web.Fail(err)
		}
		return web.JSON(nil).WithStatus(http.StatusNoContent)
	}
	var body struct {
		Name          string            `json:"name"`
		Shared        bool              `json:"shared"`
		IsDefault     bool              `json:"is_default"`
		Query         map[string]string `json:"query"`
		HiddenColumns []string          `json:"hidden_columns"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		return web.JSON(map[string]any{"errors": map[string]string{"query": p.tr(r).T("errJSONInvalid")}}).WithStatus(422)
	}
	body.Name = strings.TrimSpace(body.Name)
	validation := map[string]string{}
	if n := utf8.RuneCountInString(body.Name); n < 1 || n > 100 {
		validation["name"] = p.tr(r).T("savedViewNameLength")
	}
	body.Query, body.HiddenColumns = sanitizeSavedView(res, body.Query, body.HiddenColumns)
	write := func(ctx context.Context) error {
		conn := db.From(ctx)
		// Serialize validation and default switching across application processes.
		// These infrequent writes lock the table; no extra identity/lock table is needed.
		if p.Dialect.Normalized() == DialectPostgres {
			if _, err := conn.ExecContext(ctx, `LOCK TABLE "asaka_saved_views" IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return err
			}
		} else if p.Dialect.IsMySQL() {
			rows, err := conn.QueryContext(ctx, "SELECT id FROM asaka_saved_views FOR UPDATE")
			if err != nil {
				return err
			}
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		where, args := p.savedViewWhere(res, s)
		args = append(args, s.owner)
		where += ` AND "owner"=$` + strconv.Itoa(len(args))
		q, a := p.Dialect.RewriteSQLWithArgs(`SELECT "id", "name" FROM "asaka_saved_views" WHERE `+where, args...)
		rows, err := conn.QueryContext(ctx, q, a...)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var existingID int64
			var name string
			if err := rows.Scan(&existingID, &name); err != nil {
				rows.Close()
				return err
			}
			count++
			if name == body.Name && existingID != id {
				validation["name"] = p.tr(r).T("savedViewNameUnique")
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if id == 0 && count >= 50 {
			validation["name"] = p.tr(r).T("savedViewLimit")
		}
		if len(validation) > 0 {
			return errors.New("saved view validation")
		}
		if body.IsDefault {
			q, a = p.Dialect.RewriteSQLWithArgs(`UPDATE "asaka_saved_views" SET "is_default"=FALSE WHERE `+where, args...)
			if _, err := conn.ExecContext(ctx, q, a...); err != nil {
				return err
			}
		}
		query, _ := json.Marshal(body.Query)
		hidden, _ := json.Marshal(body.HiddenColumns)
		now := time.Now().UTC()
		if id == 0 {
			var tenant any
			if s.hasTenant {
				tenant = s.tenant
			}
			id, err = insertReturningID(ctx, conn, p.Dialect, `INSERT INTO "asaka_saved_views" ("panel","resource","owner","tenant","tenant_kind","name","shared","is_default","query","hidden_columns","created_at","updated_at") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, p.Prefix, res.Slug, s.owner, tenant, s.kind, body.Name, body.Shared, body.IsDefault, string(query), string(hidden), now, now)
			return err
		}
		q, a = p.Dialect.RewriteSQLWithArgs(`UPDATE "asaka_saved_views" SET "name"=$1,"shared"=$2,"is_default"=$3,"query"=$4,"hidden_columns"=$5,"updated_at"=$6 WHERE "id"=$7`, body.Name, body.Shared, body.IsDefault, string(query), string(hidden), now, id)
		_, err = conn.ExecContext(ctx, q, a...)
		return err
	}
	// Two processes saving into an empty MySQL table can deadlock on the gap
	// locks of the FOR UPDATE above; MySQL rolls one back, so it is run again.
	for attempt := 1; ; attempt++ {
		err = db.Transaction(r, write)
		if attempt == 3 || !p.Dialect.IsMySQL() || err == nil || !strings.Contains(err.Error(), "Deadlock found") {
			break
		}
	}
	if len(validation) > 0 {
		return web.JSON(map[string]any{"errors": validation}).WithStatus(422)
	}
	if err != nil {
		return web.Fail(err)
	}
	views, err := p.readSavedViews(r, res, s)
	if err != nil {
		return web.Fail(err)
	}
	for _, v := range views {
		if v.ID == id {
			status := http.StatusOK
			if r.Method == http.MethodPost {
				status = http.StatusCreated
			}
			return web.JSON(v).WithStatus(status)
		}
	}
	return web.Abort(http.StatusNotFound)
}

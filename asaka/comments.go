package asaka

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

const maxCommentRunes = 4000

// Comment is one comment attached to a resource record or custom page.
type Comment struct {
	ID           int64  `json:"id"`
	Target       string `json:"target"`
	AuthorID     string `json:"author_id"`
	AuthorName   string `json:"author_name"`
	AuthorAvatar string `json:"author_avatar,omitempty"`
	Body         string `json:"body"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	Edited       bool   `json:"edited"`
	Mine         bool   `json:"mine"`
	CanEdit      bool   `json:"can_edit"`
	CanDelete    bool   `json:"can_delete"`
}

func commentsDDL(d Dialect) []string {
	if d.IsMySQL() {
		return []string{`
			CREATE TABLE IF NOT EXISTS ` + "`asaka_comments`" + ` (
				` + "`id`" + ` BIGINT AUTO_INCREMENT PRIMARY KEY,
				` + "`panel`" + ` VARCHAR(191) NOT NULL,
				` + "`target`" + ` VARCHAR(191) NOT NULL,
				` + "`tenant`" + ` VARCHAR(191) NULL,
				` + "`tenant_kind`" + ` VARCHAR(16) NOT NULL,
				` + "`author_id`" + ` VARCHAR(191) NOT NULL,
				` + "`author_name`" + ` VARCHAR(191) NOT NULL,
				` + "`author_avatar`" + ` LONGTEXT NOT NULL,
				` + "`body`" + ` LONGTEXT NOT NULL,
				` + "`created_at`" + ` DATETIME(6) NOT NULL,
				` + "`updated_at`" + ` DATETIME(6) NOT NULL,
				INDEX ` + "`idx_asaka_comments_target`" + ` (` + "`panel`, `target`, `id`" + `)
			)
		`}
	}
	return []string{
		d.RewriteSQL(`
			CREATE TABLE IF NOT EXISTS "asaka_comments" (
				"id" BIGSERIAL PRIMARY KEY,
				"panel" VARCHAR(191) NOT NULL,
				"target" VARCHAR(191) NOT NULL,
				"tenant" TEXT NULL,
				"tenant_kind" VARCHAR(16) NOT NULL,
				"author_id" VARCHAR(191) NOT NULL,
				"author_name" VARCHAR(191) NOT NULL,
				"author_avatar" TEXT NOT NULL,
				"body" TEXT NOT NULL,
				"created_at" TIMESTAMPTZ NOT NULL,
				"updated_at" TIMESTAMPTZ NOT NULL
			)
		`),
		`CREATE INDEX IF NOT EXISTS "idx_asaka_comments_target" ON "asaka_comments" ("panel", "target", "id")`,
	}
}

var commentsMu sync.Mutex

func commentsTableExists(ctx context.Context, conn *db.DB, d Dialect) (bool, error) {
	if d == DialectPostgres {
		var name sql.NullString
		err := conn.QueryRowContext(ctx, `SELECT to_regclass('asaka_comments')`).Scan(&name)
		return name.Valid, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT 1 FROM `+d.QuoteIdent("asaka_comments")+` WHERE 1=0`)
	if err != nil {
		return false, nil
	}
	return true, rows.Close()
}

func ensureCommentsTable(ctx context.Context) error {
	conn := db.From(ctx)
	if conn == nil {
		return errors.New("asaka: database connection unavailable")
	}
	d := dialectOf(conn)
	if ok, err := commentsTableExists(ctx, conn, d); ok || err != nil {
		return err
	}
	if db.InTransaction(ctx) && d.IsMySQL() {
		return errors.New("asaka: asaka_comments does not exist and cannot be created inside a MySQL transaction; run `laravel migrate`")
	}
	commentsMu.Lock()
	defer commentsMu.Unlock()
	if ok, err := commentsTableExists(ctx, conn, d); ok || err != nil {
		return err
	}
	for _, stmt := range commentsDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (p *Panel) commentsWhere(t *collabTarget) (string, []any) {
	args := []any{p.Prefix, t.canonical}
	where := `"panel" = $1 AND "target" = $2`
	if t.hasTenant {
		where += ` AND "tenant" = $3 AND "tenant_kind" = $4`
		args = append(args, t.tenant, t.tenantKind)
	} else {
		where += ` AND "tenant" IS NULL AND "tenant_kind" = ''`
	}
	return where, args
}

func (p *Panel) canPostComment(r *web.Request, t *collabTarget) bool {
	if !t.commentsOn {
		return false
	}
	if p.collaboration.CanComment != nil {
		return p.collaboration.CanComment(r, t.canonical)
	}
	return true
}

func (p *Panel) canDeleteComment(r *web.Request, viewer Collaborator, c Comment) bool {
	if viewer.ID != "" && c.AuthorID == viewer.ID {
		return true
	}
	if p.collaboration.CanDeleteComment != nil {
		return p.collaboration.CanDeleteComment(r, c)
	}
	return false
}

func (p *Panel) decorateComment(r *web.Request, viewer Collaborator, c Comment) Comment {
	c.Mine = viewer.ID != "" && c.AuthorID == viewer.ID
	c.CanEdit = c.Mine
	c.CanDelete = p.canDeleteComment(r, viewer, c)
	return c
}

func (p *Panel) handleCommentsList(r *web.Request) *web.Response {
	if !p.collaboration.Comments {
		return web.Abort(http.StatusNotFound)
	}
	target, errResp := p.resolveCollabTarget(r, r.URL.Query().Get("target"), false)
	if errResp != nil {
		return errResp
	}
	if !target.commentsOn {
		return web.Abort(http.StatusNotFound)
	}
	if err := ensureCommentsTable(r); err != nil {
		return web.Fail(err)
	}
	viewer := p.collaboratorOf(r)
	list, err := p.loadComments(r, target, viewer)
	if err != nil {
		return web.Fail(err)
	}
	mentions := p.mentionCandidates(r, target, list)
	return web.JSON(map[string]any{
		"target":      target.canonical,
		"viewer":      viewer,
		"can_comment": p.canPostComment(r, target),
		"comments":    list,
		"mentions":    mentions,
	})
}

func (p *Panel) loadComments(r *web.Request, target *collabTarget, viewer Collaborator) ([]Comment, error) {
	conn := db.From(r)
	d := dialectOf(conn)
	where, args := p.commentsWhere(target)
	q, qArgs := d.RewriteSQLWithArgs(
		`SELECT "id", "author_id", "author_name", "author_avatar", "body", "created_at", "updated_at"
		 FROM "asaka_comments"
		 WHERE `+where+`
		 ORDER BY "id" ASC
		 LIMIT 200`,
		args...,
	)
	rows, err := conn.QueryContext(r, q, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Comment{}
	for rows.Next() {
		var (
			c                Comment
			created, updated any
		)
		if err := rows.Scan(&c.ID, &c.AuthorID, &c.AuthorName, &c.AuthorAvatar, &c.Body, &created, &updated); err != nil {
			return nil, err
		}
		c.Target = target.canonical
		c.CreatedAt = formatCommentTimestamp(created)
		c.UpdatedAt = formatCommentTimestamp(updated)
		c.Edited = c.CreatedAt != "" && c.UpdatedAt != "" && c.CreatedAt != c.UpdatedAt
		out = append(out, p.decorateComment(r, viewer, c))
	}
	return out, rows.Err()
}

func formatCommentTimestamp(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.UTC().Format(time.RFC3339Nano)
	case []byte:
		return formatCommentTimeString(string(t))
	case string:
		return formatCommentTimeString(t)
	default:
		return ""
	}
}

func formatCommentTimeString(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, s); err == nil {
			return parsed.UTC().Format(time.RFC3339Nano)
		}
	}
	return s
}

func validateCommentBody(tr translator, raw string) (string, string) {
	body := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	n := utf8.RuneCountInString(body)
	if n == 0 || n > maxCommentRunes {
		return "", tr.T("commentBodyLength")
	}
	return body, ""
}

func (p *Panel) handleCommentStore(r *web.Request) *web.Response {
	if !p.collaboration.Comments {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	target, errResp := p.resolveCollabTarget(r, stringValue(payload["target"]), false)
	if errResp != nil {
		return errResp
	}
	if !target.commentsOn {
		return web.Abort(http.StatusNotFound)
	}
	if !p.canPostComment(r, target) {
		return web.Abort(http.StatusForbidden)
	}
	body, errMsg := validateCommentBody(p.tr(r), stringValue(payload["body"]))
	if errMsg != "" {
		return web.JSON(map[string]any{"errors": map[string]string{"body": errMsg}}).WithStatus(http.StatusUnprocessableEntity)
	}
	if err := ensureCommentsTable(r); err != nil {
		return web.Fail(err)
	}

	viewer := p.collaboratorOf(r)
	now := time.Now().UTC()
	var tenantVal any
	if target.hasTenant {
		tenantVal = target.tenant
	}

	conn := db.From(r)
	d := dialectOf(conn)
	id, err := insertReturningID(r, conn, d, `
		INSERT INTO "asaka_comments" ("panel", "target", "tenant", "tenant_kind", "author_id", "author_name", "author_avatar", "body", "created_at", "updated_at")
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`, p.Prefix, target.canonical, tenantVal, target.tenantKind, viewer.ID, viewer.Name, viewer.Avatar, body, now, now)
	if err != nil {
		return web.Fail(err)
	}

	ts := now.Format(time.RFC3339Nano)
	created := Comment{
		ID:           id,
		Target:       target.canonical,
		AuthorID:     viewer.ID,
		AuthorName:   viewer.Name,
		AuthorAvatar: viewer.Avatar,
		Body:         body,
		CreatedAt:    ts,
		UpdatedAt:    ts,
		Edited:       false,
	}

	p.broadcastCommentEvent(target.scopeKey, target.canonical, "created", created)
	p.notifyCommentMentions(r, target, viewer, body)

	return web.JSON(map[string]any{
		"comment": p.decorateComment(r, viewer, created),
	}).WithStatus(http.StatusCreated)
}

func (p *Panel) handleCommentUpdate(r *web.Request) *web.Response {
	if !p.collaboration.Comments {
		return web.Abort(http.StatusNotFound)
	}
	commentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || commentID <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	target, errResp := p.resolveCollabTarget(r, stringValue(payload["target"]), false)
	if errResp != nil {
		return errResp
	}
	if !target.commentsOn {
		return web.Abort(http.StatusNotFound)
	}
	body, errMsg := validateCommentBody(p.tr(r), stringValue(payload["body"]))
	if errMsg != "" {
		return web.JSON(map[string]any{"errors": map[string]string{"body": errMsg}}).WithStatus(http.StatusUnprocessableEntity)
	}
	if err := ensureCommentsTable(r); err != nil {
		return web.Fail(err)
	}

	existing, found, err := p.findScopedComment(r, target, commentID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return web.Abort(http.StatusNotFound)
	}
	viewer := p.collaboratorOf(r)
	if viewer.ID == "" || existing.AuthorID != viewer.ID {
		return web.Abort(http.StatusForbidden)
	}

	now := time.Now().UTC()
	if !now.After(time.Now().UTC().Add(-time.Nanosecond)) {
		now = now.Add(time.Millisecond)
	}
	conn := db.From(r)
	d := dialectOf(conn)
	where, args := p.commentsWhere(target)
	args = append(args, commentID, body, now)
	idPos := len(args) - 2
	bodyPos := len(args) - 1
	nowPos := len(args)
	q, qArgs := d.RewriteSQLWithArgs(
		`UPDATE "asaka_comments" SET "body" = $`+strconv.Itoa(bodyPos)+`, "updated_at" = $`+strconv.Itoa(nowPos)+` WHERE `+where+` AND "id" = $`+strconv.Itoa(idPos),
		args...,
	)
	if _, err := conn.ExecContext(r, q, qArgs...); err != nil {
		return web.Fail(err)
	}

	existing.Body = body
	existing.UpdatedAt = now.Format(time.RFC3339Nano)
	existing.Edited = true

	p.broadcastCommentEvent(target.scopeKey, target.canonical, "updated", existing)
	return web.JSON(map[string]any{
		"comment": p.decorateComment(r, viewer, existing),
	})
}

func (p *Panel) handleCommentDelete(r *web.Request) *web.Response {
	if !p.collaboration.Comments {
		return web.Abort(http.StatusNotFound)
	}
	commentID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || commentID <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	rawTarget := r.URL.Query().Get("target")
	if rawTarget == "" {
		if payload, err := readJSONBody(r); err == nil {
			rawTarget = stringValue(payload["target"])
		}
	}
	target, errResp := p.resolveCollabTarget(r, rawTarget, false)
	if errResp != nil {
		return errResp
	}
	if !target.commentsOn {
		return web.Abort(http.StatusNotFound)
	}
	if err := ensureCommentsTable(r); err != nil {
		return web.Fail(err)
	}

	existing, found, err := p.findScopedComment(r, target, commentID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return web.Abort(http.StatusNotFound)
	}
	viewer := p.collaboratorOf(r)
	if !p.canDeleteComment(r, viewer, existing) {
		return web.Abort(http.StatusForbidden)
	}

	conn := db.From(r)
	d := dialectOf(conn)
	where, args := p.commentsWhere(target)
	args = append(args, commentID)
	q, qArgs := d.RewriteSQLWithArgs(
		`DELETE FROM "asaka_comments" WHERE `+where+` AND "id" = $`+strconv.Itoa(len(args)),
		args...,
	)
	if _, err := conn.ExecContext(r, q, qArgs...); err != nil {
		return web.Fail(err)
	}

	defaultCollabStreamHub.publish(target.scopeKey, "comment", func(collabSSESub) (any, bool) {
		return map[string]any{
			"target": target.canonical,
			"action": "deleted",
			"id":     commentID,
		}, true
	})
	return web.JSON(map[string]any{"ok": true})
}

func (p *Panel) findScopedComment(r *web.Request, target *collabTarget, id int64) (Comment, bool, error) {
	conn := db.From(r)
	d := dialectOf(conn)
	where, args := p.commentsWhere(target)
	args = append(args, id)
	q, qArgs := d.RewriteSQLWithArgs(
		`SELECT "id", "author_id", "author_name", "author_avatar", "body", "created_at", "updated_at"
		 FROM "asaka_comments"
		 WHERE `+where+` AND "id" = $`+strconv.Itoa(len(args))+`
		 LIMIT 1`,
		args...,
	)
	rows, err := conn.QueryContext(r, q, qArgs...)
	if err != nil {
		return Comment{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Comment{}, false, rows.Err()
	}
	var (
		c                Comment
		created, updated any
	)
	if err := rows.Scan(&c.ID, &c.AuthorID, &c.AuthorName, &c.AuthorAvatar, &c.Body, &created, &updated); err != nil {
		return Comment{}, false, err
	}
	c.Target = target.canonical
	c.CreatedAt = formatCommentTimestamp(created)
	c.UpdatedAt = formatCommentTimestamp(updated)
	c.Edited = c.CreatedAt != "" && c.UpdatedAt != "" && c.CreatedAt != c.UpdatedAt
	return c, true, nil
}

func (p *Panel) broadcastCommentEvent(scopeKey, canonicalTarget, action string, c Comment) {
	// Never ship caller-specific Mine/CanEdit/CanDelete flags over the shared broadcast;
	// each receiving tab computes mine from its own viewer.id.
	clean := c
	clean.Mine = false
	clean.CanEdit = false
	clean.CanDelete = false
	defaultCollabStreamHub.publish(scopeKey, "comment", func(collabSSESub) (any, bool) {
		return map[string]any{
			"target":  canonicalTarget,
			"action":  action,
			"comment": clean,
		}, true
	})
}

func (p *Panel) mentionCandidates(r *web.Request, target *collabTarget, existing []Comment) []Collaborator {
	byID := map[string]Collaborator{}
	add := func(c Collaborator) {
		c.ID = strings.TrimSpace(c.ID)
		c.Name = strings.TrimSpace(c.Name)
		if c.ID == "" || c.Name == "" {
			return
		}
		if prev, ok := byID[c.ID]; ok {
			if prev.Recipient == "" && c.Recipient != "" {
				prev.Recipient = c.Recipient
				byID[c.ID] = prev
			}
			return
		}
		byID[c.ID] = c
	}

	if p.collaboration.Directory != nil {
		if list, err := p.collaboration.Directory(r, r); err == nil {
			for _, c := range list {
				if c.Recipient == "" && p.hasNotificationAccounts() {
					c.Recipient = c.ID
				}
				add(c)
			}
		}
	} else if !target.hasTenant && p.Tenancy == nil && p.TenantColumn == "" {
		// Only auto-list panel accounts when multi-tenancy is NOT active, so users
		// from another tenant are never exposed without an explicit tenant-aware Directory.
		if p.accounts != nil && p.accounts.directory != nil {
			for _, c := range p.accounts.directory(r) {
				add(c)
			}
		} else if p.Auth != nil && p.Auth.Enabled {
			for _, c := range p.legacyAuthDirectory(r) {
				add(c)
			}
		}
	}

	for _, m := range defaultPresenceHub.list(target.scopeKey, time.Now()) {
		rec := ""
		if p.hasNotificationAccounts() {
			rec = m.ID
		}
		add(Collaborator{ID: m.ID, Name: m.Name, Avatar: m.Avatar, Recipient: rec})
	}
	for _, c := range existing {
		rec := ""
		if p.hasNotificationAccounts() {
			rec = c.AuthorID
		}
		add(Collaborator{ID: c.AuthorID, Name: c.AuthorName, Avatar: c.AuthorAvatar, Recipient: rec})
	}

	out := make([]Collaborator, 0, len(byID))
	for _, c := range byID {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (p *Panel) legacyAuthDirectory(r *web.Request) []Collaborator {
	conn := db.From(r)
	if conn == nil || p.Auth == nil {
		return nil
	}
	table := p.Auth.Table
	if table == "" {
		table = "users"
	}
	d := dialectOf(conn)
	q := `SELECT ` + d.QuoteIdent("id") + `, ` + d.QuoteIdent("name") + ` FROM ` + d.QuoteIdent(table) + ` ORDER BY ` + d.QuoteIdent("id") + ` ASC LIMIT 100`
	rows, err := conn.QueryContext(r, q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Collaborator
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err == nil {
			sid := strconv.FormatInt(id, 10)
			out = append(out, Collaborator{ID: sid, Name: name, Recipient: sid})
		}
	}
	return out
}

func extractMentions(body string, candidates []Collaborator) []Collaborator {
	if !strings.Contains(body, "@") || len(candidates) == 0 {
		return nil
	}
	// Longest name first so "@Alice Smith" wins over "@Alice".
	sorted := make([]Collaborator, len(candidates))
	copy(sorted, candidates)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i].Name) > len(sorted[j].Name)
	})

	lowerBody := strings.ToLower(body)
	seen := map[string]bool{}
	var matched []Collaborator

	for idx := 0; idx < len(lowerBody); idx++ {
		if lowerBody[idx] != '@' {
			continue
		}
		if idx > 0 {
			prev, _ := utf8.DecodeLastRuneInString(lowerBody[:idx])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				continue
			}
		}
		rest := lowerBody[idx+1:]
		for _, cand := range sorted {
			for _, token := range []string{strings.ToLower(cand.Name), strings.ToLower(cand.ID)} {
				if token == "" || !strings.HasPrefix(rest, token) {
					continue
				}
				after := rest[len(token):]
				if after != "" {
					next, _ := utf8.DecodeRuneInString(after)
					if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '_' || next == '-' {
						continue
					}
				}
				if !seen[cand.ID] {
					seen[cand.ID] = true
					matched = append(matched, cand)
				}
				break
			}
		}
	}
	return matched
}

func (p *Panel) notifyCommentMentions(r *web.Request, target *collabTarget, author Collaborator, body string) {
	candidates := p.mentionCandidates(r, target, nil)
	mentioned := extractMentions(body, candidates)
	if len(mentioned) == 0 {
		return
	}
	tr := p.tr(r)
	title := tr.T("commentMentionTitle", "author", author.Name)
	openLabel := tr.T("actionRunOpen")
	sentRecipients := map[string]bool{}
	for _, m := range mentioned {
		if m.ID == author.ID {
			continue
		}
		recipient := strings.TrimSpace(m.Recipient)
		if recipient == "" || sentRecipients[recipient] {
			continue
		}
		sentRecipients[recipient] = true
		// Omit raw comment text from mention notifications so restricted record
		// content is never disclosed before the recipient's target access is checked.
		_ = Notify(title).
			Info().
			WithAction(openLabel, target.url).
			SendToPanelDatabase(r, p.idKey(), recipient)
	}
}

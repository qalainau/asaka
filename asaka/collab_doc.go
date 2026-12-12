package asaka

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/web"
)

const (
	maxCollabDocBytes   = 256 * 1024
	collabRoomHistory   = 64
	collabRoomIdleTTL   = 30 * time.Minute
	maxCollabMergeUnits = 8192
)

type collabDocRoom struct {
	rev          int64
	content      string
	history      map[int64]string
	reseedFromDB bool
	updatedAt    time.Time
}

type collabDocHub struct {
	mu    sync.Mutex
	rooms map[string]*collabDocRoom
}

var defaultCollabDocHub = &collabDocHub{
	rooms: make(map[string]*collabDocRoom),
}

func collabDocRoomKey(scopeKey, field string) string {
	return scopeKey + "\x00" + field
}

func (h *collabDocHub) pruneLocked(now time.Time) {
	cutoff := now.Add(-collabRoomIdleTTL)
	for k, r := range h.rooms {
		if r.updatedAt.Before(cutoff) {
			delete(h.rooms, k)
		}
	}
}

func (h *collabDocHub) getOrSeed(scopeKey, field, seed string, now time.Time) (int64, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(now)
	key := collabDocRoomKey(scopeKey, field)
	room := h.rooms[key]
	if room == nil {
		room = &collabDocRoom{
			rev:       1,
			content:   seed,
			history:   map[int64]string{1: seed},
			updatedAt: now,
		}
		h.rooms[key] = room
	} else {
		if room.reseedFromDB {
			room.reseedFromDB = false
			if seed != room.content {
				room.rev++
				room.content = seed
				room.history[room.rev] = seed
				delete(room.history, room.rev-collabRoomHistory)
			}
		}
		room.updatedAt = now
	}
	return room.rev, room.content
}

func (h *collabDocHub) applyEdit(scopeKey, field string, baseRev int64, baseFallback, incoming, seed string, isHTML bool, now time.Time) (int64, string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(now)
	key := collabDocRoomKey(scopeKey, field)
	room := h.rooms[key]
	if room == nil {
		initial := seed
		if baseRev == 0 && baseFallback != "" {
			initial = baseFallback
		}
		room = &collabDocRoom{
			rev:       1,
			content:   initial,
			history:   map[int64]string{1: initial},
			updatedAt: now,
		}
		h.rooms[key] = room
	} else if room.reseedFromDB {
		room.reseedFromDB = false
		if seed != room.content {
			room.rev++
			room.content = seed
			room.history[room.rev] = seed
			delete(room.history, room.rev-collabRoomHistory)
		}
	}
	room.updatedAt = now

	var merged string
	if baseRev == room.rev {
		merged = incoming
	} else {
		base, ok := room.history[baseRev]
		if !ok {
			if baseFallback != "" {
				base = baseFallback
			} else {
				base = room.content
			}
		}
		merged = MergeCollabText(base, room.content, incoming, isHTML)
	}
	if isHTML {
		merged = sanitizeCollabHTML(merged)
	}
	if merged == room.content {
		return room.rev, room.content, false
	}
	room.rev++
	room.content = merged
	room.history[room.rev] = merged
	delete(room.history, room.rev-collabRoomHistory)
	return room.rev, room.content, true
}

func (h *collabDocHub) syncSavedRecord(scopeKey string, saved map[string]any, now time.Time) {
	if len(saved) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	prefix := scopeKey + "\x00"
	for k, room := range h.rooms {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		field := strings.TrimPrefix(k, prefix)
		val, exists := saved[field]
		if !exists {
			continue
		}
		next := ""
		if val != nil {
			next = fmt.Sprint(val)
		}
		if next != room.content {
			room.rev++
			room.content = next
			room.history[room.rev] = next
			delete(room.history, room.rev-collabRoomHistory)
		}
		room.updatedAt = now
	}
}

// handleCollabState returns the caller-scoped current state and version of a
// watched record or custom page so watching tabs can adopt remote changes into
// non-dirty fields without leaking hidden columns or bypassing BeforeFill.
func (p *Panel) handleCollabState(r *web.Request) *web.Response {
	if !p.hasCollaboration() {
		return web.Abort(http.StatusNotFound)
	}
	target, errResp := p.resolveCollabTarget(r, r.URL.Query().Get("target"), false)
	if errResp != nil {
		return errResp
	}

	if target.page != nil {
		state := map[string]any{}
		if target.page.LoadState != nil {
			if loaded, err := target.page.LoadState(r); err == nil && loaded != nil {
				for k, v := range loaded {
					if !target.rules.hidden[k] {
						state[k] = v
					}
				}
			}
		}
		return web.JSON(map[string]any{
			"target": target.canonical,
			"state":  state,
		})
	}

	version := ""
	if !target.reqRes.LastWriteWins {
		v, err := p.recordVersion(r, target.reqRes, target.recordKey)
		if err != nil {
			return web.Fail(err)
		}
		version = v
	}
	fresh, err := p.fetchRecordByID(r, target.reqRes, target.recordKey, target.reqRes.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if fresh == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !target.reqRes.Policy.AllowsViewRecord(r, fresh) && !target.reqRes.Policy.AllowsUpdateRecord(r, fresh) {
		return target.reqRes.denied(fresh)
	}
	target.reqRes.stripPolicyColumns(fresh)
	if target.reqRes.Hooks.BeforeFill != nil {
		fresh = target.reqRes.Hooks.BeforeFill(r, fresh)
	}
	filtered := make(map[string]any, len(fresh))
	for k, v := range fresh {
		if !target.rules.hidden[k] {
			filtered[k] = v
		}
	}
	return web.JSON(map[string]any{
		"target":  target.canonical,
		"version": version,
		"record":  filtered,
	})
}

func isCollabDocFieldType(fieldType string) bool {
	switch fieldType {
	case "rich_editor", "markdown_editor", "textarea", "code_editor", "text":
		return true
	default:
		return false
	}
}

func (p *Panel) seedFieldContent(r *web.Request, target *collabTarget, f Field) string {
	var raw any
	if target.record != nil {
		rec := make(map[string]any, len(target.record))
		for k, v := range target.record {
			rec[k] = v
		}
		target.reqRes.stripPolicyColumns(rec)
		if target.reqRes.Hooks.BeforeFill != nil {
			rec = target.reqRes.Hooks.BeforeFill(r, rec)
		}
		raw = rec[f.Name]
	} else if target.page != nil && target.page.LoadState != nil {
		if loaded, err := target.page.LoadState(r); err == nil && loaded != nil {
			raw = loaded[f.Name]
		}
	}
	if raw == nil {
		return ""
	}
	s := fmt.Sprint(raw)
	if f.Type == "rich_editor" {
		s = sanitizeCollabHTML(s)
	}
	return s
}

func (p *Panel) handleCollabDocGet(r *web.Request) *web.Response {
	if !p.collaboration.LiveFields {
		return web.Abort(http.StatusNotFound)
	}
	target, errResp := p.resolveCollabTarget(r, r.URL.Query().Get("target"), false)
	if errResp != nil {
		return errResp
	}
	if !target.liveFieldsOn {
		return web.Abort(http.StatusNotFound)
	}
	fieldName := strings.TrimSpace(r.URL.Query().Get("field"))
	f, ok := target.fields[fieldName]
	if !ok || target.rules.hidden[fieldName] || !isCollabDocFieldType(f.Type) {
		return web.Abort(http.StatusNotFound)
	}
	seed := p.seedFieldContent(r, target, f)
	rev, content := defaultCollabDocHub.getOrSeed(target.scopeKey, fieldName, seed, time.Now())
	return web.JSON(map[string]any{
		"target":  target.canonical,
		"field":   fieldName,
		"rev":     rev,
		"content": content,
	})
}

func (p *Panel) handleCollabDocPost(r *web.Request) *web.Response {
	if !p.collaboration.LiveFields {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	target, errResp := p.resolveCollabTarget(r, stringValue(payload["target"]), true)
	if errResp != nil {
		return errResp
	}
	if !target.liveFieldsOn {
		return web.Abort(http.StatusNotFound)
	}
	fieldName := strings.TrimSpace(stringValue(payload["field"]))
	f, ok := target.fields[fieldName]
	if !ok || target.rules.hidden[fieldName] || !isCollabDocFieldType(f.Type) {
		return web.Abort(http.StatusNotFound)
	}
	if target.rules.readOnly[fieldName] || f.NotEditable || f.Disabled || f.ReadOnly {
		return web.Abort(http.StatusForbidden)
	}
	content := stringValue(payload["content"])
	if len(content) > maxCollabDocBytes {
		return web.JSON(map[string]any{"error": "document exceeds size limit"}).WithStatus(http.StatusUnprocessableEntity)
	}
	isHTML := f.Type == "rich_editor"
	if isHTML {
		content = sanitizeCollabHTML(content)
	}
	baseFallback := stringValue(payload["base_content"])
	if isHTML && baseFallback != "" {
		baseFallback = sanitizeCollabHTML(baseFallback)
	}
	var baseRev int64
	switch v := payload["base_rev"].(type) {
	case float64:
		baseRev = int64(v)
	case int64:
		baseRev = v
	case int:
		baseRev = int64(v)
	}

	clientID := sanitizeClientID(stringValue(payload["client"]))
	seed := p.seedFieldContent(r, target, f)
	rev, merged, changed := defaultCollabDocHub.applyEdit(
		target.scopeKey,
		fieldName,
		baseRev,
		baseFallback,
		content,
		seed,
		isHTML,
		time.Now(),
	)

	if changed {
		viewer := p.collaboratorOf(r)
		defaultCollabStreamHub.publish(target.scopeKey, "collab-doc", func(sub collabSSESub) (any, bool) {
			if sub.hiddenFields[fieldName] {
				return nil, false
			}
			return map[string]any{
				"target":      target.canonical,
				"field":       fieldName,
				"rev":         rev,
				"content":     merged,
				"client":      clientID,
				"author_id":   viewer.ID,
				"author_name": viewer.Name,
			}, true
		})
	}

	return web.JSON(map[string]any{
		"target":  target.canonical,
		"field":   fieldName,
		"rev":     rev,
		"content": merged,
	})
}

func (h *collabDocHub) markScopeSaved(scopeKey string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	prefix := scopeKey + "\x00"
	for k, room := range h.rooms {
		if strings.HasPrefix(k, prefix) {
			room.reseedFromDB = true
			room.updatedAt = now
		}
	}
}

func (p *Panel) syncCollabAfterPageSave(r *web.Request, page *Page, saved map[string]any, clientID string) {
	if !p.hasCollaboration() {
		return
	}
	tenantStr, tenantKind, hasTenant, err := p.collabTenantEncoding(r, nil)
	if err != nil {
		return
	}
	canonical := "page:" + page.Slug
	scopeKey := collabScopeKeyOf(p.idKey(), canonical, tenantStr, tenantKind, hasTenant)
	defaultCollabDocHub.syncSavedRecord(scopeKey, saved, time.Now())
	defaultCollabStreamHub.publish(scopeKey, "page-saved", func(collabSSESub) (any, bool) {
		return map[string]any{
			"target": canonical,
			"client": clientID,
		}, true
	})
}

// --- HTML Sanitizer & Tag-Aware 3-Way Text Merge -----------------------------

var (
	allowedRichTags = map[string]bool{
		"p": true, "br": true, "b": true, "strong": true, "i": true, "em": true,
		"u": true, "s": true, "strike": true, "h1": true, "h2": true, "h3": true,
		"h4": true, "ul": true, "ol": true, "li": true, "blockquote": true,
		"a": true, "code": true, "pre": true, "span": true, "div": true,
	}
	droppedBlockTags = map[string]bool{
		"script": true, "style": true, "iframe": true, "object": true, "embed": true,
		"svg": true, "math": true, "form": true, "noscript": true, "template": true,
	}
	hrefAttrRe = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>"']+))`)
)

func sanitizeCollabHTML(input string) string {
	if input == "" {
		return ""
	}
	var out strings.Builder
	out.Grow(len(input))

	skipTag := ""
	for i := 0; i < len(input); {
		if input[i] != '<' {
			if skipTag == "" {
				out.WriteByte(input[i])
			}
			i++
			continue
		}
		end := strings.IndexByte(input[i:], '>')
		if end < 0 {
			if skipTag == "" {
				out.WriteString("&lt;")
			}
			i++
			continue
		}
		rawTag := strings.TrimSpace(input[i+1 : i+end])
		i += end + 1
		if rawTag == "" || strings.HasPrefix(rawTag, "!") || strings.HasPrefix(rawTag, "?") {
			continue
		}
		closing := strings.HasPrefix(rawTag, "/")
		if closing {
			rawTag = strings.TrimSpace(rawTag[1:])
		}
		selfClosing := strings.HasSuffix(rawTag, "/")
		if selfClosing {
			rawTag = strings.TrimSpace(rawTag[:len(rawTag)-1])
		}
		name := rawTag
		attrs := ""
		for idx, ch := range rawTag {
			if unicode.IsSpace(ch) {
				name = rawTag[:idx]
				attrs = rawTag[idx:]
				break
			}
		}
		name = strings.ToLower(name)
		if skipTag != "" {
			if closing && name == skipTag {
				skipTag = ""
			}
			continue
		}
		if droppedBlockTags[name] {
			if !closing && !selfClosing {
				skipTag = name
			}
			continue
		}
		if !allowedRichTags[name] {
			continue
		}
		if closing {
			if name != "br" {
				out.WriteString("</" + name + ">")
			}
			continue
		}
		if name == "br" {
			out.WriteString("<br>")
			continue
		}
		if name == "a" && attrs != "" {
			if m := hrefAttrRe.FindStringSubmatch(attrs); len(m) == 4 {
				href := m[1]
				if href == "" {
					href = m[2]
				}
				if href == "" {
					href = m[3]
				}
				href = strings.TrimSpace(html.UnescapeString(href))
				if isSafeCollabHref(href) {
					out.WriteString(`<a href="` + html.EscapeString(href) + `" rel="noopener noreferrer">`)
					continue
				}
			}
		}
		out.WriteString("<" + name + ">")
	}
	return out.String()
}

func isSafeCollabHref(href string) bool {
	lower := strings.ToLower(href)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		return true
	}
	return strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//")
}

type tokenEdit struct {
	start, end int
	repl       []string
}

// MergeCollabText performs a deterministic 3-way token merge between base,
// current (server state), and incoming (client edit). When isHTML is true,
// HTML tags and entities are treated as indivisible tokens so tag structure
// is never corrupted by concurrent mid-tag splits.
func MergeCollabText(base, current, incoming string, isHTML bool) string {
	if current == incoming {
		return current
	}
	if base == current {
		return incoming
	}
	if base == incoming {
		return current
	}
	bTok := tokenizeCollab(base, isHTML)
	cTok := tokenizeCollab(current, isHTML)
	iTok := tokenizeCollab(incoming, isHTML)
	if len(bTok) > maxCollabMergeUnits || len(cTok) > maxCollabMergeUnits || len(iTok) > maxCollabMergeUnits {
		// Fall back safely to latest incoming when documents exceed fine-grained merge cap.
		return incoming
	}

	cEdits := diffCollabTokens(bTok, cTok)
	iEdits := diffCollabTokens(bTok, iTok)

	var out []string
	pos, ci, ii := 0, 0, 0

	for ci < len(cEdits) || ii < len(iEdits) {
		var nextStart int
		switch {
		case ci < len(cEdits) && (ii >= len(iEdits) || cEdits[ci].start <= iEdits[ii].start):
			nextStart = cEdits[ci].start
		default:
			nextStart = iEdits[ii].start
		}
		if pos < nextStart {
			out = append(out, bTok[pos:nextStart]...)
			pos = nextStart
		}

		// Pure non-overlapping edit on current only
		if ci < len(cEdits) && (ii >= len(iEdits) || (cEdits[ci].end < iEdits[ii].start) || (cEdits[ci].end == iEdits[ii].start && cEdits[ci].start < cEdits[ci].end)) {
			out = append(out, cEdits[ci].repl...)
			pos = cEdits[ci].end
			ci++
			continue
		}
		// Pure non-overlapping edit on incoming only
		if ii < len(iEdits) && (ci >= len(cEdits) || (iEdits[ii].end < cEdits[ci].start) || (iEdits[ii].end == cEdits[ci].start && iEdits[ii].start < iEdits[ii].end)) {
			out = append(out, iEdits[ii].repl...)
			pos = iEdits[ii].end
			ii++
			continue
		}

		// Both inserted at the exact same point
		if cEdits[ci].start == iEdits[ii].start && cEdits[ci].end == cEdits[ci].start && iEdits[ii].end == iEdits[ii].start {
			out = append(out, cEdits[ci].repl...)
			if !sameTokens(cEdits[ci].repl, iEdits[ii].repl) {
				out = append(out, iEdits[ii].repl...)
			}
			ci++
			ii++
			continue
		}

		// Overlapping span modifications: expand to the transitive overlap window
		winStart := min(cEdits[ci].start, iEdits[ii].start)
		winEnd := max(cEdits[ci].end, iEdits[ii].end)
		cStart, iStart := ci, ii
		ci++
		ii++
		for {
			expanded := false
			for ci < len(cEdits) && cEdits[ci].start < winEnd {
				if cEdits[ci].end > winEnd {
					winEnd = cEdits[ci].end
				}
				ci++
				expanded = true
			}
			for ii < len(iEdits) && iEdits[ii].start < winEnd {
				if iEdits[ii].end > winEnd {
					winEnd = iEdits[ii].end
				}
				ii++
				expanded = true
			}
			if !expanded {
				break
			}
		}

		cChunk := applyEditsWindow(bTok, winStart, winEnd, cEdits[cStart:ci])
		iChunk := applyEditsWindow(bTok, winStart, winEnd, iEdits[iStart:ii])
		if sameTokens(cChunk, iChunk) {
			out = append(out, cChunk...)
		} else if len(cChunk) == 0 {
			out = append(out, iChunk...)
		} else if len(iChunk) == 0 {
			out = append(out, cChunk...)
		} else {
			out = append(out, mergeOverlappingChunks(cChunk, iChunk)...)
		}
		pos = winEnd
	}

	if pos < len(bTok) {
		out = append(out, bTok[pos:]...)
	}
	return strings.Join(out, "")
}

func applyEditsWindow(base []string, start, end int, edits []tokenEdit) []string {
	var out []string
	cur := start
	for _, e := range edits {
		if cur < e.start {
			out = append(out, base[cur:e.start]...)
		}
		out = append(out, e.repl...)
		cur = e.end
	}
	if cur < end {
		out = append(out, base[cur:end]...)
	}
	return out
}

func mergeOverlappingChunks(a, b []string) []string {
	// Share common prefix and suffix tokens (such as <p> ... </p> wrappers!)
	// so concurrent edits inside the same paragraph stay inside one <p>...</p>
	// instead of duplicating the surrounding tags.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	aMid := a[pre : len(a)-suf]
	bMid := b[pre : len(b)-suf]
	out := make([]string, 0, pre+len(aMid)+len(bMid)+suf)
	out = append(out, a[:pre]...)
	out = append(out, aMid...)
	out = append(out, bMid...)
	out = append(out, a[len(a)-suf:]...)
	return out
}

func sameTokens(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func tokenizeCollab(s string, isHTML bool) []string {
	if s == "" {
		return nil
	}
	var tokens []string
	for i := 0; i < len(s); {
		if isHTML && s[i] == '<' {
			if end := strings.IndexByte(s[i:], '>'); end >= 0 {
				tokens = append(tokens, s[i:i+end+1])
				i += end + 1
				continue
			}
		}
		if isHTML && s[i] == '&' {
			if end := strings.IndexByte(s[i:], ';'); end > 0 && end <= 12 {
				tokens = append(tokens, s[i:i+end+1])
				i += end + 1
				continue
			}
		}
		r, width := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			j := i + width
			for j < len(s) {
				nr, nw := utf8.DecodeRuneInString(s[j:])
				if !unicode.IsSpace(nr) {
					break
				}
				j += nw
			}
			tokens = append(tokens, s[i:j])
			i = j
			continue
		}
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			j := i + width
			for j < len(s) {
				nr, nw := utf8.DecodeRuneInString(s[j:])
				if nr >= 128 || (!unicode.IsLetter(nr) && !unicode.IsDigit(nr)) {
					break
				}
				j += nw
			}
			tokens = append(tokens, s[i:j])
			i = j
			continue
		}
		// CJK characters and punctuation are individual tokens for character-level precision.
		tokens = append(tokens, s[i:i+width])
		i += width
	}
	return tokens
}

func diffCollabTokens(a, b []string) []tokenEdit {
	// Trim identical prefix and suffix before running LCS.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	aMid := a[pre : len(a)-suf]
	bMid := b[pre : len(b)-suf]
	if len(aMid) == 0 && len(bMid) == 0 {
		return nil
	}
	if len(aMid) == 0 {
		repl := make([]string, len(bMid))
		copy(repl, bMid)
		return []tokenEdit{{start: pre, end: pre, repl: repl}}
	}
	if len(bMid) == 0 {
		return []tokenEdit{{start: pre, end: pre + len(aMid)}}
	}

	// Myers / Hirschberg-bounded LCS DP on the trimmed middle slice.
	n, m := len(aMid), len(bMid)
	if n*m > 2_000_000 {
		repl := make([]string, len(bMid))
		copy(repl, bMid)
		return []tokenEdit{{start: pre, end: pre + n, repl: repl}}
	}
	dp := make([]int32, (n+1)*(m+1))
	stride := m + 1
	for i := n - 1; i >= 0; i-- {
		row := i * stride
		nextRow := (i + 1) * stride
		for j := m - 1; j >= 0; j-- {
			if aMid[i] == bMid[j] {
				dp[row+j] = dp[nextRow+j+1] + 1
			} else if dp[nextRow+j] >= dp[row+j+1] {
				dp[row+j] = dp[nextRow+j]
			} else {
				dp[row+j] = dp[row+j+1]
			}
		}
	}

	var edits []tokenEdit
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && aMid[i] == bMid[j] {
			i++
			j++
			continue
		}
		startA, startB := i, j
		for i < n || j < m {
			if i < n && j < m && aMid[i] == bMid[j] {
				break
			}
			if i < n && (j == m || dp[(i+1)*stride+j] >= dp[i*stride+j+1]) {
				i++
			} else {
				j++
			}
		}
		var repl []string
		if j > startB {
			repl = make([]string, j-startB)
			copy(repl, bMid[startB:j])
		}
		edits = append(edits, tokenEdit{
			start: pre + startA,
			end:   pre + i,
			repl:  repl,
		})
	}
	return edits
}

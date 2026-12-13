package asaka

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Collaborator identifies one participant in presence indicators, comments,
// @mentions, and live collaborative editing.
type Collaborator struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Avatar    string `json:"avatar,omitempty"`
	Recipient string `json:"-"`
}

// CollaborationConfig enables realtime presence, record/page comments, and
// live collaborative form & rich-text editing over Asaka's single SSE stream.
type CollaborationConfig struct {
	Presence   bool
	Comments   bool
	LiveFields bool
	// Viewer optionally overrides how the current request's Collaborator is
	// identified (for example, session-scoped visitors on a public demo).
	Viewer func(*web.Request) Collaborator
	// Directory optionally supplies @mention candidates for the current request
	// (respecting the current tenant when multi-tenancy is active).
	Directory func(context.Context, *web.Request) ([]Collaborator, error)
	// CanComment optionally restricts who may create comments on a target they
	// can view. When nil, any user allowed to view the target may comment.
	CanComment func(r *web.Request, target string) bool
	// CanDeleteComment optionally grants comment deletion to moderators beyond
	// the comment's own author.
	CanDeleteComment func(r *web.Request, comment Comment) bool
}

// WithCollaboration enables realtime presence, comments, and/or collaborative
// field editing on the panel.
func (p *Panel) WithCollaboration(cfg CollaborationConfig) *Panel {
	p.collaboration = cfg
	return p
}

func (p *Panel) hasCollaboration() bool {
	return p.collaboration.Presence || p.collaboration.Comments || p.collaboration.LiveFields
}

func (p *Panel) collaboratorOf(r *web.Request) Collaborator {
	if p.collaboration.Viewer != nil && r != nil {
		c := p.collaboration.Viewer(r)
		c.ID = strings.TrimSpace(c.ID)
		c.Name = strings.TrimSpace(c.Name)
		if c.ID != "" {
			if c.Name == "" {
				c.Name = c.ID
			}
			if c.Recipient == "" && p.NotificationRecipient != nil {
				c.Recipient = p.NotificationRecipient(r)
			}
			return c
		}
	}
	if r != nil && p.accounts != nil {
		if u := p.accounts.user(r); u != nil {
			id := strings.TrimSpace(fmt.Sprint(u["id"]))
			name := strings.TrimSpace(fmt.Sprint(u["name"]))
			if name == "" || name == "<nil>" {
				name = strings.TrimSpace(fmt.Sprint(u["email"]))
			}
			if id != "" && id != "<nil>" {
				if name == "" || name == "<nil>" {
					name = "User #" + id
				}
				return Collaborator{
					ID:        id,
					Name:      name,
					Recipient: p.notificationRecipient(r),
				}
			}
		}
	}
	if r != nil {
		if u := p.CurrentUser(r); u != nil && u.ID > 0 {
			id := fmt.Sprint(u.ID)
			name := strings.TrimSpace(u.Name)
			if name == "" {
				name = strings.TrimSpace(u.Email)
			}
			if name == "" {
				name = "User #" + id
			}
			return Collaborator{
				ID:        id,
				Name:      name,
				Recipient: p.notificationRecipient(r),
			}
		}
	}
	seed := "guest"
	if r != nil && r.Session() != nil && r.Session().ID() != "" {
		seed = r.Session().ID()
	} else if r != nil {
		if owner := strings.TrimSpace(p.requestOwner(r)); owner != "" {
			seed = owner
		} else if r.Request != nil {
			seed = r.RemoteAddr + "|" + r.UserAgent()
		}
	}
	sum := sha256.Sum256([]byte("asaka-collab:" + p.idKey() + ":" + seed))
	short := hex.EncodeToString(sum[:4])
	return Collaborator{
		ID:   "visitor-" + short,
		Name: "Visitor #" + short[:4],
	}
}

func (p *Panel) collaborationMeta(r *web.Request) map[string]any {
	if !p.hasCollaboration() {
		return nil
	}
	return map[string]any{
		"presence":    p.collaboration.Presence,
		"comments":    p.collaboration.Comments,
		"live_fields": p.collaboration.LiveFields,
		"viewer":      p.collaboratorOf(r),
	}
}

type collabTarget struct {
	canonical    string
	scopeKey     string
	tenant       string
	tenantKind   string
	hasTenant    bool
	res          *Resource
	reqRes       *Resource
	recordKey    any
	record       map[string]any
	page         *Page
	rules        fieldRules
	fields       map[string]Field
	canEdit      bool
	presenceOn   bool
	commentsOn   bool
	liveFieldsOn bool
	url          string
}

func sanitizeClientID(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > 128 {
		s = s[:128]
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return ""
		}
	}
	return s
}

func (p *Panel) resolveCollabTarget(r *web.Request, rawTarget string, requireWrite bool) (*collabTarget, *web.Response) {
	rawTarget = strings.TrimSpace(rawTarget)
	if rawTarget == "" {
		return nil, web.Abort(http.StatusBadRequest)
	}

	if slug, ok := strings.CutPrefix(rawTarget, "page:"); ok {
		slug = strings.TrimSpace(slug)
		if slug == "" {
			return nil, web.Abort(http.StatusNotFound)
		}
		if p.tenantUnknown(r, nil) {
			return nil, web.Abort(http.StatusForbidden)
		}
		var found *Page
		for _, candidate := range p.Pages {
			if candidate != nil && candidate.Slug == slug {
				found = candidate
				break
			}
		}
		if found == nil {
			return nil, web.Abort(http.StatusNotFound)
		}
		var rawFields []Field
		collectSchemaFields(found.FormSchema, &rawFields)
		rules := collectRules(r, nil, rawFields, found.InfolistSchema)
		reqPage := found.forRequest(r)
		if reqPage.CanAccess != nil && !reqPage.CanAccess(r) {
			return nil, web.Abort(http.StatusForbidden)
		}
		canEdit := reqPage.OnSubmit != nil
		if requireWrite && !canEdit {
			return nil, web.Abort(http.StatusForbidden)
		}
		tenantStr, tenantKind, hasTenant, err := p.collabTenantEncoding(r, nil)
		if err != nil {
			return nil, web.Fail(err)
		}
		var visibleFields []Field
		collectSchemaFields(reqPage.FormSchema, &visibleFields)
		fmap := make(map[string]Field, len(visibleFields))
		for _, f := range visibleFields {
			fmap[f.Name] = f
		}
		canonical := "page:" + found.Slug
		return &collabTarget{
			canonical:    canonical,
			scopeKey:     collabScopeKeyOf(p.idKey(), canonical, tenantStr, tenantKind, hasTenant),
			tenant:       tenantStr,
			tenantKind:   tenantKind,
			hasTenant:    hasTenant,
			page:         reqPage,
			rules:        rules,
			fields:       fmap,
			canEdit:      canEdit,
			presenceOn:   p.collaboration.Presence && !found.DisablePresence,
			commentsOn:   p.collaboration.Comments && !found.DisableComments,
			liveFieldsOn: p.collaboration.LiveFields && !found.DisableLiveFields && canEdit,
			url:          fmt.Sprintf("%s/pages/%s", p.Prefix, found.Slug),
		}, nil
	}

	slug, rawID, ok := strings.Cut(rawTarget, "/")
	if !ok || slug == "" || rawID == "" || strings.Contains(rawID, "/") {
		return nil, web.Abort(http.StatusNotFound)
	}
	var res *Resource
	for _, candidate := range p.Resources {
		if candidate != nil && candidate.Slug == slug {
			res = candidate
			break
		}
	}
	if res == nil {
		return nil, web.Abort(http.StatusNotFound)
	}
	if p.tenantUnknown(r, res) {
		return nil, web.Abort(http.StatusForbidden)
	}
	rules := collectRules(r, res.Columns, res.EffectiveFields(), res.InfolistSchema)
	reqRes := p.requestResource(r, res)
	if !reqRes.Policy.AllowsView(r) && !(reqRes.Policy.AllowsUpdate(r)) {
		return nil, web.Abort(http.StatusForbidden)
	}
	key, ok := reqRes.routeKey(rawID)
	if !ok {
		return nil, web.Abort(http.StatusNotFound)
	}
	record, err := p.fetchRecordByID(r, reqRes, key, reqRes.SoftDeletes)
	if err != nil {
		return nil, web.Fail(err)
	}
	if record == nil {
		return nil, web.Abort(http.StatusNotFound)
	}
	canView := reqRes.Policy.AllowsView(r) && reqRes.Policy.AllowsViewRecord(r, record)
	canEdit := reqRes.Policy.AllowsUpdate(r) && reqRes.Policy.AllowsUpdateRecord(r, record)
	if !canView && !canEdit {
		return nil, reqRes.denied(record)
	}
	if requireWrite && !canEdit {
		return nil, web.Abort(http.StatusForbidden)
	}
	tenantStr, tenantKind, hasTenant, err := p.collabTenantEncoding(r, reqRes)
	if err != nil {
		return nil, web.Fail(err)
	}
	fmap := make(map[string]Field)
	for _, f := range reqRes.EffectiveFields() {
		fmap[f.Name] = f
	}
	skey := fmt.Sprint(sqlKey(key))
	canonical := reqRes.Slug + "/" + skey
	targetURL := fmt.Sprintf("%s/%s/%s/edit", p.Prefix, reqRes.Slug, skey)
	if reqRes.HasViewPage {
		targetURL = fmt.Sprintf("%s/%s/%s", p.Prefix, reqRes.Slug, skey)
	}
	return &collabTarget{
		canonical:    canonical,
		scopeKey:     collabScopeKeyOf(p.idKey(), canonical, tenantStr, tenantKind, hasTenant),
		tenant:       tenantStr,
		tenantKind:   tenantKind,
		hasTenant:    hasTenant,
		res:          res,
		reqRes:       reqRes,
		recordKey:    key,
		record:       record,
		rules:        rules,
		fields:       fmap,
		canEdit:      canEdit,
		presenceOn:   p.collaboration.Presence && !res.DisablePresence,
		commentsOn:   p.collaboration.Comments && !res.DisableComments,
		liveFieldsOn: p.collaboration.LiveFields && !res.DisableLiveFields && !res.LastWriteWins,
		url:          targetURL,
	}, nil
}

func (p *Panel) collabTenantEncoding(r *web.Request, res *Resource) (string, string, bool, error) {
	_, val, scoped := p.tenantScope(r, res)
	if !scoped {
		return "", "", false, nil
	}
	enc, kind, err := encodeTenant(val)
	return enc, kind, true, err
}

func collabScopeKeyOf(panelID, canonical, tenant, kind string, hasTenant bool) string {
	if !hasTenant {
		return panelID + "\x00" + canonical + "\x00"
	}
	return panelID + "\x00" + canonical + "\x00" + kind + ":" + tenant
}

// --- Realtime SSE Collaboration Hub & Presence -------------------------------

const presenceEntryTTL = 90 * time.Second

// PresenceMember is one active tab/viewer on a record or page.
type PresenceMember struct {
	Client     string `json:"client"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Avatar     string `json:"avatar,omitempty"`
	Mode       string `json:"mode"` // "view" or "edit"
	Field      string `json:"field,omitempty"`
	FieldLabel string `json:"field_label,omitempty"`
	updatedAt  time.Time
}

type collabSSEMessage struct {
	Event string
	Data  []byte
}

type collabSSESub struct {
	scopeKey     string
	clientID     string
	hiddenFields map[string]bool
}

type collabStreamHub struct {
	mu   sync.RWMutex
	subs map[chan collabSSEMessage]collabSSESub
}

var defaultCollabStreamHub = &collabStreamHub{
	subs: make(map[chan collabSSEMessage]collabSSESub),
}

func (h *collabStreamHub) subscribe(scopeKey, clientID string, hidden map[string]bool) (<-chan collabSSEMessage, func()) {
	ch := make(chan collabSSEMessage, 16)
	hiddenCopy := make(map[string]bool, len(hidden))
	for k, v := range hidden {
		if v {
			hiddenCopy[k] = true
		}
	}
	h.mu.Lock()
	h.subs[ch] = collabSSESub{
		scopeKey:     scopeKey,
		clientID:     clientID,
		hiddenFields: hiddenCopy,
	}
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

func (h *collabStreamHub) publish(scopeKey, event string, build func(sub collabSSESub) (any, bool)) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch, sub := range h.subs {
		if sub.scopeKey != scopeKey {
			continue
		}
		payloadObj, ok := build(sub)
		if !ok {
			continue
		}
		raw, err := json.Marshal(payloadObj)
		if err != nil {
			continue
		}
		select {
		case ch <- collabSSEMessage{Event: event, Data: raw}:
		default:
		}
	}
}

type presenceRoom struct {
	members map[string]PresenceMember // clientID -> member
}

type presenceHub struct {
	mu    sync.Mutex
	rooms map[string]*presenceRoom
}

var defaultPresenceHub = &presenceHub{
	rooms: make(map[string]*presenceRoom),
}

func (h *presenceHub) upsert(scopeKey string, m PresenceMember, now time.Time) []PresenceMember {
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[scopeKey]
	if room == nil {
		room = &presenceRoom{members: make(map[string]PresenceMember)}
		h.rooms[scopeKey] = room
	}
	m.updatedAt = now
	room.members[presenceKey(m.ID, m.Client)] = m
	return h.snapshotLocked(scopeKey, room, now)
}

func presenceKey(ownerID, clientID string) string {
	return ownerID + "\x00" + clientID
}

func (h *presenceHub) leave(scopeKey, ownerID, clientID string, now time.Time) ([]PresenceMember, bool) {
	if clientID == "" {
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[scopeKey]
	if room == nil {
		return nil, false
	}
	key := presenceKey(ownerID, clientID)
	if _, existed := room.members[key]; !existed {
		return nil, false
	}
	delete(room.members, key)
	list := h.snapshotLocked(scopeKey, room, now)
	return list, true
}

func (h *presenceHub) list(scopeKey string, now time.Time) []PresenceMember {
	h.mu.Lock()
	defer h.mu.Unlock()
	room := h.rooms[scopeKey]
	if room == nil {
		return []PresenceMember{}
	}
	return h.snapshotLocked(scopeKey, room, now)
}

func (h *presenceHub) snapshotLocked(scopeKey string, room *presenceRoom, now time.Time) []PresenceMember {
	cutoff := now.Add(-presenceEntryTTL)
	out := make([]PresenceMember, 0, len(room.members))
	for cid, m := range room.members {
		if m.updatedAt.Before(cutoff) {
			delete(room.members, cid)
			continue
		}
		out = append(out, m)
	}
	if len(room.members) == 0 {
		delete(h.rooms, scopeKey)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Client < out[j].Client
	})
	return out
}

func filterPresenceForHidden(members []PresenceMember, hidden map[string]bool) []PresenceMember {
	out := make([]PresenceMember, len(members))
	for i, m := range members {
		if m.Field != "" && hidden[m.Field] {
			m.Field = ""
			m.FieldLabel = ""
		}
		out[i] = m
	}
	return out
}

func broadcastPresence(scopeKey, canonicalTarget string, members []PresenceMember) {
	defaultCollabStreamHub.publish(scopeKey, "presence", func(sub collabSSESub) (any, bool) {
		return map[string]any{
			"target":  canonicalTarget,
			"members": filterPresenceForHidden(members, sub.hiddenFields),
		}, true
	})
}

// collabStreamFromRequest attaches a collab SSE subscription to /notifications/stream
// when collaboration is enabled and ?watch= names a valid target. Invalid or
// unauthorized targets return (nil, nil) so the stream continues silently with
// notifications alone (preserving the anti-oracle invariant of watchFromRequest).
func (p *Panel) collabStreamFromRequest(r *web.Request) (<-chan collabSSEMessage, func()) {
	if !p.hasCollaboration() {
		return nil, nil
	}
	rawWatch := r.URL.Query().Get("watch")
	if rawWatch == "" {
		return nil, nil
	}
	clientID := sanitizeClientID(r.URL.Query().Get("client"))
	target, errResp := p.resolveCollabTarget(r, rawWatch, false)
	if errResp != nil || target == nil {
		return nil, nil
	}
	viewer := p.collaboratorOf(r)
	ch, unsub := defaultCollabStreamHub.subscribe(target.scopeKey, clientID, target.rules.hidden)
	return ch, func() {
		unsub()
		if clientID != "" && target.presenceOn {
			if members, removed := defaultPresenceHub.leave(target.scopeKey, viewer.ID, clientID, time.Now()); removed {
				broadcastPresence(target.scopeKey, target.canonical, members)
			}
		}
	}
}

func (p *Panel) mountCollaboration(route *routing.Router) {
	if !p.hasCollaboration() {
		return
	}
	route.Post(p.Prefix+"/_collab/presence", p.withGuard(p.handlePresenceUpsert))
	route.Post(p.Prefix+"/_collab/presence/leave", p.withGuard(p.handlePresenceLeave))
	route.Get(p.Prefix+"/_collab/comments", p.withGuard(p.handleCommentsList))
	route.Post(p.Prefix+"/_collab/comments", p.withGuard(p.handleCommentStore))
	route.Put(p.Prefix+"/_collab/comments/{id}", p.withGuard(p.handleCommentUpdate))
	route.Delete(p.Prefix+"/_collab/comments/{id}", p.withGuard(p.handleCommentDelete))
	route.Get(p.Prefix+"/_collab/state", p.withGuard(p.handleCollabState))
	route.Get(p.Prefix+"/_collab/doc", p.withGuard(p.handleCollabDocGet))
	route.Post(p.Prefix+"/_collab/doc", p.withGuard(p.handleCollabDocPost))
}

func (p *Panel) handlePresenceUpsert(r *web.Request) *web.Response {
	if !p.collaboration.Presence {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	rawTarget, _ := payload["target"].(string)
	clientID := sanitizeClientID(stringValue(payload["client"]))
	if clientID == "" {
		return web.JSON(map[string]any{"error": "invalid client id"}).WithStatus(http.StatusUnprocessableEntity)
	}
	target, errResp := p.resolveCollabTarget(r, rawTarget, false)
	if errResp != nil {
		return errResp
	}
	if !target.presenceOn {
		return web.Abort(http.StatusNotFound)
	}

	mode := "view"
	if stringValue(payload["mode"]) == "edit" && target.canEdit {
		mode = "edit"
	}
	field := ""
	fieldLabel := ""
	if mode == "edit" {
		candidate := strings.TrimSpace(stringValue(payload["field"]))
		if candidate != "" && !target.rules.hidden[candidate] && !target.rules.readOnly[candidate] {
			if f, ok := target.fields[candidate]; ok && !f.NotEditable && !f.Disabled && !f.ReadOnly {
				field = f.Name
				fieldLabel = f.Label
			}
		}
	}

	viewer := p.collaboratorOf(r)
	members := defaultPresenceHub.upsert(target.scopeKey, PresenceMember{
		Client:     clientID,
		ID:         viewer.ID,
		Name:       viewer.Name,
		Avatar:     viewer.Avatar,
		Mode:       mode,
		Field:      field,
		FieldLabel: fieldLabel,
	}, time.Now())

	broadcastPresence(target.scopeKey, target.canonical, members)
	return web.JSON(map[string]any{
		"target":  target.canonical,
		"viewer":  viewer,
		"members": filterPresenceForHidden(members, target.rules.hidden),
	})
}

func (p *Panel) handlePresenceLeave(r *web.Request) *web.Response {
	if !p.collaboration.Presence {
		return web.Abort(http.StatusNotFound)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Abort(http.StatusBadRequest)
	}
	rawTarget, _ := payload["target"].(string)
	clientID := sanitizeClientID(stringValue(payload["client"]))
	if clientID == "" {
		return web.JSON(map[string]any{"ok": true})
	}
	target, errResp := p.resolveCollabTarget(r, rawTarget, false)
	if errResp != nil {
		return errResp
	}
	viewer := p.collaboratorOf(r)
	if members, removed := defaultPresenceHub.leave(target.scopeKey, viewer.ID, clientID, time.Now()); removed {
		broadcastPresence(target.scopeKey, target.canonical, members)
	}
	return web.JSON(map[string]any{"ok": true})
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

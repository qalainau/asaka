package asaka_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func collabTestClient(t *testing.T, mutate ...func(*asaka.Panel)) *laraveltest.Client {
	t.Helper()
	dsn := "sqlite://" + t.TempDir() + "/collab.sqlite"
	raw, err := db.Open(db.Config{URL: dsn}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.ExecContext(context.Background(), `
		CREATE TABLE collab_items (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			tenant_id TEXT NOT NULL,
			title TEXT NOT NULL,
			body TEXT NOT NULL,
			secret_note TEXT NOT NULL,
			locked_code TEXT NOT NULL DEFAULT 'LOCK',
			created_at TEXT,
			updated_at TEXT
		);
		INSERT INTO collab_items (id, tenant_id, title, body, secret_note, created_at, updated_at) VALUES
			(1, 't1', 'Order Alpha', '<p>納期: 12月15日 / 担当: 田中</p>', 'VIP margin 42%', '2026-12-13T00:00:00Z', '2026-12-13T00:00:00Z'),
			(2, 't2', 'Order Beta', '<p>Other workspace</p>', 'Tenant 2 secret', '2026-12-13T00:00:00Z', '2026-12-13T00:00:00Z');
	`)
	_ = raw.Close()
	if err != nil {
		t.Fatal(err)
	}

	isManager := func(r *web.Request) bool { return r.Header.Get("X-Role") != "clerk" }

	res := &asaka.Resource{
		Slug:          "items",
		Table:         "collab_items",
		Label:         "Items",
		SingularLabel: "Item",
		PageMode:      "page",
		HasViewPage:   true,
		Policy: asaka.Policy{
			CanView:   func(*web.Request) bool { return true },
			CanUpdate: isManager,
		},
		Columns: []asaka.Column{
			asaka.TextColumn("title", "Title"),
			asaka.TextColumn("secret_note", "Secret Note").VisibleFor(isManager),
		},
		FormSchema: asaka.Schema(
			asaka.Section("Details",
				asaka.TextInput("title", "Title").MakeRequired().Node(),
				asaka.RichEditorInput("body", "Body").Node(),
				asaka.TextInput("secret_note", "Secret Note").VisibleFor(isManager).Node(),
				asaka.TextInput("locked_code", "Locked Code").MakeReadOnly().WithDefault("LOCK").MakeDehydrated(false).Node(),
			),
		),
	}

	var pageMu sync.Mutex
	pageState := map[string]any{"headline": "Initial Notice", "memo": "<p>Line 1</p>"}
	settingsPage := &asaka.Page{
		Slug:  "settings",
		Title: "Settings",
		FormSchema: asaka.Schema(
			asaka.Section("General",
				asaka.TextInput("headline", "Headline").MakeRequired().Node(),
				asaka.RichEditorInput("memo", "Memo").Node(),
			),
		),
		LoadState: func(context.Context) (map[string]any, error) {
			pageMu.Lock()
			defer pageMu.Unlock()
			cp := make(map[string]any, len(pageState))
			for k, v := range pageState {
				cp[k] = v
			}
			return cp, nil
		},
		OnSubmit: func(_ context.Context, data map[string]any) (string, error) {
			pageMu.Lock()
			for k, v := range data {
				pageState[k] = v
			}
			pageMu.Unlock()
			return "Saved settings.", nil
		},
	}

	p := asaka.New("Collab", "/admin").
		WithoutAuth().
		WithDialect(asaka.DialectSQLite).
		WithNotificationRecipient(func(r *web.Request) string {
			if uid := r.Header.Get("X-User-ID"); uid != "" {
				return uid
			}
			return "alice"
		}).
		WithTenantScope("tenant_id", func(ctx context.Context) (any, bool) {
			req, ok := ctx.(*web.Request)
			if !ok {
				return nil, false
			}
			t := req.Header.Get("X-Tenant")
			if t == "" {
				t = "t1"
			}
			return t, true
		}).
		WithCollaboration(asaka.CollaborationConfig{
			Presence:   true,
			Comments:   true,
			LiveFields: true,
			Viewer: func(r *web.Request) asaka.Collaborator {
				uid := r.Header.Get("X-User-ID")
				if uid == "" {
					uid = "alice"
				}
				name := r.Header.Get("X-User-Name")
				if name == "" {
					name = "Alice"
				}
				return asaka.Collaborator{ID: uid, Name: name, Recipient: uid}
			},
			Directory: func(_ context.Context, r *web.Request) ([]asaka.Collaborator, error) {
				if r.Header.Get("X-Tenant") == "t2" {
					return []asaka.Collaborator{{ID: "mallory", Name: "Mallory", Recipient: "mallory"}}, nil
				}
				return []asaka.Collaborator{
					{ID: "alice", Name: "Alice", Recipient: "alice"},
					{ID: "bob", Name: "Bob Chen", Recipient: "bob"},
				}, nil
			},
		}).
		RegisterPages(settingsPage).
		Register(res)

	for _, fn := range mutate {
		fn(p)
	}

	return laraveltest.New(
		t,
		laravel.Options{
			Drivers:  []db.Driver{sqlite.Driver},
			Packages: []laravel.Package{asaka.Package(p)},
			Middleware: func(m *laravel.Middleware, _ *config.Config) {
				m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "test" }})
			},
		},
		laraveltest.Env(map[string]string{
			"DATABASE_URL": dsn,
			"APP_KEY":      "base64:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		}),
	)
}

func TestCollaborationPresenceAndHiddenFieldPrivacy(t *testing.T) {
	c := collabTestClient(t)

	// Manager joins and focuses the manager-only secret_note field.
	mgr := c.WithHeader("X-User-ID", "alice").WithHeader("X-User-Name", "Alice").WithHeader("X-Role", "manager")
	joined := mgr.PostJSON("/admin/_collab/presence", map[string]any{
		"target": "items/1",
		"client": "tab_alice_1",
		"mode":   "edit",
		"field":  "secret_note",
	}).AssertOK().JSON[map[string]any]()

	members := joined["members"].([]any)
	if len(members) != 1 || members[0].(map[string]any)["field"] != "secret_note" {
		t.Fatalf("expected manager to see focused secret_note, got %+v", members)
	}

	// Read-only clerk joins the same record, claiming mode=edit on title:
	// server clamps clerk to mode=view, field="", AND hides Alice's secret_note focus!
	clerk := c.WithHeader("X-User-ID", "bob").WithHeader("X-User-Name", "Bob Chen").WithHeader("X-Role", "clerk")
	clerkView := clerk.PostJSON("/admin/_collab/presence", map[string]any{
		"target": "items/1",
		"client": "tab_bob_1",
		"mode":   "edit",
		"field":  "title",
	}).AssertOK().JSON[map[string]any]()

	cMembers := clerkView["members"].([]any)
	if len(cMembers) != 2 {
		t.Fatalf("expected 2 members in presence, got %+v", cMembers)
	}
	for _, raw := range cMembers {
		m := raw.(map[string]any)
		if m["id"] == "alice" && (m["field"] != nil && m["field"] != "") {
			t.Fatalf("hidden field name leaked to clerk: %+v", m)
		}
		if m["id"] == "bob" && (m["mode"] != "view" || (m["field"] != nil && m["field"] != "")) {
			t.Fatalf("read-only clerk was not clamped to view mode: %+v", m)
		}
	}

	// When Alice moves focus to a public field ("title"), clerk CAN see it.
	mgr.PostJSON("/admin/_collab/presence", map[string]any{
		"target": "items/1",
		"client": "tab_alice_1",
		"mode":   "edit",
		"field":  "title",
	}).AssertOK()
	clerkAfter := clerk.PostJSON("/admin/_collab/presence", map[string]any{
		"target": "items/1",
		"client": "tab_bob_1",
		"mode":   "view",
	}).AssertOK().JSON[map[string]any]()
	sawTitle := false
	for _, raw := range clerkAfter["members"].([]any) {
		m := raw.(map[string]any)
		if m["id"] == "alice" && m["field"] == "title" {
			sawTitle = true
		}
	}
	if !sawTitle {
		t.Fatalf("expected clerk to see public field focus 'title', got %+v", clerkAfter["members"])
	}

	// Cross-tenant record access is refused with 404.
	c.WithHeader("X-Tenant", "t2").PostJSON("/admin/_collab/presence", map[string]any{
		"target": "items/1",
		"client": "tab_t2",
		"mode":   "view",
	}).AssertStatus(http.StatusNotFound)

	// Leaving removes Alice immediately.
	mgr.PostJSON("/admin/_collab/presence/leave", map[string]any{
		"target": "items/1",
		"client": "tab_alice_1",
	}).AssertOK()
	remaining := clerk.PostJSON("/admin/_collab/presence", map[string]any{
		"target": "items/1",
		"client": "tab_bob_1",
		"mode":   "view",
	}).AssertOK().JSON[map[string]any]()["members"].([]any)
	if len(remaining) != 1 || remaining[0].(map[string]any)["id"] != "bob" {
		t.Fatalf("expected only bob after alice left, got %+v", remaining)
	}
}

func TestCollaborationCommentsMentionsAndTenancy(t *testing.T) {
	c := collabTestClient(t)
	alice := c.WithHeader("X-User-ID", "alice").WithHeader("X-User-Name", "Alice")
	bob := c.WithHeader("X-User-ID", "bob").WithHeader("X-User-Name", "Bob Chen").WithHeader("X-Role", "clerk")

	// Empty and oversized comments return 422.
	alice.PostJSON("/admin/_collab/comments", map[string]any{"target": "items/1", "body": "   "}).AssertStatus(http.StatusUnprocessableEntity)
	alice.PostJSON("/admin/_collab/comments", map[string]any{"target": "items/1", "body": strings.Repeat("あ", 4001)}).AssertStatus(http.StatusUnprocessableEntity)

	// Alice posts a comment mentioning @Bob Chen.
	created := alice.PostJSON("/admin/_collab/comments", map[string]any{
		"target": "items/1",
		"body":   "Please verify delivery date @Bob Chen before 5pm.",
	}).AssertStatus(http.StatusCreated).JSON[map[string]any]()["comment"].(map[string]any)
	commentID := int64(created["id"].(float64))
	if created["mine"] != true || created["author_name"] != "Alice" {
		t.Fatalf("unexpected created comment: %+v", created)
	}

	// Bob receives a Bell notification with a link to the record!
	bobNotifs := bob.Get("/admin/notifications").AssertOK().JSON[map[string]any]()
	if int(bobNotifs["unread_count"].(float64)) != 1 {
		t.Fatalf("expected 1 unread mention notification for bob, got %+v", bobNotifs)
	}
	firstNotif := bobNotifs["notifications"].([]any)[0].(map[string]any)
	if !strings.Contains(fmt.Sprint(firstNotif["title"]), "Alice") {
		t.Fatalf("expected mention title from Alice, got %+v", firstNotif)
	}

	// Author herself does NOT receive a self-mention notification.
	aliceNotifs := alice.Get("/admin/notifications").AssertOK().JSON[map[string]any]()
	if int(aliceNotifs["unread_count"].(float64)) != 0 {
		t.Fatalf("expected 0 self-notifications for alice, got %+v", aliceNotifs)
	}

	// Bob can read the comment (mine=false), cannot edit or delete Alice's comment.
	listed := bob.Get("/admin/_collab/comments?target=items/1").AssertOK().JSON[map[string]any]()
	comments := listed["comments"].([]any)
	if len(comments) != 1 || comments[0].(map[string]any)["mine"] != false {
		t.Fatalf("unexpected listed comments for bob: %+v", comments)
	}
	editURL := fmt.Sprintf("/admin/_collab/comments/%d", commentID)
	bob.PutJSON(editURL, map[string]any{"target": "items/1", "body": "Hijack"}).AssertStatus(http.StatusForbidden)
	bob.Delete(editURL + "?target=items/1").AssertStatus(http.StatusForbidden)

	// Alice updates and then deletes her own comment.
	updated := alice.PutJSON(editURL, map[string]any{
		"target": "items/1",
		"body":   "Confirmed delivery date with @Bob Chen.",
	}).AssertOK().JSON[map[string]any]()["comment"].(map[string]any)
	if updated["edited"] != true || !strings.Contains(fmt.Sprint(updated["body"]), "Confirmed") {
		t.Fatalf("expected edited comment, got %+v", updated)
	}

	// Custom page comments are isolated by tenant too!
	alice.PostJSON("/admin/_collab/comments", map[string]any{
		"target": "page:settings",
		"body":   "Tenant 1 settings note",
	}).AssertStatus(http.StatusCreated)
	t2List := c.WithHeader("X-Tenant", "t2").WithHeader("X-User-ID", "mallory").Get("/admin/_collab/comments?target=page:settings").AssertOK().JSON[map[string]any]()
	if len(t2List["comments"].([]any)) != 0 {
		t.Fatalf("tenant 1 page comment leaked to tenant 2: %+v", t2List)
	}
	for _, rawM := range t2List["mentions"].([]any) {
		if rawM.(map[string]any)["id"] == "alice" {
			t.Fatalf("tenant 1 user leaked into tenant 2 mention directory: %+v", t2List["mentions"])
		}
	}

	alice.Delete(editURL + "?target=items/1").AssertOK()
	afterDel := bob.Get("/admin/_collab/comments?target=items/1").AssertOK().JSON[map[string]any]()
	if len(afterDel["comments"].([]any)) != 0 {
		t.Fatalf("expected 0 comments after delete, got %+v", afterDel)
	}
}

func TestCollaborationLiveStateAndRichTextMerge(t *testing.T) {
	c := collabTestClient(t)
	mgr := c.WithHeader("X-User-ID", "alice").WithHeader("X-User-Name", "Alice").WithHeader("X-Role", "manager")
	clerk := c.WithHeader("X-User-ID", "bob").WithHeader("X-User-Name", "Bob Chen").WithHeader("X-Role", "clerk")

	// Live state returns hidden fields to manager, strips them for clerk.
	mgrState := mgr.Get("/admin/_collab/state?target=items/1").AssertOK().JSON[map[string]any]()
	if mgrState["version"] == "" || mgrState["record"].(map[string]any)["secret_note"] != "VIP margin 42%" {
		t.Fatalf("unexpected manager live state: %+v", mgrState)
	}
	clerkState := clerk.Get("/admin/_collab/state?target=items/1").AssertOK().JSON[map[string]any]()
	if _, leaked := clerkState["record"].(map[string]any)["secret_note"]; leaked {
		t.Fatalf("secret_note leaked in _collab/state to clerk: %+v", clerkState)
	}

	// Seed rich-text collaborative document at rev 1.
	seed := mgr.Get("/admin/_collab/doc?target=items/1&field=body").AssertOK().JSON[map[string]any]()
	baseRev := int64(seed["rev"].(float64))
	if seed["content"] != "<p>納期: 12月15日 / 担当: 田中</p>" {
		t.Fatalf("unexpected initial doc seed: %+v", seed)
	}

	// Editor A updates delivery date from baseRev.
	resA := mgr.PostJSON("/admin/_collab/doc", map[string]any{
		"target":   "items/1",
		"client":   "tab_a",
		"field":    "body",
		"base_rev": baseRev,
		"content":  "<p>納期: 12月20日 / 担当: 田中</p>",
	}).AssertOK().JSON[map[string]any]()
	if resA["content"] != "<p>納期: 12月20日 / 担当: 田中</p>" {
		t.Fatalf("unexpected edit A result: %+v", resA)
	}

	// Editor B concurrently updates assignee from the SAME older baseRev!
	// Server 3-way merges both edits without dropping Editor A's change or breaking <p>...</p>.
	mgrB := c.WithHeader("X-User-ID", "carol").WithHeader("X-User-Name", "Carol").WithHeader("X-Role", "manager")
	resB := mgrB.PostJSON("/admin/_collab/doc", map[string]any{
		"target":   "items/1",
		"client":   "tab_b",
		"field":    "body",
		"base_rev": baseRev,
		"content":  "<p>納期: 12月15日 / 担当: 佐藤</p>",
	}).AssertOK().JSON[map[string]any]()
	if resB["content"] != "<p>納期: 12月20日 / 担当: 佐藤</p>" {
		t.Fatalf("expected 3-way merged HTML, got %q", resB["content"])
	}

	// Server-side HTML sanitizer strips scripts, event handlers, and javascript: links.
	san := mgr.PostJSON("/admin/_collab/doc", map[string]any{
		"target":   "items/1",
		"client":   "tab_a",
		"field":    "body",
		"base_rev": resB["rev"],
		"content":  `<script>alert(1)</script><p onclick="evil()"><a href="javascript:xss()">Safe</a></p>`,
	}).AssertOK().JSON[map[string]any]()
	if san["content"] != "<p><a>Safe</a></p>" {
		t.Fatalf("expected sanitized HTML '<p><a>Safe</a></p>', got %q", san["content"])
	}

	// Read-only user (clerk) and read-only field ("locked_code") are refused with 403.
	clerk.PostJSON("/admin/_collab/doc", map[string]any{
		"target":   "items/1",
		"client":   "tab_bob",
		"field":    "body",
		"base_rev": 1,
		"content":  "<p>Tamper</p>",
	}).AssertStatus(http.StatusForbidden)
	mgr.PostJSON("/admin/_collab/doc", map[string]any{
		"target":   "items/1",
		"client":   "tab_a",
		"field":    "locked_code",
		"base_rev": 1,
		"content":  "UNLOCKED",
	}).AssertStatus(http.StatusForbidden)
}

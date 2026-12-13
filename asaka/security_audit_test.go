package asaka

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.laravel.com/web"
)

func TestValidateSVGActiveContent(t *testing.T) {
	benign := `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16" fill="#06b6d4"/></svg>`
	if reason := validateSVGActiveContent([]byte(benign)); reason != "" {
		t.Fatalf("benign SVG rejected: %s", reason)
	}

	malicious := []struct {
		name string
		svg  string
	}{
		{"script tag", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
		{"onload handler", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect/></svg>`},
		{"animate onbegin", `<svg xmlns="http://www.w3.org/2000/svg"><animate onbegin="alert(1)" attributeName="x"/></svg>`},
		{"foreignObject", `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div>hi</div></foreignObject></svg>`},
		{"javascript href", `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><a xlink:href="javascript:alert(1)"><text>x</text></a></svg>`},
		{"data href", `<svg xmlns="http://www.w3.org/2000/svg"><image href="data:text/html,<script>alert(1)</script>"/></svg>`},
		{"doctype entity", `<!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg>&xxe;</svg>`},
	}
	for _, tc := range malicious {
		if reason := validateSVGActiveContent([]byte(tc.svg)); reason == "" {
			t.Errorf("%s: expected rejection, got allowed", tc.name)
		}
	}
}

func TestNotificationWithActionRejectsUnsafeURLs(t *testing.T) {
	n := Notify("Test").
		WithAction("Bad JS", "javascript:alert(1)").
		WithAction("Bad Data", "data:text/html,hi").
		WithAction("Bad ProtoRel", "//evil.example/phish").
		WithAction("Good Rel", "/admin/orders/1").
		WithAction("Good HTTPS", "https://example.com/ok")

	if len(n.Actions) != 2 {
		t.Fatalf("expected 2 safe actions, got %d: %+v", len(n.Actions), n.Actions)
	}
	if n.Actions[0].URL != "/admin/orders/1" || n.Actions[1].URL != "https://example.com/ok" {
		t.Fatalf("unexpected actions: %+v", n.Actions)
	}
}

func TestExtractFieldValuesIgnoresReadOnlyAndDisabled(t *testing.T) {
	res := &Resource{
		Slug:  "items",
		Table: "items",
		Fields: []Field{
			TextInput("name", "Name"),
			TextInput("role", "Role").MakeReadOnly(),
			TextInput("status", "Status").MakeDisabled(),
		},
	}
	cols, _, vals, errs := extractFieldValuesIn(New("Test", "/admin").tr(nil), res, map[string]any{
		"name":   "Widget",
		"role":   "super_admin",
		"status": "approved",
	}, "edit")
	if len(errs) != 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	if len(cols) != 1 || cols[0] != `"name"` || vals[0] != "Widget" {
		t.Fatalf("expected only name column, got cols=%v vals=%v", cols, vals)
	}
}

func TestTenantSwitchFailsClosedWithoutListTenants(t *testing.T) {
	p := New("Tenant", "/admin").WithoutAuth().WithTenancy("tenant_id", TenantConfig{})
	h := mountTestKernel(t, p)
	rec := doReq(h, http.MethodPost, "/admin/tenant/switch", map[string]any{"tenant_id": "2"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when ListTenants is nil, got %d", rec.Code)
	}
}

func TestInlineUpdateRejectsReadOnlyDisabledSkipSaveHiddenOnEdit(t *testing.T) {
	res := &Resource{
		Slug:  "items",
		Table: "items",
		Fields: []Field{
			TextInput("ro", "RO").MakeReadOnly(),
			TextInput("dis", "Dis").MakeDisabled(),
			TextInput("skip", "Skip").MakeDehydrated(false),
			Field{Name: "create_only", Label: "Create Only", Type: "text", HiddenOn: "edit"},
		},
	}
	p := New("Test", "/admin").WithoutAuth().WithDialect(DialectSQLite).Register(res)
	h := mountTestKernel(t, p)

	for _, field := range []string{"ro", "dis", "skip", "create_only"} {
		rec := doReq(h, http.MethodPatch, "/admin/items/1/inline", map[string]any{"field": field, "value": "tampered"})
		if rec.Code != http.StatusForbidden {
			t.Errorf("field %q: expected 403 Forbidden, got %d", field, rec.Code)
		}
	}
}

func TestWithAuthGuardHasNotificationAccountsAndNoBroadcast(t *testing.T) {
	p := New("Guarded", "/admin").WithAuthGuard(func(*web.Request) *web.Response { return nil })
	if !p.hasNotificationAccounts() {
		t.Fatal("expected WithAuthGuard panel to have notification accounts")
	}
	if p.allowsBroadcastNotifications() {
		t.Fatal("expected WithAuthGuard panel to disallow broadcast notifications by default")
	}
	req := web.NewRequest(httptest.NewRequest(http.MethodGet, "/admin/notifications", nil))
	scope := p.notificationScope("$1")
	if strings.Contains(scope, `"recipient_id" = ''`) {
		t.Fatalf("expected fail-closed scope for WithAuthGuard panel, got %q", scope)
	}
	_ = req
}

func TestPlanBackupExcludesCanViewRecordResources(t *testing.T) {
	p := New("Backup", "/admin").WithoutAuth().Register(
		&Resource{
			Slug:  "public_items",
			Table: "public_items",
		},
		&Resource{
			Slug:  "secret_items",
			Table: "secret_items",
			Policy: Policy{
				CanViewRecord: func(*web.Request, map[string]any) bool { return false },
			},
		},
	)
	p.BackupEnabled = true
	req := web.NewRequest(httptest.NewRequest(http.MethodGet, "/admin/backup.sql.gz", nil))
	plan, resp := p.planBackup(req)
	if resp != nil {
		t.Fatalf("unexpected abort response: %v", resp)
	}
	if len(plan.tables) != 1 || plan.tables[0].table != "public_items" {
		t.Fatalf("expected only public_items in backup plan, got %+v", plan.tables)
	}
	if len(plan.excluded) != 1 || plan.excluded[0] != "secret_items" {
		t.Fatalf("expected secret_items in excluded list, got %+v", plan.excluded)
	}
}

func TestAsyncExportRefusesCanViewRecordResources(t *testing.T) {
	res := &Resource{
		Slug:  "secret_items",
		Table: "secret_items",
		Policy: Policy{
			CanViewRecord: func(*web.Request, map[string]any) bool { return false },
		},
	}
	p := New("Export", "/admin").WithoutAuth().WithDialect(DialectSQLite).Register(res)
	h := mountTestKernel(t, p)
	rec := doReq(h, http.MethodPost, "/admin/secret_items/export-async", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for async export on CanViewRecord resource, got %d", rec.Code)
	}
}

func TestNeutralizeCSVCellLeadingWhitespaceAndNewline(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"=1+1", "'=1+1"},
		{" =HYPERLINK(\"http://evil\")", "' =HYPERLINK(\"http://evil\")"},
		{"\n=CMD()", "'\n=CMD()"},
		{"  +123", "'  +123"},
		{"  -123", "'  -123"},
		{"  @SUM(A1)", "'  @SUM(A1)"},
		{"  normal text", "  normal text"},
	}
	for _, tc := range cases {
		if got := neutralizeCSVCell(tc.in); got != tc.want {
			t.Errorf("neutralizeCSVCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestInfolistEntryWithURLRejectsUnsafeSchemes(t *testing.T) {
	bad := TextEntry("link", "Link").WithURL("javascript:alert(1)", true)
	if bad.URL != "" {
		t.Fatalf("expected unsafe URL rejected, got %q", bad.URL)
	}
	good := TextEntry("link", "Link").WithURL("https://example.com", true)
	if good.URL != "https://example.com" {
		t.Fatalf("expected https URL allowed, got %q", good.URL)
	}
}

func TestPresenceHubPreventsCrossUserEviction(t *testing.T) {
	hub := &presenceHub{rooms: make(map[string]*presenceRoom)}
	now := time.Now()
	hub.upsert("scope", PresenceMember{Client: "tab-1", ID: "user-a", Name: "Alice", Mode: "view"}, now)
	if _, removed := hub.leave("scope", "user-b", "tab-1", now); removed {
		t.Fatal("user-b must not be able to evict user-a's presence")
	}
	if members := hub.list("scope", now); len(members) != 1 || members[0].ID != "user-a" {
		t.Fatalf("expected user-a still present, got %+v", members)
	}
	if _, removed := hub.leave("scope", "user-a", "tab-1", now); !removed {
		t.Fatal("user-a should be able to leave their own presence")
	}
}

func TestPanelMetaHidesRuntimeInternalsWhenUnauthenticated(t *testing.T) {
	p := New("Team", "/team").WithAuthGuard(func(*web.Request) *web.Response { return nil })
	p.BackupEnabled = true
	req := web.NewRequest(httptest.NewRequest(http.MethodGet, "/team/login", nil))
	meta := p.panelMeta(req)
	if _, ok := meta["goroutines"]; ok {
		t.Fatalf("expected goroutines omitted when unauthenticated, got %v", meta["goroutines"])
	}
	if _, ok := meta["backup_enabled"]; ok {
		t.Fatalf("expected backup_enabled omitted when unauthenticated, got %v", meta["backup_enabled"])
	}
}

func TestRequireVersionRejectsMissingVersionOnUpdateAndInline(t *testing.T) {
	res := &Resource{
		Slug:           "items",
		Table:          "items",
		RequireVersion: true,
		Fields:         []Field{TextInput("name", "Name")},
	}
	p := New("Strict", "/admin").WithoutAuth().WithDialect(DialectSQLite).Register(res)
	h := mountTestKernel(t, p)

	rec := doReq(h, http.MethodPut, "/admin/items/1", map[string]any{"name": "New"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT without _version: expected 422, got %d", rec.Code)
	}
	rec = doReq(h, http.MethodPatch, "/admin/items/1/inline", map[string]any{"field": "name", "value": "New"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH /inline without expected: expected 422, got %d", rec.Code)
	}
}

func TestNotificationHubIsolatesPanels(t *testing.T) {
	hub := newNotificationHub()
	chAdmin, unsubAdmin := hub.subscribePanel("admin", "1", false)
	defer unsubAdmin()
	chTeam, unsubTeam := hub.subscribePanel("team", "1", false)
	defer unsubTeam()

	hub.publishPanel("team", "1", Notification{Title: "Team only"})

	select {
	case got := <-chTeam:
		if got.Title != "Team only" {
			t.Fatalf("unexpected team notification: %+v", got)
		}
	default:
		t.Fatal("expected team subscriber to receive team notification")
	}

	select {
	case leaked := <-chAdmin:
		t.Fatalf("admin subscriber received team notification: %+v", leaked)
	default:
	}
}

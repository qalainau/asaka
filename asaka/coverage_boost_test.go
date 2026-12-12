package asaka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

func newTestAppCtx(t *testing.T) (*laravel.App, context.Context) {
	t.Helper()
	app, err := laravel.New(laravel.Options{Config: config.Default()})
	if err != nil {
		t.Fatalf("laravel.New failed: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app, app.Context(context.Background())
}

func mountTestKernel(t *testing.T, p *Panel) http.Handler {
	t.Helper()
	app, _ := newTestAppCtx(t)
	r := routing.New()
	if p.Guard == nil && (p.Auth == nil || !p.Auth.Enabled) {
		p.WithoutAuth()
	}
	p.Mount(r)
	h, err := r.Handler()
	if err != nil {
		t.Fatalf("mount failed: %v", err)
	}
	wrapped := h.Through(middleware.StartSession{Store: session.NewMemoryStore(time.Hour)})
	return &web.Kernel{
		Handler: wrapped,
		Scope: func(req *web.Request) context.Context {
			return app.Context(req.Context())
		},
	}
}

func doReq(h http.Handler, method, path string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		switch v := body.(type) {
		case string:
			buf.WriteString(v)
		case []byte:
			buf.Write(v)
		default:
			_ = json.NewEncoder(&buf).Encode(v)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestInfolistBuildersAndEffectiveInfolist(t *testing.T) {
	opts := []Option{
		{Value: "open", Label: "Open", Color: "emerald"},
		{Value: "closed", Label: "Closed"},
	}

	e1 := TextEntry("title", "Title").
		MakeCopyable().
		MakeBadge().
		WithColor("sky").
		WithIcon("file-text").
		WithLimit(50).
		WithPlaceholder("-").
		WithPrefix("#").
		WithSuffix("!").
		MakeSpanFull().
		WithLanguage("go").
		MakeCircular().
		WithSize(48).
		WithURL("https://example.com", true)

	if !e1.Copyable || !e1.Badge || e1.Color != "sky" || e1.Icon != "file-text" || e1.Limit != 50 ||
		e1.Placeholder != "-" || e1.Prefix != "#" || e1.Suffix != "!" || !e1.SpanFull ||
		e1.Language != "go" || !e1.Circular || e1.Size != 48 || e1.URL != "https://example.com" || !e1.OpenInNewTab {
		t.Fatalf("unexpected entry fields: %+v", e1)
	}

	entries := []InfolistEntry{
		BadgeEntry("status", "Status", opts),
		IconEntry("kind", "Kind"),
		BooleanEntry("active", "Active"),
		ImageEntry("avatar", "Avatar"),
		ColorEntry("accent", "Accent"),
		MoneyEntry("total", "Total"),
		DateEntry("created_at", "Created"),
		KeyValueEntry("meta", "Meta"),
		CodeEntry("payload", "Payload"),
		RepeatableEntry("items", "Items", TextEntry("sku", "SKU")),
	}
	if len(entries) != 10 || entries[0].Colors["open"] != "emerald" || entries[0].Labels["closed"] != "Closed" {
		t.Fatalf("unexpected badge entry: %+v", entries[0])
	}

	nodes := Infolist(
		InfoSection("General",
			InfoTabs(
				InfoTab("Overview", e1.Node()).WithIcon("info"),
				InfoTab("Extra",
					InfoGrid(2, EntryNode(entries[1]), EntryNode(entries[2])).WithColumns(3),
				),
			),
			InfoSplit(
				InfoFieldset("Metadata", EntryNode(entries[7])).
					WithDescription("Key-value pairs").
					MakeCollapsible().
					MakeCollapsed().
					MakeAside().
					VisibleWhen("status", "==", "open"),
			),
		),
	)
	if len(nodes) != 1 || nodes[0].Kind != "section" {
		t.Fatalf("unexpected infolist nodes: %+v", nodes)
	}

	var nilRes *Resource
	if nilRes.EffectiveInfolist() != nil {
		t.Fatal("expected nil EffectiveInfolist for nil resource")
	}

	customRes := &Resource{InfolistSchema: nodes}
	if len(customRes.EffectiveInfolist()) != 1 {
		t.Fatal("expected custom InfolistSchema to be returned as-is")
	}

	synthRes := &Resource{
		SingularLabel: "Order",
		Columns: []Column{
			{Name: "code", Label: "Code"},
			BadgeColumn("status", "Status", opts),
		},
		Fields: []Field{
			TextInput("code", "Code"), // duplicate of column, skipped
			HiddenInput("secret_id"),
			PasswordInput("password", "Password"),
			CheckboxInput("is_paid", "Paid"),
			ToggleInput("is_vip", "VIP"),
			ColorPickerInput("color", "Color"),
			KeyValueInput("meta", "Meta"),
			CodeEditorInput("json_body", "JSON").WithLanguage("json"),
			TextareaInput("notes", "Notes"),
			RichEditorInput("html", "HTML"),
			MarkdownEditorInput("md", "Markdown"),
			DateInput("due_date", "Due Date"),
			DateTimeInput("shipped_at", "Shipped At"),
			BelongsToSelect("customer_id", "Customer", "customers", "company_name"),
		},
	}
	eff := synthRes.EffectiveInfolist()
	if len(eff) != 1 || eff[0].Label != "Order Details" || len(eff[0].Children) < 10 {
		t.Fatalf("unexpected synthesized infolist: %+v", eff)
	}
}

func TestSchemaAndSchemaTreeBuilders(t *testing.T) {
	opts := []Option{{Value: "a", Label: "A", Color: "emerald"}, {Value: "b", Label: "B"}}

	// Policy default + custom
	var defaultPol Policy
	if !defaultPol.AllowsView(nil) || !defaultPol.AllowsCreate(nil) || !defaultPol.AllowsUpdate(nil) || !defaultPol.AllowsDelete(nil) ||
		!defaultPol.AllowsViewRecord(nil, nil) || !defaultPol.AllowsUpdateRecord(nil, nil) || !defaultPol.AllowsDeleteRecord(nil, nil) {
		t.Fatal("default policy should allow all")
	}
	denyPol := Policy{
		CanView:         func(*web.Request) bool { return false },
		CanCreate:       func(*web.Request) bool { return false },
		CanUpdate:       func(*web.Request) bool { return false },
		CanDelete:       func(*web.Request) bool { return false },
		CanViewRecord:   func(*web.Request, map[string]any) bool { return true },
		CanUpdateRecord: func(*web.Request, map[string]any) bool { return true },
		CanDeleteRecord: func(*web.Request, map[string]any) bool { return true },
	}
	if denyPol.AllowsViewRecord(nil, nil) || denyPol.AllowsUpdateRecord(nil, nil) || denyPol.AllowsDeleteRecord(nil, nil) || denyPol.AllowsCreate(nil) {
		t.Fatal("deny policy should block record abilities when base ability is false")
	}
	recDenyPol := Policy{
		CanViewRecord:   func(*web.Request, map[string]any) bool { return false },
		CanUpdateRecord: func(*web.Request, map[string]any) bool { return false },
		CanDeleteRecord: func(*web.Request, map[string]any) bool { return false },
	}
	if recDenyPol.AllowsViewRecord(nil, nil) || recDenyPol.AllowsUpdateRecord(nil, nil) || recDenyPol.AllowsDeleteRecord(nil, nil) {
		t.Fatal("record-level deny policy should block")
	}

	// Columns
	cols := []Column{
		TextColumn("name", "Name").MakeSortable().MakeSearchable().MakeEditable().MakeCopyable().
			MakeToggleable(true).WithDescriptionCol("desc").WithPrefix("$").WithSuffix("USD").
			WithLimit(20).MakeWrap().WithTooltip("tip").WithPlaceholder("none").WithURLCol("url").MakeCircular().
			SummarizeSum().SummarizeAvg().SummarizeCount().SummarizeRange(),
		BadgeColumn("status", "Status", opts),
		MoneyColumn("amount", "Amount"),
		DateColumn("created_at", "Created"),
		BelongsToColumn("customer_id", "Customer", "customers", "name"),
		IconColumn("icon", "Icon"),
		BooleanColumn("active", "Active"),
		ImageColumn("avatar", "Avatar"),
		ColorColumn("color", "Color"),
		ToggleColumn("enabled", "Enabled"),
		CheckboxColumn("checked", "Checked"),
		SelectColumn("tier", "Tier", opts),
		TextInputColumn("code", "Code"),
	}
	if len(cols) != 13 || cols[0].Summarize != "range" || !cols[0].ToggledHiddenByDefault {
		t.Fatalf("unexpected columns: %+v", cols[0])
	}

	// Actions
	act := NewAction("approve", "Approve").
		WithIcon("check").
		WithTone("emerald").
		WithGroup("Workflow").
		WithConfirm("Sure?").
		WithModal("Approve?", "Desc", "Yes").
		AsSlideOver().
		WithForm(TextInput("reason", "Reason").Node()).
		WithRun(func(context.Context, []int64) (string, error) { return "ok", nil }).
		WithRunForm(func(context.Context, []int64, map[string]any) (string, error) { return "ok", nil }).
		WithVisible(func(map[string]any) bool { return true }).
		WithDisabled(func(map[string]any) bool { return false }).
		WithURL("https://example.com", true).
		WithURLFunc(func(map[string]any) string { return "/x" }, true)
	if !act.RequiresConfirmation || !act.SlideOver || !act.OpenInNewTab || act.Group != "Workflow" {
		t.Fatalf("unexpected action: %+v", act)
	}

	// Filters
	f1 := SelectFilter("status", "Status", opts)
	f2 := DateRangeFilter("created_at", "Created")
	f3 := NumberRangeFilter("amount", "Amount")
	f4 := TernaryFilter("active", "Active", "", "")
	f5 := TernaryFilter("vip", "VIP", "VIP", "Standard")
	f6 := CustomFilter("high", "High", `"amount" > $1`, 100)
	if f1.Type != "select" || f2.Type != "date_range" || f3.Type != "number_range" || f4.TrueLabel != "Yes" || f4.FalseLabel != "No" || f5.TrueLabel != "VIP" || f6.Type != "custom" {
		t.Fatalf("unexpected filters")
	}

	// Fields
	fields := []Field{
		TextInput("name", "Name").MakeRequired().MakeUnique().MakeSearchable().MakeInline().MakeSpanFull().
			WithColumns(2).WithMin(2).WithMax(50).WithStep(0.5).WithPlaceholder("p").WithDefault("d").
			InSection("Main").WithHelperText("help").WithHint("hint").WithPrefix("pre").WithSuffix("suf").
			MakeDisabled().MakeReadOnly().MakeDehydrated(false).MakeHiddenOn("edit").MakeLive(250).
			WithValidator(func(any) string { return "" }).
			WithAfterStateUpdated(func(context.Context, map[string]any, func(string, any)) {}).
			WithOptionsResolver(func(context.Context, map[string]any) ([]Option, error) { return opts, nil }),
		EmailInput("email", "Email"),
		NumberInput("qty", "Qty"),
		PasswordInput("pw", "PW"),
		DateInput("d", "D"),
		DateTimeInput("dt", "DT"),
		TimeInput("tm", "TM"),
		TextareaInput("bio", "Bio"),
		SelectInput("sel", "Sel", opts).MakeMultiple(),
		BelongsToSelect("cust", "Cust", "customers", "name").MakeAsyncSearch().WithCreateOptionForm(TextInput("name", "Name").Node()),
		CheckboxInput("cb", "CB"),
		ToggleInput("tg", "TG"),
		CheckboxListInput("cbl", "CBL", opts),
		RadioInput("rad", "Rad", opts),
		FileUploadInput("file", "File").WithAccept("image/*").WithMaxSizeKB(1024),
		RichEditorInput("rich", "Rich"),
		MarkdownEditorInput("md", "MD"),
		BuilderInput("content", "Content", Block("text", "Text", TextInput("body", "Body"))).WithAddLabel("New"),
		TagsInput("tags", "Tags").WithSuggestions("go", "sql"),
		KeyValueInput("kv", "KV").WithKeyLabel("K").WithValueLabel("V"),
		ColorPickerInput("col", "Col"),
		ToggleButtonsInput("tb", "TB", opts).MakeMultiple(),
		SliderInput("sl", "SL"),
		CodeEditorInput("code", "Code").WithLanguage("yaml"),
		HiddenInput("hid"),
		CustomField("cf", "CF", "MyWidget"),
		Repeater("rep", "Rep", TextInput("item", "Item")).WithAddLabel("Add"),
	}
	if len(fields) != 27 || !fields[0].SkipSave || fields[0].LiveDebounceMs != 250 {
		t.Fatalf("unexpected fields")
	}

	// SchemaTree
	schema := Schema(
		Section("Sec",
			Tabs(
				Tab("T1", Grid(2, fields[0].Node()).WithColumns(2)),
				Tab("T2", Wizard(WizardStep("S1", Fieldset("FS", Split(
					Callout("Note", "Body", ""),
					PlaceholderNode("Info", "Static"),
					FieldNode(fields[1]),
				))))),
			),
		).WithDescription("Desc").WithIcon("layers").MakeCollapsible().MakeCollapsed().MakeAside().
			VisibleWhen("status", "==", "open").
			VisibleWhenIn("status", "open", "pending").
			RequiredWhen("status", "==", "open").
			DisabledWhen("status", "==", "closed"),
	)
	res := &Resource{FormSchema: schema}
	if len(res.EffectiveFields()) != 2 {
		t.Fatalf("expected 2 fields in schema tree, got %d", len(res.EffectiveFields()))
	}
	var nilRes *Resource
	if nilRes.EffectiveFields() != nil {
		t.Fatal("expected nil EffectiveFields on nil resource")
	}
	rt := RelationTab{FormSchema: Schema(TextInput("a", "A").Node())}
	if len(rt.EffectiveFields()) != 1 {
		t.Fatal("expected 1 field on RelationTab.EffectiveFields")
	}
	rtFlat := RelationTab{Fields: []Field{TextInput("b", "B")}}
	if len(rtFlat.EffectiveFields()) != 1 {
		t.Fatal("expected 1 flat field on RelationTab.EffectiveFields")
	}
}

func TestWidgetsBuildersAndResolve(t *testing.T) {
	if resolveWidgets(context.Background(), nil, nil) != nil {
		t.Fatal("expected nil for empty widgets")
	}

	w1 := StatsWidget("s1", "Stats", func(context.Context, map[string]string) ([]WidgetStat, error) {
		return []WidgetStat{{Label: "Users", Value: "42"}}, nil
	}).WithDescription("KPIs").WithColumnSpan(2).WithSort(1).WithPolling(30).WithAction("View", "/admin/users")

	w2 := ChartWidget("c1", "Revenue", "", func(context.Context, map[string]string) (ChartData, error) {
		return ChartData{Labels: []string{"Jan"}, Datasets: []ChartDataset{{Label: "USD", Data: []float64{10}}}}, nil
	})
	if w2.ChartType != "bar" {
		t.Fatalf("expected default bar chartType, got %q", w2.ChartType)
	}

	w3 := TableWidget("t1", "Recent", []Column{TextColumn("name", "Name")}, func(context.Context, map[string]string) ([]map[string]any, error) {
		return []map[string]any{{"name": "Acme"}}, nil
	})

	wErr := StatsWidget("s_err", "Err", func(context.Context, map[string]string) ([]WidgetStat, error) {
		return nil, errors.New("boom")
	})

	out := resolveWidgets(context.Background(), []Widget{w1, w2, w3, wErr}, map[string]string{"range": "7d"})
	if len(out) != 4 || len(out[0].Stats) != 1 || out[1].Chart == nil || len(out[2].Rows) != 1 || out[3].Stats != nil {
		t.Fatalf("unexpected resolved widgets: %+v", out)
	}
}

func TestPanelMetaNavigationAndHelpers(t *testing.T) {
	p := New("HQ", "/").WithBrandLogo("/logo.png").WithQueryTimeout(3*time.Second).
		WithTenancy("tenant_id", TenantConfig{
			ListTenants: func(context.Context) ([]TenantOption, error) {
				return []TenantOption{{ID: "t1", Name: "Acme"}}, nil
			},
		})
	if p.idKey() != "admin" {
		t.Fatalf("expected idKey admin for /, got %q", p.idKey())
	}
	p.ID = "custom"
	if p.idKey() != "custom" {
		t.Fatalf("expected custom idKey, got %q", p.idKey())
	}

	p.Register(&Resource{
		Slug:           "orders",
		Table:          "orders",
		Label:          "Orders",
		SingularLabel:  "Order",
		NavigationSort: 2,
		NavigationBadge: func(context.Context) (string, string) {
			return "5", "amber"
		},
	})
	p.RegisterPages(&Page{Slug: "reports", Title: "Reports", NavigationSort: 1})

	ctx, cancel := p.queryCtx(nil)
	cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("expected deadline on queryCtx")
	}
	pZero := New("Z", "/z").WithQueryTimeout(0)
	ctx2, cancel2 := pZero.queryCtx(context.Background())
	cancel2()
	if _, ok := ctx2.Deadline(); !ok {
		t.Fatal("expected default deadline on zero timeout")
	}

	_, appCtx := newTestAppCtx(t)
	nav := p.Navigation(appCtx)
	if len(nav) != 2 || nav[0].Slug != "reports" || nav[1].Badge != "5" {
		t.Fatalf("unexpected nav: %+v", nav)
	}

	meta := p.panelMeta(nil)
	if meta["brand_logo"] != "/logo.png" || meta["tenancy"] == nil {
		t.Fatalf("unexpected panelMeta: %+v", meta)
	}
	// sharedPageProps calls r.Session() and p.navigation(r), so run it through a mounted route with StartSession + Scope.
	r := routing.New()
	r.Get("/_test/props", func(req *web.Request) *web.Response {
		props := p.sharedPageProps(req)
		return web.JSON(map[string]any{"has_panel": props["panel"] != nil, "has_nav": props["nav"] != nil})
	})
	app, _ := newTestAppCtx(t)
	h, err := r.Handler()
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	k := &web.Kernel{
		Handler: h.Through(middleware.StartSession{Store: session.NewMemoryStore(time.Hour)}),
		Scope:   func(req *web.Request) context.Context { return app.Context(req.Context()) },
	}
	if rec := doReq(k, http.MethodGet, "/_test/props", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"has_panel":true`) {
		t.Fatalf("unexpected sharedPageProps response: %d %s", rec.Code, rec.Body.String())
	}

	// WithGuard exported wrapper
	guarded := p.WithGuard(func(*web.Request) *web.Response { return web.Text("ok") })
	if guarded == nil {
		t.Fatal("expected non-nil guarded handler")
	}
}

func TestTenancyHandlersAndSession(t *testing.T) {
	tenants := []TenantOption{{ID: "t1", Name: "Team One"}, {ID: "t2", Name: "Team Two"}}
	p := New("TenantApp", "/admin").WithTenancy("tenant_id", TenantConfig{
		Label: "Team",
		ListTenants: func(context.Context) ([]TenantOption, error) {
			return tenants, nil
		},
		CreateTenant: func(_ context.Context, name string) (*TenantOption, error) {
			if name == "fail" {
				return nil, errors.New("db error")
			}
			tenant := TenantOption{ID: "t3", Name: name}
			tenants = append(tenants, tenant)
			return &tenant, nil
		},
	})
	if id, ok := p.SelectedTenantID(nil); ok || id != "" {
		t.Fatal("expected empty SelectedTenantID for nil req")
	}

	h := mountTestKernel(t, p)

	// Empty tenant_id -> 400
	rec := doReq(h, http.MethodPost, "/admin/tenant/switch", map[string]any{"tenant_id": ""})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	// Forbidden tenant -> 403
	rec = doReq(h, http.MethodPost, "/admin/tenant/switch", map[string]any{"tenant_id": "t999"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	// Valid tenant -> 302
	rec = doReq(h, http.MethodPost, "/admin/tenant/switch", map[string]any{"tenant_id": "t2"})
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}

	// Create tenant: empty name -> 422
	rec = doReq(h, http.MethodPost, "/admin/tenant/create", map[string]any{"name": ""})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	// Create tenant: error -> 500
	rec = doReq(h, http.MethodPost, "/admin/tenant/create", map[string]any{"name": "fail"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	// Create tenant: valid -> 302
	rec = doReq(h, http.MethodPost, "/admin/tenant/create", map[string]any{"name": "Team Three"})
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}

	// CreateTenant nil -> 403
	pNoCreate := New("NoCreate", "/nc").WithTenancy("tenant_id", TenantConfig{})
	hNC := mountTestKernel(t, pNoCreate)
	rec = doReq(hNC, http.MethodPost, "/nc/tenant/create", map[string]any{"name": "X"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when CreateTenant nil, got %d", rec.Code)
	}
}

func TestAuthConfigValidationAndHandlers(t *testing.T) {
	var nilCfg *AuthConfig
	if nilCfg.table() != "users" || nilCfg.nameCol() != "name" || nilCfg.emailCol() != "email" || nilCfg.passCol() != "password" {
		t.Fatal("unexpected nil AuthConfig defaults")
	}
	customCfg := &AuthConfig{Table: "admins", NameColumn: "full_name", EmailColumn: "mail", PasswordColumn: "pass_hash"}
	if customCfg.table() != "admins" || customCfg.nameCol() != "full_name" || customCfg.emailCol() != "mail" || customCfg.passCol() != "pass_hash" {
		t.Fatal("unexpected custom AuthConfig columns")
	}

	// validateProfilePayload
	name, email, pw, errs := validateProfilePayload(map[string]any{"name": "  ", "email": "bad", "password": "short"})
	if len(errs) != 3 || name != "" || email != "bad" || pw != "short" {
		t.Fatalf("unexpected profile validation errors: %+v", errs)
	}
	name, email, pw, errs = validateProfilePayload(map[string]any{"name": " Alice ", "email": "a@b.com", "password": "  secret123  "})
	if len(errs) != 0 || name != "Alice" || email != "a@b.com" || pw != "  secret123  " {
		t.Fatalf("expected valid profile payload with preserved password whitespace, got errs=%+v pw=%q", errs, pw)
	}

	p := New("AuthPanel", "/auth").WithAuth(AuthConfig{
		EnableRegistration: true,
		EnableProfile:      true,
		Authenticate: func(_ context.Context, email, password string) (*AuthUser, error) {
			if email == "admin@example.com" && password == "secret123" {
				return &AuthUser{ID: 7, Name: "Admin", Email: email}, nil
			}
			return nil, errors.New("invalid")
		},
		LoadUser: func(_ context.Context, id int64) (*AuthUser, error) {
			if id == 7 {
				return &AuthUser{ID: 7, Name: "Admin", Email: "admin@example.com"}, nil
			}
			return nil, errors.New("not found")
		},
	})
	h := mountTestKernel(t, p)

	// Missing credentials -> 422
	rec := doReq(h, http.MethodPost, "/auth/login", map[string]any{"email": "", "password": ""})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	// Wrong credentials -> 422
	rec = doReq(h, http.MethodPost, "/auth/login", map[string]any{"email": "admin@example.com", "password": "wrong"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	// Valid login -> 302 + session cookie
	rec = doReq(h, http.MethodPost, "/auth/login", map[string]any{"email": "admin@example.com", "password": "secret123"})
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on valid login, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()

	// Logged-in GET /auth/login redirects to /auth
	rec = doReq(h, http.MethodGet, "/auth/login", nil, cookies...)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 for authenticated login page, got %d", rec.Code)
	}
	// Logged-in GET /auth/register redirects to /auth
	rec = doReq(h, http.MethodGet, "/auth/register", nil, cookies...)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 for authenticated register page, got %d", rec.Code)
	}
	// Profile update validation error -> 422
	rec = doReq(h, http.MethodPut, "/auth/profile", map[string]any{"name": "", "email": "bad"}, cookies...)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on invalid profile update, got %d", rec.Code)
	}
	// Register submit validation error -> 422
	rec = doReq(h, http.MethodPost, "/auth/register", map[string]any{"name": "", "email": "bad", "password": "123"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on invalid register, got %d", rec.Code)
	}
	// Logout -> 302 to /auth/login
	rec = doReq(h, http.MethodPost, "/auth/logout", nil, cookies...)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/auth/login" {
		t.Fatalf("expected 302 to /auth/login, got %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestCustomPageHandlers(t *testing.T) {
	allow := true
	p := New("PagesPanel", "/admin")
	p.RegisterPages(
		&Page{
			Slug:       "settings",
			Title:      "Settings",
			CanAccess:  func(*web.Request) bool { return allow },
			FormSchema: Schema(TextInput("site_name", "Site Name").MakeRequired().Node()),
			LoadState:  func(context.Context) (map[string]any, error) { return map[string]any{"site_name": "Asaka"}, nil },
			OnSubmit: func(_ context.Context, data map[string]any) (string, error) {
				if data["site_name"] == "err" {
					return "", errors.New("save failed")
				}
				return "", nil
			},
			HeaderActions: []Action{
				NewAction("clear_cache", "Clear Cache").WithRun(func(context.Context, []int64) (string, error) {
					return "", nil
				}),
				NewAction("send_test", "Send Test").
					WithForm(EmailInput("to", "To").MakeRequired().Node()).
					WithRunForm(func(_ context.Context, _ []int64, data map[string]any) (string, error) {
						if data["to"] == "fail@example.com" {
							return "", errors.New("smtp failed")
						}
						return "Sent!", nil
					}),
				NewAction("no_runner", "No Runner"),
			},
		},
		&Page{
			Slug:  "readonly",
			Title: "ReadOnly",
		},
	)
	h := mountTestKernel(t, p)

	// Submit validation error -> 422
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings", map[string]any{"site_name": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	// Submit error -> 500
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings", map[string]any{"site_name": "err"}); rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	// Submit success -> 302
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings", map[string]any{"site_name": "Asaka Pro"}); rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	// Readonly page submit -> 405
	if rec := doReq(h, http.MethodPost, "/admin/pages/readonly", map[string]any{}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}

	// Custom page actions
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/unknown", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/clear_cache", map[string]any{}); rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/send_test", map[string]any{"data": map[string]any{"to": ""}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/send_test", map[string]any{"data": map[string]any{"to": "fail@example.com"}}); rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/send_test", map[string]any{"data": map[string]any{"to": "ok@example.com"}}); rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/no_runner", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}

	// CanAccess = false -> 403
	allow = false
	if rec := doReq(h, http.MethodGet, "/admin/pages/settings", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/pages/settings/actions/clear_cache", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
}

func TestReactivityAndTableFeatureAndRelationEdgeCases(t *testing.T) {
	allow := true
	p := New("ReactPanel", "/admin")
	res := &Resource{
		Slug:          "products",
		Table:         "products",
		Label:         "Products",
		SingularLabel: "Product",
		SoftDeletes:   true,
		ReorderColumn: "sort_order",
		Policy: Policy{
			CanView:   func(*web.Request) bool { return allow },
			CanCreate: func(*web.Request) bool { return allow },
			CanUpdate: func(*web.Request) bool { return allow },
			CanDelete: func(*web.Request) bool { return allow },
		},
		Tabs: []TableTab{
			{Key: "all", Label: "All"},
			{Key: "active", Label: "Active", WhereSQL: `"status" = $1`, WhereArgs: []any{"active"}},
		},
		Fields: []Field{
			TextInput("name", "Name").WithAfterStateUpdated(func(_ context.Context, state map[string]any, set func(string, any)) {
				set("slug", strings.ToLower(state["name"].(string)))
			}),
			TextInput("slug", "Slug"),
			SelectInput("category", "Category", []Option{{Value: "a", Label: "A"}}).
				WithOptionsResolver(func(_ context.Context, state map[string]any) ([]Option, error) {
					if state["q"] == "err" {
						return nil, errors.New("resolver failed")
					}
					return []Option{{Value: "books", Label: "Books"}}, nil
				}),
			SelectInput("static_sel", "Static", []Option{{Value: "x", Label: "X"}}),
			BelongsToSelect("brand_id", "Brand", "brands", "name").
				WithCreateOptionForm(TextInput("name", "Name").MakeRequired().Node()),
		},
		Relations: []RelationTab{
			{
				Slug:       "reviews",
				Label:      "Reviews",
				Table:      "reviews",
				ForeignKey: "product_id",
				CanCreate:  true,
				CanUpdate:  true,
				CanDelete:  true,
				Fields:     []Field{TextInput("body", "Body").MakeRequired()},
			},
		},
	}
	p.Register(res)
	h := mountTestKernel(t, p)

	// Table tabs helpers
	if tabs := p.resolveTableTabs(nil, nil, res); len(tabs) != 2 {
		t.Fatalf("expected 2 tabs with nil conn, got %d", len(tabs))
	}
	if tabs := p.resolveTableTabs(nil, nil, &Resource{}); tabs != nil {
		t.Fatal("expected nil for empty tabs")
	}
	if got := rebaseSQLPlaceholders(`"a" = $1 AND "b" = $2`, 1); got != `"a" = $1 AND "b" = $2` {
		t.Fatalf("unexpected rebase for startIdx=1: %q", got)
	}
	if got := rebaseSQLPlaceholders(`"a" = $1 AND "b" = $2 AND "c" = '$x'`, 3); got != `"a" = $3 AND "b" = $4 AND "c" = '$x'` {
		t.Fatalf("unexpected rebase for startIdx=3: %q", got)
	}

	// Reactivity: live update
	if rec := doReq(h, http.MethodPost, "/admin/products/live", "not-json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	rec := doReq(h, http.MethodPost, "/admin/products/live", map[string]any{
		"changed_field": "name",
		"state":         map[string]any{"name": "Widget"},
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"slug":"widget"`) {
		t.Fatalf("expected 200 with slug update, got %d %s", rec.Code, rec.Body.String())
	}

	// Reactivity: field options
	if rec := doReq(h, http.MethodGet, "/admin/products/_api/options/missing", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/_api/options/category?q=ok", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/_api/options/category?q=err", nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/_api/options/static_sel", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// Reactivity: create option validation & not found
	if rec := doReq(h, http.MethodPost, "/admin/products/_api/options/missing/create", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/_api/options/brand_id/create", map[string]any{"name": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}

	// Table features: restore / force-delete / reorder edge cases
	if rec := doReq(h, http.MethodPost, "/admin/products/_api/restore/abc", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodDelete, "/admin/products/_api/force-delete/abc", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/reorder", map[string]any{"ids": []int64{}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	tooMany := make([]int64, 501)
	if rec := doReq(h, http.MethodPost, "/admin/products/reorder", map[string]any{"ids": tooMany}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >500 ids, got %d", rec.Code)
	}

	// Relations edge cases
	if findRelation(res, "reviews") == nil || findRelation(res, "nope") != nil {
		t.Fatal("findRelation mismatch")
	}
	if !p.verifyParentTenant(nil, nil, res, 1) {
		t.Fatal("expected verifyParentTenant=true when tenancy disabled")
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/abc/related/reviews", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/1/related/unknown", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/1/related/reviews", map[string]any{"body": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/abc/related/reviews", map[string]any{"body": "hi"}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/1/related/unknown", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}

	// Policy denied -> 403
	allow = false
	if rec := doReq(h, http.MethodPost, "/admin/products/live", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/_api/options/category", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/_api/options/brand_id/create", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/_api/restore/1", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodDelete, "/admin/products/_api/force-delete/1", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/reorder", map[string]any{"ids": []int64{1}}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/products/1/related/reviews", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/products/1/related/reviews", map[string]any{}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
}

func TestValidationAndFormattingHelpers(t *testing.T) {
	// parseNumericValue
	for _, raw := range []any{float64(10), int64(10), int(10), json.Number("10"), json.Number("10.5"), "10", "10.9"} {
		if n, ok := parseNumericValue(raw); !ok || n != 10 {
			t.Fatalf("parseNumericValue(%#v) = (%d, %v), want (10, true)", raw, n, ok)
		}
	}
	for _, raw := range []any{"", "abc", json.Number("bad"), struct{}{}} {
		if _, ok := parseNumericValue(raw); ok {
			t.Fatalf("expected parseNumericValue(%#v) to fail", raw)
		}
	}

	// parseBoolValue
	for _, raw := range []any{true, float64(1), int64(2), int(3), "true", "1", "yes", "on"} {
		if b, ok := parseBoolValue(raw); !ok || !b {
			t.Fatalf("parseBoolValue(%#v) = (%v, %v), want (true, true)", raw, b, ok)
		}
	}
	for _, raw := range []any{nil, false, float64(0), int64(0), int(0), "", "false", "0", "no", "off"} {
		if b, ok := parseBoolValue(raw); !ok || b {
			t.Fatalf("parseBoolValue(%#v) = (%v, %v), want (false, true)", raw, b, ok)
		}
	}
	for _, raw := range []any{"maybe", struct{}{}} {
		if _, ok := parseBoolValue(raw); ok {
			t.Fatalf("expected parseBoolValue(%#v) to fail", raw)
		}
	}

	// validateFieldValue: checkbox/toggle
	cb := CheckboxInput("agree", "Agree").MakeRequired().WithValidator(func(any) string { return "custom err" })
	if _, err := validateFieldValue(cb, "invalid"); err == "" {
		t.Fatal("expected boolean error")
	}
	if _, err := validateFieldValue(cb, false); err == "" {
		t.Fatal("expected required boolean error")
	}
	if _, err := validateFieldValue(cb, true); err != "custom err" {
		t.Fatalf("expected custom err, got %q", err)
	}

	// validateFieldValue: number/slider, belongs_to, custom, text min/max
	num := NumberInput("age", "Age").WithMin(18).WithMax(65)
	if v, err := validateFieldValue(num, ""); err != "" || v != int64(0) {
		t.Fatalf("expected 0 for empty number, got %v %q", v, err)
	}
	if _, err := validateFieldValue(num, 10); err == "" {
		t.Fatal("expected min error")
	}
	if _, err := validateFieldValue(num, 99); err == "" {
		t.Fatal("expected max error")
	}
	if _, err := validateFieldValue(num, "nan"); err == "" {
		t.Fatal("expected invalid number error")
	}

	bt := BelongsToSelect("cust_id", "Customer", "customers", "name")
	if v, err := validateFieldValue(bt, ""); err != "" || v != nil {
		t.Fatalf("expected nil for empty belongs_to, got %v %q", v, err)
	}
	if v, err := validateFieldValue(bt, "42"); err != "" || v != int64(42) {
		t.Fatalf("expected 42, got %v %q", v, err)
	}
	if _, err := validateFieldValue(bt, "bad"); err == "" {
		t.Fatal("expected belongs_to selection error")
	}

	cf := CustomField("score", "Score", "Rating")
	for _, tc := range []struct {
		in   any
		want any
	}{
		{float64(5), int64(5)},
		{float64(5.5), float64(5.5)},
		{int64(7), int64(7)},
		{int(8), int64(8)},
		{true, true},
		{"hi", "hi"},
	} {
		got, err := validateFieldValue(cf, tc.in)
		if err != "" || got != tc.want {
			t.Fatalf("custom(%#v) = (%#v, %q), want (%#v, '')", tc.in, got, err, tc.want)
		}
	}

	if got, err := validateFieldValue(cf.WithDefault(4), nil); err != "" || got != int64(4) {
		t.Fatalf("custom left out = (%#v, %q), want its default", got, err)
	}

	txt := TextInput("title", "Title").WithMin(3).WithMax(5)
	if _, err := validateFieldValue(txt, "ab"); err == "" {
		t.Fatal("expected min length error")
	}
	if _, err := validateFieldValue(txt, "abcdef"); err == "" {
		t.Fatal("expected max length error")
	}

	// validateStringArrayValue
	tags := TagsInput("tags", "Tags").MakeRequired()
	if _, err := validateStringArrayValue(tags, nil); err == "" {
		t.Fatal("expected required error for nil tags")
	}
	if v, err := validateStringArrayValue(tags, []string{" a ", "", "b"}); err != "" || v != `["a","b"]` {
		t.Fatalf("unexpected []string tags: %v %q", v, err)
	}
	if v, err := validateStringArrayValue(tags, []any{"x", nil, 1}); err != "" || v != `["x","1"]` {
		t.Fatalf("unexpected []any tags: %v %q", v, err)
	}
	if v, err := validateStringArrayValue(tags, `["go", null, "rust"]`); err != "" || v != `["go","rust"]` {
		t.Fatalf("unexpected JSON tags: %v %q", v, err)
	}
	if _, err := validateStringArrayValue(tags, `[bad`); err == "" {
		t.Fatal("expected invalid JSON array error")
	}
	if v, err := validateStringArrayValue(tags, "one, two, "); err != "" || v != `["one","two"]` {
		t.Fatalf("unexpected CSV tags: %v %q", v, err)
	}
	if _, err := validateStringArrayValue(tags, 123); err == "" {
		t.Fatal("expected invalid list error")
	}
	tagsOpt := TagsInput("tags", "Tags").WithValidator(func(any) string { return "nope" })
	if _, err := validateStringArrayValue(tagsOpt, ""); err != "nope" {
		t.Fatalf("expected validator error, got %q", err)
	}

	// validateKeyValue
	kv := KeyValueInput("meta", "Meta").MakeRequired()
	if _, err := validateKeyValue(kv, nil); err == "" {
		t.Fatal("expected required error for nil kv")
	}
	if v, err := validateKeyValue(kv, map[string]string{" k ": " v ", "": "skip"}); err != "" || v != `{"k":"v"}` {
		t.Fatalf("unexpected map[string]string kv: %v %q", v, err)
	}
	if v, err := validateKeyValue(kv, map[string]any{"a": 1, "b": nil}); err != "" || !strings.Contains(v.(string), `"a":"1"`) {
		t.Fatalf("unexpected map[string]any kv: %v %q", v, err)
	}
	if v, err := validateKeyValue(kv, `{"x":"y","z":null}`); err != "" || !strings.Contains(v.(string), `"x":"y"`) {
		t.Fatalf("unexpected JSON kv: %v %q", v, err)
	}
	if _, err := validateKeyValue(kv, `{bad`); err == "" {
		t.Fatal("expected invalid JSON object error")
	}
	if _, err := validateKeyValue(kv, 42); err == "" {
		t.Fatal("expected invalid kv type error")
	}
	kvVal := KeyValueInput("meta", "Meta").WithValidator(func(any) string { return "bad kv" })
	if _, err := validateKeyValue(kvVal, ""); err != "bad kv" {
		t.Fatalf("expected validator error, got %q", err)
	}

	// validateBuilderValue
	bld := BuilderInput("blocks", "Blocks",
		Block("heading", "Heading", TextInput("text", "Text").MakeRequired()),
	).MakeRequired()
	if _, err := validateBuilderValue(bld, nil); err == "" {
		t.Fatal("expected required error for nil builder")
	}
	if _, err := validateBuilderValue(bld, `[bad`); err == "" {
		t.Fatal("expected invalid JSON array error")
	}
	if _, err := validateBuilderValue(bld, []any{"not-object"}); err == "" {
		t.Fatal("expected non-object block error")
	}
	if _, err := validateBuilderValue(bld, []map[string]any{{"type": ""}}); err == "" {
		t.Fatal("expected missing block type error")
	}
	if _, err := validateBuilderValue(bld, []map[string]any{{"type": "heading", "data": map[string]any{}}}); err == "" {
		t.Fatal("expected block field validation error")
	}
	if v, err := validateBuilderValue(bld, `[{"type":"heading","data":{"text":"Hello"}},{"type":"custom","data":{"x":1}}]`); err != "" || !strings.Contains(v.(string), `"Hello"`) {
		t.Fatalf("unexpected builder result: %v %q", v, err)
	}
	if _, err := validateBuilderValue(bld, 12345); err == "" {
		t.Fatal("expected invalid builder type error")
	}
	bldOpt := BuilderInput("blocks", "Blocks").WithValidator(func(any) string { return "bad bld" })
	if _, err := validateBuilderValue(bldOpt, ""); err != "bad bld" {
		t.Fatalf("expected builder validator error, got %q", err)
	}

	// validateRepeaterValue extra paths
	rep := Repeater("items", "Items").WithValidator(func(any) string { return "bad rep" })
	if _, err := validateRepeaterValue(rep, ""); err != "bad rep" {
		t.Fatalf("expected repeater validator error, got %q", err)
	}
	if _, err := validateRepeaterValue(rep, []any{"not-obj"}); err == "" {
		t.Fatal("expected non-object repeater item error")
	}
	if _, err := validateRepeaterValue(rep, `[bad`); err == "" {
		t.Fatal("expected invalid JSON array error")
	}
	if _, err := validateRepeaterValue(rep, 123); err == "" {
		t.Fatal("expected invalid repeater type error")
	}
	if v, err := validateRepeaterValue(Repeater("items", "Items"), []map[string]any{{"a": 1}}); err != "" || v != `[{"a":1}]` {
		t.Fatalf("unexpected raw repeater: %v %q", v, err)
	}

	// formatSearchColValue, formatUSD, formatCommas
	if got := formatSearchColValue(BelongsToColumn("c", "C", "custs", "name"), map[string]any{"c__label": "Acme"}); got != "Acme" {
		t.Fatalf("got %q", got)
	}
	if got := formatSearchColValue(MoneyColumn("amt", "Amt"), map[string]any{"amt": int64(1234567)}); got != "$1,234,567" {
		t.Fatalf("got %q", got)
	}
	if got := formatSearchColValue(BadgeColumn("st", "St", []Option{{Value: "open", Label: "Open"}}), map[string]any{"st": "open"}); got != "Open" {
		t.Fatalf("got %q", got)
	}
	if got := formatSearchColValue(BadgeColumn("st", "St", nil), map[string]any{"st": "raw"}); got != "raw" {
		t.Fatalf("got %q", got)
	}
	if got := formatSearchColValue(TextColumn("t", "T"), map[string]any{}); got != "" {
		t.Fatalf("got %q", got)
	}
	if formatCommas(0) != "0" || formatCommas(-42) != "-42" || formatCommas(-12345) != "-12,345" {
		t.Fatalf("unexpected formatCommas")
	}

	// toSchema & extractFieldsFromList
	r := &Resource{Slug: "s", Label: "S", SingularLabel: "S", Fields: []Field{TextInput("a", "A").WithDefault("def"), TextInput("b", "B").MakeRequired()}}
	sc := r.toSchema()
	if sc.PageMode != "modal" || sc.TableLayout != "table" {
		t.Fatalf("unexpected toSchema defaults: %+v", sc)
	}
	cleaned, fErrs := extractFieldsFromList(r.Fields, map[string]any{})
	if cleaned["a"] != "def" || fErrs["b"] == "" {
		t.Fatalf("unexpected extractFieldsFromList: cleaned=%+v errs=%+v", cleaned, fErrs)
	}
}

func TestNotificationsRBACUploadAndAsyncHelpers(t *testing.T) {
	// Notifications
	n := Notify("Done").Success().Warning().Danger().Info().WithBody("b").WithIcon("bell").WithDuration(1000).Persistent().WithAction("Open", "/x", true)
	if n.Tone != "info" || n.DurationMs != 0 || len(n.Actions) != 1 || !n.Actions[0].OpenInNewTab {
		t.Fatalf("unexpected notification: %+v", n)
	}
	n.Send(nil)
	_, appCtx := newTestAppCtx(t)
	if err := n.SendToDatabase(appCtx, "1"); err == nil {
		// With Unavailable DB, EnsureNotificationsTable returns DB error (not panic).
	}
	p := New("N", "/admin")
	if p.popSessionNotifications(nil) != nil || p.notificationRecipient(nil) != "" {
		t.Fatal("unexpected nil notification helpers")
	}
	p.NotificationRecipient = func(*web.Request) string { return "u1" }
	if p.notificationRecipient(nil) != "u1" {
		t.Fatal("expected custom recipient")
	}

	// RBAC helpers
	var nilRBAC *RBACConfig
	if nilRBAC.superAdminRole() != defaultSuperAdminRole {
		t.Fatal("expected default superAdminRole")
	}
	if (&RBACConfig{SuperAdminRole: "root"}).superAdminRole() != "root" {
		t.Fatal("expected custom superAdminRole")
	}
	if err := ensureRBACTables(appCtx, nil); err == nil {
		t.Fatal("expected error for nil DB")
	}
	if _, err := EnsureRole(appCtx, "", "Empty", nil); err == nil {
		t.Fatal("expected error for empty role name")
	}
	if _, err := EnsureRole(appCtx, "editor", "", nil); err == nil {
		t.Fatal("expected unavailable DB error")
	}
	if err := AssignRole(appCtx, "", 1); err == nil {
		t.Fatal("expected empty userID error")
	}
	if err := AssignRole(appCtx, "u1", 0); err == nil {
		t.Fatal("expected non-positive roleID error")
	}
	if err := AssignRole(appCtx, "u1", 1); err == nil {
		t.Fatal("expected unavailable DB error")
	}
	if resolveRBACUserID(p, nil, nil) != "" {
		t.Fatal("expected empty userID for nil req")
	}
	if names, perms, err := loadUserRBACRoles(context.Background(), nil, "u1"); names != nil || perms != nil || err != nil {
		t.Fatal("expected nil for nil conn")
	}
	if !checkRBACPermission(p, nil, nil, "orders", "view") {
		t.Fatal("expected true when RBAC disabled")
	}
	if checkRBACPermission(p, &RBACConfig{Enabled: true}, nil, "orders", "view") {
		t.Fatal("expected false when userID empty")
	}
	if validateRolePermissionsJSON(nil) != "" || validateRolePermissionsJSON("  ") != "" ||
		validateRolePermissionsJSON(`{"orders":{"view":true}}`) != "" ||
		validateRolePermissionsJSON(map[string]map[string]bool{"orders": {"view": true}}) != "" ||
		validateRolePermissionsJSON(`not-json`) == "" {
		t.Fatal("unexpected validateRolePermissionsJSON behavior")
	}
	if normalizeRolePermissionsPayload(nil) != nil {
		t.Fatal("expected nil for nil map")
	}
	m1 := normalizeRolePermissionsPayload(map[string]any{})
	m2 := normalizeRolePermissionsPayload(map[string]any{"permissions_json": "  "})
	if m1["permissions_json"] != "{}" || m2["permissions_json"] != "{}" {
		t.Fatalf("unexpected normalizeRolePermissionsPayload: %+v %+v", m1, m2)
	}
	rolesRes := BuildRolesResource()
	if out, err := rolesRes.Hooks.BeforeCreate(context.Background(), map[string]any{}); err != nil || out["permissions_json"] != "{}" {
		t.Fatalf("unexpected BeforeCreate: %+v %v", out, err)
	}
	if out, err := rolesRes.Hooks.BeforeUpdate(context.Background(), 1, map[string]any{}); err != nil || out["permissions_json"] != "{}" {
		t.Fatalf("unexpected BeforeUpdate: %+v %v", out, err)
	}

	// Upload validation
	if _, _, errMsg := validateUploadFile("   ", 10, 100); errMsg == "" {
		t.Fatal("expected invalid filename error")
	}
	if _, _, errMsg := validateUploadFile("shell.exe", 10, 100); errMsg == "" {
		t.Fatal("expected disallowed ext error")
	}
	if _, _, errMsg := validateUploadFile("big.png", 2048, 1); errMsg == "" {
		t.Fatal("expected size limit error")
	}
	ext, safe, errMsg := validateUploadFile("My Report 2026!.PDF", 100, 999999)
	if errMsg != "" || ext != ".pdf" || safe != "my_report_2026.pdf" {
		t.Fatalf("unexpected validateUploadFile: ext=%q safe=%q err=%q", ext, safe, errMsg)
	}
	_, safe2, errMsg2 := validateUploadFile("!!!.png", 10, 0)
	if errMsg2 != "" || safe2 != "file.png" {
		t.Fatalf("expected fallback file.png, got %q %q", safe2, errMsg2)
	}

	// Async export & import helpers
	if !strings.Contains(exportStorageDir(), "asaka-exports") {
		t.Fatalf("unexpected exportStorageDir: %q", exportStorageDir())
	}
	if got := sanitizeExportSlug("!!!"); got != "export" {
		t.Fatalf("expected fallback export, got %q", got)
	}
	if got := sanitizeExportSlug(strings.Repeat("a", 80)); len(got) != 60 {
		t.Fatalf("expected truncated slug len 60, got %d", len(got))
	}
	if got := formatFieldErrorsSummary(map[string]string{"b": "errB", "a": "errA"}); got != "a: errA; b: errB" {
		t.Fatalf("unexpected formatFieldErrorsSummary: %q", got)
	}
	if fn := generateImportErrorFilename("orders", time.Now()); !strings.HasPrefix(fn, "orders-import-errors-") {
		t.Fatalf("unexpected import error filename: %q", fn)
	}

	// HTTP edge cases for upload, notifications, export, CRUD handlers
	ranAsync := false
	p.AsyncRunner = func(ctx context.Context, fn func(context.Context)) {
		ranAsync = true
	}
	prevExportRoot := exportStorageRoot
	exportStorageRoot = filepath.Join(t.TempDir(), "exports")
	t.Cleanup(func() { exportStorageRoot = prevExportRoot })
	p.Register(&Resource{
		Slug:          "orders",
		Table:         "orders",
		Label:         "Orders",
		SingularLabel: "Order",
		Fields:        []Field{TextInput("code", "Code").MakeRequired()},
		RowActions: []Action{
			NewAction("ping", "Ping").WithRun(func(context.Context, []int64) (string, error) { return "pong", nil }),
		},
	})
	h := mountTestKernel(t, p)

	if rec := doReq(h, http.MethodPost, "/admin/orders/export-async?search=abc", nil); rec.Code != http.StatusAccepted || !ranAsync {
		t.Fatalf("expected 202 and AsyncRunner called, got %d ran=%v", rec.Code, ranAsync)
	}
	if rec := doReq(h, http.MethodGet, "/admin/exports/bad.txt", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid export filename, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/notifications/abc/read", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodDelete, "/admin/notifications/abc", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/admin/search?q=", nil); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on empty global search, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/orders", map[string]any{"code": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on store validation error, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPut, "/admin/orders/abc", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on invalid update ID, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPatch, "/admin/orders/abc/inline", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on invalid inline ID, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodDelete, "/admin/orders/abc", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on invalid delete ID, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/orders/bulk-delete", map[string]any{"ids": []int64{}}); rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on empty bulk-delete, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/orders/actions/missing", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing action, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/orders/actions/ping", map[string]any{"ids": []int64{1}}); rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on valid action, got %d", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/admin/upload", "not-multipart"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on non-multipart upload, got %d", rec.Code)
	}
	// Multipart upload with missing file field -> 400
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("other", "val")
	_ = mw.Close()
	mpReq := httptest.NewRequest(http.MethodPost, "/admin/upload", &mpBuf)
	mpReq.Header.Set("Content-Type", mw.FormDataContentType())
	mpRec := httptest.NewRecorder()
	h.ServeHTTP(mpRec, mpReq)
	if mpRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing file field, got %d", mpRec.Code)
	}

	// Serve export file from temp dir check via validateExportFilename & buildAsyncExportQuery
	qSQL, qArgs := buildAsyncExportQuery(p.Resources[0], asyncExportJob{
		query:     url.Values{},
		search:    "",
		tenantCol: "tenant_id",
		tenantVal: "t1",
		hasTenant: true,
	})
	if !strings.Contains(qSQL, `"tenant_id" = $1`) || len(qArgs) != 1 {
		t.Fatalf("unexpected buildAsyncExportQuery: %s %+v", qSQL, qArgs)
	}

	// Serve upload missing file -> 404
	if rec := doReq(h, http.MethodGet, "/uploads/asaka/nonexistent_file.png", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing upload, got %d", rec.Code)
	}

	// writeImportErrorsCSV to temp dir
	tmpCSV := filepath.Join(t.TempDir(), "errs.csv")
	if err := writeImportErrorsCSV(tmpCSV, []string{"code"}, []failedImportRow{{Line: 2, Error: "Code is required.", Raw: []string{""}}}); err != nil {
		t.Fatalf("writeImportErrorsCSV failed: %v", err)
	}
	if _, err := os.Stat(tmpCSV); err != nil {
		t.Fatalf("expected error CSV to exist: %v", err)
	}
}

func TestRebaseSQLPlaceholdersLeavesQuotedTextAlone(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		d              Dialect
	}{
		{"a string", `"a" = $1 AND "b" = '$1'`, `"a" = $3 AND "b" = '$1'`, DialectPostgres},
		{"a doubled quote", `"a" = 'it''s $1' AND "b" = $2`, `"a" = 'it''s $1' AND "b" = $4`, DialectPostgres},
		{"an identifier", `"we$1ird" = $1`, `"we$1ird" = $3`, DialectPostgres},
		{"a backslash on MySQL", `a = 'x\' $1' AND b = $1`, `a = 'x\' $1' AND b = $3`, DialectMySQL},
		{"a backslash elsewhere is a letter", `a = 'x\' AND b = $1`, `a = 'x\' AND b = $3`, DialectPostgres},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := rebaseSQLFor(c.d, c.in, 3); got != c.want {
				t.Errorf("rebase(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// G2: for a column that cannot be NULL the keyset predicate has a plain bound in front, which a B-tree index can use.
func TestCursorConditionOfANotNullColumnHasAnIndexBound(t *testing.T) {
	clause, args, next := buildCursorConditionFor(false, "amount", `base."amount"`, `base."id"`, "asc", false, 500, 12, 2)
	want := `(base."amount" >= $2 AND (base."amount" > $2 OR (base."amount" = $3 AND base."id" < $4)))`
	if clause != want || len(args) != 3 || next != 5 {
		t.Errorf("asc forward = %q, %v, %d, want %q", clause, args, next, want)
	}
	clause, _, _ = buildCursorConditionFor(false, "amount", `base."amount"`, `base."id"`, "desc", false, 500, 12, 1)
	if want := `(base."amount" <= $1 AND (base."amount" < $1 OR (base."amount" = $2 AND base."id" < $3)))`; clause != want {
		t.Errorf("desc forward = %q, want %q", clause, want)
	}
	clause, _, _ = buildCursorConditionFor(false, "amount", `base."amount"`, `base."id"`, "asc", true, 500, 12, 1)
	if want := `(base."amount" <= $1 AND (base."amount" < $1 OR (base."amount" = $2 AND base."id" > $3)))`; clause != want {
		t.Errorf("asc back = %q, want %q", clause, want)
	}
	// A column that can be NULL keeps the clause that crosses the NULLs.
	clause, _, _ = buildCursorConditionFor(true, "amount", `base."amount"`, `base."id"`, "asc", false, 500, 12, 2)
	if want := `(base."amount" > $2 OR (base."amount" = $3 AND base."id" < $4) OR base."amount" IS NULL)`; clause != want {
		t.Errorf("nullable = %q, want %q", clause, want)
	}
}

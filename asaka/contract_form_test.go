package asaka

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

func contractTestSchema() []SchemaNode {
	min, max := int64(3), int64(12)
	text := TextInput("title", "Title").MakeRequired()
	text.Min = &min
	text.Max = &max
	status := Field{Name: "status", Label: "Status", Type: "select", Default: "pending", Options: []Option{{Value: "pending", Label: "Pending"}, {Value: "done", Label: "Done"}}}
	hidden := TextInput("private_marker", "Private")
	hidden.VisibleIf = func(r *web.Request) bool { return r.Header.Get("X-Role") == "admin" }
	locked := TextInput("locked", "Locked")
	locked.EditableIf = func(r *web.Request) bool { return r.Header.Get("X-Role") == "admin" }
	custom := TextInput("custom", "Custom")
	custom.Validator = func(any) string { panic("validator must not run while exporting") }
	number := NumberInput("amount", "Amount")
	lo, hi := int64(2), int64(20)
	number.Min = &lo
	number.Max = &hi
	resolver := Field{Name: "remote", Label: "Remote", Type: "select", OptionsResolver: func(context.Context, map[string]any) ([]Option, error) { panic("options must not resolve") }}
	return Schema(status.Node(), text.Node(), number.Node(), locked.Node(), hidden.Node(), custom.Node(), resolver.Node(),
		TextInput("conditional", "Conditional").Node().RequiredWhen("status", "==", "done"),
		Tabs(Tab("Details", TextInput("intro", "Intro").Node()), Tab("Extra", TextInput("dependent", "Dependent").Node().VisibleWhen("status", "==", "done"))),
		Wizard(WizardStep("General", TextInput("workspace", "Workspace").Node()), WizardStep("Finish", TextInput("timezone", "Timezone").Node())),
		Section("Collapsed", TextInput("collapsed", "Collapsed").Node()).MakeCollapsed(),
	)
}
func contractManifestRequest(t *testing.T, h http.Handler, role string) (contractManifest, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/admin/_contract/manifest.json", nil)
	req.Header.Set("X-Role", role)
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("manifest: %d %s", rec.Code, rec.Body.String())
	}
	var m contractManifest
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m, rec.Body.String()
}
func TestContractFormContractsAndPermissions(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	schema := contractTestSchema()
	action := NewAction("test_webhook", "Test Webhook").WithConfirm("Confirm?")
	p := New("Admin", "/admin").WithoutAuth().WithContract(ContractConfig{Enabled: true}).Register(&Resource{Slug: "docs", FormSchema: schema}).RegisterPages(&Page{Slug: "settings", Title: "Settings", FormSchema: schema, HeaderActions: []Action{action}, LoadState: func(context.Context) (map[string]any, error) { return map[string]any{"status": "done"}, nil }})
	h := mountTestKernel(t, p)
	m, body := contractManifestRequest(t, h, "viewer")
	if strings.Contains(body, "private_marker") {
		t.Fatal("hidden field name leaked")
	}
	if len(m.Routes) != 4 || m.Version != "1" {
		t.Fatalf("legacy routes changed: %+v", m)
	}
	for _, index := range []int{2, 3} {
		r := m.Routes[index]
		if r.AsakaForm == nil || r.AsakaForm.Contract != "asaka-form/1" || r.Form == nil {
			t.Fatalf("missing contract: %+v", r)
		}
		checks := map[string]contractFieldValidation{}
		for _, f := range r.FieldValidation {
			checks[f.Field] = f
		}
		if checks["title"].Status != "PASS" || checks["amount"].Status != "PASS" {
			t.Fatalf("validation: %+v", checks)
		}
		attrs := checks["title"].BrowserAttributes
		if attrs["required"] != "true" || attrs["minlength"] != "3" || attrs["maxlength"] != "12" {
			t.Fatalf("attributes: %+v", attrs)
		}
		if checks["locked"].Editable {
			t.Fatal("locked field editable")
		}
		if len(checks["custom"].SkippedRules) != 1 || checks["custom"].SkippedRules[0] != "custom" {
			t.Fatal("custom validator not skipped")
		}
		if checks["dependent"].Visible == nil || *checks["dependent"].Visible {
			t.Fatal("inactive tab visible")
		}
		if len(r.Form.Wizards) != 1 || r.Form.Wizards[0].Next != `[data-asaka-wizard="general"] [data-asaka-wizard-next]` {
			t.Fatalf("wizard: %+v", r.Form.Wizards)
		}
		found := false
		for _, f := range r.AsakaForm.Fields {
			if f.Name == "dependent" {
				found = true
				if len(f.VisibleWhen) != 1 || len(f.Reveal) != 1 || f.Reveal[0].Selector != `[data-asaka-tabs="details"] [data-asaka-tab="1"]` {
					t.Fatalf("reveal: %+v", f)
				}
			}
		}
		if !found {
			t.Fatal("dependent missing")
		}
		reasons := map[string]bool{}
		for _, u := range r.AsakaForm.Unsupported {
			reasons[u.Reason] = true
		}
		if !reasons["options_resolver"] || !reasons["collapsed_section"] {
			t.Fatalf("unsupported: %+v", reasons)
		}
	}
	page := m.Routes[3]
	if len(page.Form.Actions) != 1 || page.Form.Actions[0].Dialog != `[data-asaka-action-dialog="test_webhook"]` || !page.AsakaForm.Actions[0].Confirm {
		t.Fatalf("actions: %+v", page)
	}
	admin, _ := contractManifestRequest(t, h, "admin")
	if len(admin.Routes[2].AsakaForm.Fields) <= len(m.Routes[2].AsakaForm.Fields) {
		t.Fatal("admin should see private field")
	}
}

func TestContractFormHash(t *testing.T) {
	build := func(nodes []SchemaNode) string {
		r := contractRoute{Kind: "resource_create", Hash: "base"}
		r.addForm(translator{}, nodes, nil, nil, nil)
		return r.Hash
	}
	makeSchema := func() []SchemaNode { return contractTestSchema() }
	baseline := build(makeSchema())
	cases := []struct {
		name   string
		change func([]SchemaNode)
	}{
		{"min", func(ns []SchemaNode) { n := int64(4); ns[1].Field.Min = &n }},
		{"condition", func(ns []SchemaNode) { ns[7].RequiredCond.Value = "pending" }},
		{"wizard_order", func(ns []SchemaNode) { ns[9].Children[0], ns[9].Children[1] = ns[9].Children[1], ns[9].Children[0] }},
		{"options", func(ns []SchemaNode) { ns[0].Field.Options = append(ns[0].Field.Options, Option{Value: "cancelled"}) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ns := makeSchema()
			tc.change(ns)
			if build(ns) == baseline {
				t.Fatal("contract hash unchanged")
			}
		})
	}
	ns := makeSchema()
	ns[1].Field.Placeholder = "Unrelated"
	if build(ns) != baseline {
		t.Fatal("placeholder changed contract hash")
	}
}

func TestContractFormScenarios(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	p := New("Admin", "/admin").WithoutAuth().WithContract(ContractConfig{Enabled: true, FormScenarios: true}).RegisterPages(&Page{Slug: "settings", FormSchema: contractTestSchema(), HeaderActions: []Action{NewAction("preview", "Preview")}})
	m, _ := contractManifestRequest(t, mountTestKernel(t, p), "viewer")
	kinds := map[string]bool{}
	allowed := map[string]bool{"scroll": true, "fill": true, "select": true, "click": true, "wait_visible": true, "wait_hidden": true, "wait_fn": true, "assert_value": true, "assert_disabled": true, "assert_eval": true}
	for _, r := range m.Routes {
		if r.Kind != "form_scenario" {
			continue
		}
		for _, kind := range []string{"visible-dependent", "required-conditional", "wizard-general-return", "action-preview-cancel", "permission-fields"} {
			if strings.HasSuffix(r.Name, kind) {
				kinds[kind] = true
			}
		}
		for _, s := range r.Steps {
			if !allowed[s.Action] {
				t.Fatalf("unexpected action: %+v", s)
			}
		}
	}
	if len(kinds) != 5 {
		t.Fatalf("missing scenarios: %+v", kinds)
	}
}

func TestContractFormConditionalValidation(t *testing.T) {
	nodes := Schema(TextInput("detail", "Detail").Node().RequiredWhen("status", "==", "done"), Section("Conditional", TextInput("reason", "Reason").MakeRequired().Node()).VisibleWhen("status", "==", "cancelled"))
	res := &Resource{FormSchema: nodes}
	for _, op := range []string{"create", "edit"} {
		for _, tc := range []struct {
			state   string
			invalid string
		}{{"pending", ""}, {"done", "detail"}, {"cancelled", "reason"}} {
			_, _, _, errs := extractFieldValuesIn(translator{}, res, map[string]any{"status": tc.state}, op)
			if tc.invalid == "" && len(errs) != 0 || tc.invalid != "" && errs[tc.invalid] == "" {
				t.Fatalf("%s/%s: %+v", op, tc.state, errs)
			}
		}
	}
	p := New("Admin", "/admin").WithoutAuth().RegisterPages(&Page{Slug: "conditional", FormSchema: nodes, OnSubmit: func(context.Context, map[string]any) (string, error) { return "Saved", nil }})
	h := mountTestKernel(t, p)
	for _, tc := range []struct {
		state  string
		status int
	}{{"pending", 302}, {"done", 422}, {"cancelled", 422}} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/admin/pages/conditional", strings.NewReader(`{"status":"`+tc.state+`"}`))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.state, rec.Code, rec.Body.String())
		}
	}
}

func TestConditionMatches(t *testing.T) {
	for _, tc := range []struct {
		op   string
		raw  any
		want bool
	}{{"==", nil, true}, {"truthy", "false", false}, {"truthy", "0", false}, {"truthy", []any{}, true}, {"falsy", false, true}, {">", 2, true}, {">=", "1", true}, {"<", 0, true}} {
		value := "1"
		if tc.op == "==" {
			value = ""
		}
		c := &Condition{Field: "x", Op: tc.op, Value: value}
		if got := c.Matches(map[string]any{"x": tc.raw}); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
	var c *Condition
	if !c.Matches(nil) {
		t.Fatal("nil must match")
	}
}

func TestContractFormHiddenConditionAndUnsupportedLayouts(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	hidden := TextInput("private_dependency_marker", "Private").VisibleFor(func(*web.Request) bool { return false })
	nodes := Schema(hidden.Node(), TextInput("public", "Public").Node().RequiredWhen("private_dependency_marker", "==", "yes").VisibleWhen("private_dependency_marker", "!=", "no"),
		Wizard(WizardStep("Same", TextInput("first", "First").Node())), Wizard(WizardStep("Same", TextInput("second", "Second").Node())),
		Wizard(WizardStep("Other", TextInput("third", "Third").Node()), WizardStep("Conditional", TextInput("fourth", "Fourth").Node()).VisibleWhen("public", "==", "yes")),
		TextInput("unknown", "Unknown").Node().VisibleWhen("public", "unsupported_op", "x"))
	p := New("Admin", "/admin").WithoutAuth().WithContract(ContractConfig{Enabled: true}).Register(&Resource{Slug: "forms", FormSchema: nodes})
	m, body := contractManifestRequest(t, mountTestKernel(t, p), "viewer")
	if strings.Contains(body, "private_dependency_marker") {
		t.Fatal("condition disclosed a hidden field")
	}
	r := m.Routes[2]
	reasons := map[string]bool{}
	for _, u := range r.AsakaForm.Unsupported {
		reasons[u.Reason] = true
	}
	for _, reason := range []string{"condition_unavailable", "duplicate_wizard_key", "conditional_wizard_step", "unknown_condition_op"} {
		if !reasons[reason] {
			t.Fatalf("missing %s: %+v", reason, reasons)
		}
	}
	if len(r.Form.Wizards) != 1 || len(r.Form.Wizards[0].Steps) != 1 {
		t.Fatalf("unsupported wizards exported: %+v", r.Form.Wizards)
	}
}

func TestConditionalRequiredSectionSave(t *testing.T) {
	res := &Resource{FormSchema: Schema(Section("Details", TextInput("status", "Status").Node(), TextInput("detail", "Detail").Node().RequiredWhen("status", "==", "done")).WithSaveButton().WithKey("details"))}
	payload := map[string]any{"status": "done"}
	section, response := res.sectionResource(translator{}, "details", payload)
	if response != nil {
		t.Fatal("section refused")
	}
	_, _, _, errs := extractFieldValuesIn(translator{}, section, payload, "edit")
	if errs["detail"] == "" {
		t.Fatalf("conditional required missing: %+v", errs)
	}
}

func TestContractEditRecordContract(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	conn, err := db.Open(db.Config{URL: "sqlite://" + t.TempDir() + "/contract.sqlite"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	if _, err = conn.ExecContext(ctx, `CREATE TABLE contract_records (id INTEGER PRIMARY KEY, status TEXT, title TEXT, locked TEXT, private_marker TEXT, detail TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(ctx, `INSERT INTO contract_records (id,status,title,locked,private_marker,detail) VALUES (1,'done','Existing','Keep','Private','')`); err != nil {
		t.Fatal(err)
	}
	secret := TextInput("private_marker", "Private").VisibleFor(func(r *web.Request) bool { return r.Header.Get("X-Role") == "admin" })
	locked := TextInput("locked", "Locked").EditableFor(func(r *web.Request) bool { return r.Header.Get("X-Role") == "admin" })
	privateAction := NewAction("private_action_marker", "Private Action")
	privateAction.Authorize = func(r *web.Request, _ map[string]any) bool { return r.Header.Get("X-Role") == "admin" }
	row := NewAction("record_preview", "Preview")
	row.OnRecordPage = true
	row.Visible = func(record map[string]any) bool { return record["status"] == "done" }
	resource := &Resource{Slug: "records", Table: "contract_records", Columns: []Column{TextColumn("title", "Title")}, FormSchema: Schema(Field{Name: "status", Type: "select", Default: "pending", Options: []Option{{Value: "pending"}, {Value: "done"}}}.Node(), TextInput("title", "Title").Node(), locked.Node(), secret.Node(), TextInput("detail", "Detail").Node().VisibleWhen("status", "==", "done")), HeaderActions: []Action{NewAction("header_preview", "Header Preview"), privateAction}, RowActions: []Action{row}}
	p := New("Admin", "/admin").WithoutAuth().WithDialect(DialectSQLite).WithContract(ContractConfig{Enabled: true}).Register(resource)
	h := mountTestKernel(t, p)
	req := httptest.NewRequest("GET", "/admin/_contract/manifest.json", nil).WithContext(ctx)
	req.Header.Set("X-Role", "viewer")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("manifest: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "private_marker") || strings.Contains(body, "private_action_marker") {
		t.Fatal("private names leaked on edit")
	}
	var m contractManifest
	if err = json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	var create, edit *contractRoute
	for i := range m.Routes {
		switch m.Routes[i].Kind {
		case "resource_create":
			create = &m.Routes[i]
		case "resource_edit":
			edit = &m.Routes[i]
		}
	}
	if create == nil || edit == nil || edit.Form == nil {
		t.Fatalf("missing edit: %+v", m.Routes)
	}
	if len(edit.Form.Actions) != 2 {
		t.Fatalf("actions: %+v", edit.Form.Actions)
	}
	for _, r := range []*contractRoute{create, edit} {
		for _, f := range r.FieldValidation {
			if f.Field == "detail" && *f.Visible != (r == edit) {
				t.Fatalf("initial visibility does not use record/default: %+v", f)
			}
			if f.Field == "locked" && f.Editable {
				t.Fatal("locked editable")
			}
		}
	}
}

type contractScopedRecord struct {
	ID    int64
	Title string
}

func (contractScopedRecord) TableName() string { return "contract_scoped_records" }

func TestContractSampleRecordRespectsReadScope(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	conn, err := db.Open(db.Config{URL: "sqlite://" + t.TempDir() + "/contract.sqlite"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	if _, err = conn.ExecContext(ctx, `CREATE TABLE contract_scoped_records (id INTEGER PRIMARY KEY, title TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(ctx, `INSERT INTO contract_scoped_records (id, title) VALUES (1, 'First'), (2, 'Second')`); err != nil {
		t.Fatal(err)
	}
	resource := &Resource{
		Slug: "records", Model: Model[contractScopedRecord](),
		Columns:    []Column{TextColumn("title", "Title")},
		FormSchema: Schema(TextInput("title", "Title").Node()),
		Policy: ModelPolicy(GuestAbilities[contractScopedRecord, struct{}]{
			Scope: func(ctx context.Context, _ *struct{}, q *model.Builder[contractScopedRecord]) *model.Builder[contractScopedRecord] {
				if ctx.(*web.Request).Header.Get("X-Role") == "viewer" {
					return q.Where("id", "=", 2)
				}
				return q
			},
		}),
	}
	p := New("Admin", "/admin").WithoutAuth().WithDialect(DialectSQLite).WithContract(ContractConfig{Enabled: true}).Register(resource)
	h := mountTestKernel(t, p)
	for _, tc := range []struct {
		role string
		path string
	}{{"viewer", "/admin/records/2/edit"}, {"admin", "/admin/records/1/edit"}} {
		t.Run(tc.role, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/admin/_contract/manifest.json", nil).WithContext(ctx)
			req.Header.Set("X-Role", tc.role)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("manifest: %d %s", rec.Code, rec.Body.String())
			}
			var m contractManifest
			if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
				t.Fatal(err)
			}
			for _, route := range m.Routes {
				if route.Name == "records-edit" {
					if route.Path != tc.path {
						t.Fatalf("edit path: got %q, want %q", route.Path, tc.path)
					}
					return
				}
			}
			t.Fatal("records-edit route missing")
		})
	}
}

func TestContractCreateDeniedOmitsFormContractsAndScenarios(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	resource := &Resource{
		Slug: "docs", FormSchema: Schema(TextInput("title", "Title").MakeRequired().Node()),
		Policy: Policy{CanCreate: func(r *web.Request) bool { return r.Header.Get("X-Role") == "admin" }},
	}
	p := New("Admin", "/admin").WithoutAuth().WithContract(ContractConfig{Enabled: true, FormScenarios: true}).Register(resource)
	h := mountTestKernel(t, p)
	for _, role := range []string{"viewer", "admin"} {
		t.Run(role, func(t *testing.T) {
			m, body := contractManifestRequest(t, h, role)
			var raw struct {
				Routes []map[string]json.RawMessage `json:"routes"`
			}
			if err := json.Unmarshal([]byte(body), &raw); err != nil {
				t.Fatal(err)
			}
			foundCreate, foundScenario := false, false
			for i, route := range m.Routes {
				if route.Kind == "form_scenario" && strings.HasPrefix(route.Name, "docs-create-") {
					foundScenario = true
				}
				if route.Name != "docs-create" {
					continue
				}
				foundCreate = true
				if role == "viewer" {
					if route.ExpectStatus != http.StatusForbidden {
						t.Fatalf("denied create status: got %d, want 403", route.ExpectStatus)
					}
					for _, key := range []string{"field_validation", "form", "asaka_form"} {
						if _, ok := raw.Routes[i][key]; ok {
							t.Errorf("denied create exports %s", key)
						}
					}
				} else if route.ExpectStatus != 0 || len(route.FieldValidation) != 1 || route.Form == nil || route.AsakaForm == nil {
					t.Fatalf("allowed create contract: %+v", route)
				}
			}
			if !foundCreate {
				t.Fatal("docs-create route missing")
			}
			if foundScenario != (role == "admin") {
				t.Fatalf("create form scenario present: %v", foundScenario)
			}
		})
	}
}

func TestContractPermissionScenarioChecksInactiveTabs(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	resource := &Resource{Slug: "docs", FormSchema: Schema(Tabs(
		Tab("General", TextInput("title", "Title").Node()),
		Tab("Details", TextInput("detail", "Detail").Node()),
		Tab("Extra", TextInput("extra", "Extra").Node()),
	))}
	p := New("Admin", "/admin").WithoutAuth().WithContract(ContractConfig{Enabled: true, FormScenarios: true}).Register(resource)
	m, _ := contractManifestRequest(t, mountTestKernel(t, p), "viewer")
	for _, route := range m.Routes {
		if route.Name != "docs-create-permission-fields" {
			continue
		}
		if route.Kind != "form_scenario" {
			t.Fatalf("unexpected kind: %s", route.Kind)
		}
		want := []contractStep{
			{Action: "assert_eval"},
			{Action: "click", Selector: `[data-asaka-tabs="general"] [data-asaka-tab="1"]`},
			{Action: "assert_eval"},
			{Action: "click", Selector: `[data-asaka-tabs="general"] [data-asaka-tab="0"]`},
			{Action: "click", Selector: `[data-asaka-tabs="general"] [data-asaka-tab="2"]`},
			{Action: "assert_eval"},
			{Action: "click", Selector: `[data-asaka-tabs="general"] [data-asaka-tab="0"]`},
		}
		if len(route.Steps) != len(want) {
			t.Fatalf("permission steps: %+v", route.Steps)
		}
		for i, step := range route.Steps {
			if step.Action != want[i].Action || step.Selector != want[i].Selector {
				t.Errorf("step %d: got %+v, want %+v", i, step, want[i])
			}
			if step.Action == "assert_eval" && (step.Value == "" || step.Value != route.Steps[0].Value) {
				t.Errorf("step %d does not repeat the field permission assertion: %+v", i, step)
			}
		}
		return
	}
	t.Fatal("docs-create-permission-fields route missing")
}

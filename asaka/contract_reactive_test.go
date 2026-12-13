package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

func TestContractReactiveManifest(t *testing.T) {
	r := web.NewRequest(httptest.NewRequest("GET", "/admin/records/create", nil))
	p := New("Test", "/admin")
	calls := 0
	fields := []Field{
		SelectInput("country", "Country", []Option{{Value: "jp", Label: "Japan"}}).WithDefault("jp"),
		SelectInput("city", "City", nil).WithOptionsResolver(func(_ context.Context, state map[string]any) ([]Option, error) {
			calls++
			if state["country"] != "jp" {
				t.Fatalf("initial state: %v", state)
			}
			return []Option{{Value: "tokyo", Label: "Tokyo"}}, nil
		}),
		TextInput("title", "Title").WithAfterStateUpdated(func(context.Context, map[string]any, func(string, any)) { t.Fatal("hook ran while exporting") }),
		CustomField("rating", "Rating", "stars"),
		Repeater("items", "Items", TextInput("title", "Title"), FileUploadInput("file", "File").WithAccept("image/png").WithMaxSizeKB(10)),
		BuilderInput("blocks", "Blocks", Block("image", "Image", FileUploadInput("file", "File").WithAccept("image/png"))),
	}
	res := &Resource{Slug: "records", Fields: fields}
	for _, kind := range []string{"resource_create", "page", "action:test"} {
		before := calls
		route := contractRoute{Name: "records-create", Kind: kind}
		route.addForm(translator{}, nil, fields, nil, nil, contractFormRequest{p, r, res})
		form := route.AsakaForm
		gaps := map[string]bool{}
		for _, gap := range form.Unsupported {
			gaps[gap.Reason] = true
		}
		if !gaps["custom_value_unknown"] || !gaps["nested_file_upload_browser"] {
			t.Fatal(gaps)
		}
		if kind == "resource_create" {
			if calls != before+1 || form.LiveEndpoint != "/admin/records/live" || form.Fields[1].OptionsFrom != "resolver" || form.Fields[1].Sample != "tokyo" || !form.Fields[2].LiveUpdate {
				t.Fatalf("form: %+v", form)
			}
			if len(form.Fields[4].Children) != 1 || form.Fields[4].Children[0].UploadRejectFile == nil || form.Fields[5].Children[0].BlockType != "image" {
				t.Fatal(form.Fields)
			}
			seen := map[string]bool{}
			for _, scenario := range route.formScenarios() {
				seen[scenario.Name] = true
			}
			for _, name := range []string{"records-create-title-live", "records-create-rating-renders", "records-create-choose-city"} {
				if !seen[name] {
					t.Fatal(name, seen)
				}
			}
		} else if calls != before || form.LiveEndpoint != "" || !gaps["options_resolver_no_live_endpoint"] || !gaps["after_state_updated_no_live_endpoint"] {
			t.Fatalf("%s: %+v %v", kind, form, gaps)
		}
	}
	for _, empty := range []bool{true, false} {
		field := SelectInput("city", "City", nil).WithOptionsResolver(func(context.Context, map[string]any) ([]Option, error) {
			if empty {
				return nil, nil
			}
			return nil, fmt.Errorf("unavailable")
		})
		route := contractRoute{Kind: "resource_create"}
		route.addForm(translator{}, nil, []Field{field, CustomField("custom", "Custom", "stars").WithAfterStateUpdated(func(context.Context, map[string]any, func(string, any)) {})}, nil, nil, contractFormRequest{p, r, res})
		gaps := map[string]bool{}
		for _, gap := range route.AsakaForm.Unsupported {
			gaps[gap.Reason] = true
		}
		if !gaps["options_resolver_empty_at_start"] || !gaps["after_state_updated_no_sample"] {
			t.Fatal(gaps)
		}
	}
	route := contractRoute{Kind: "page"}
	route.addForm(translator{}, nil, []Field{BelongsToSelect("owner", "Owner", "owners", "name").MakeAsyncSearch()}, nil, nil)
	found := false
	for _, gap := range route.AsakaForm.Unsupported {
		found = found || gap.Reason == "belongs_to_async_search_no_endpoint"
	}
	if !found {
		t.Fatal(route.AsakaForm.Unsupported)
	}
}

func TestNestedRelationAndUploadSaveValidation(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite://" + t.TempDir() + "/nested.sqlite"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	for _, query := range []string{
		`CREATE TABLE contract_related_records (id INTEGER PRIMARY KEY, title TEXT, tenant_id INTEGER)`,
		`INSERT INTO contract_related_records VALUES (1,'Hidden',1),(2,'Allowed',1)`,
		`CREATE TABLE nested_records (id INTEGER PRIMARY KEY, items TEXT, created_at DATETIME, updated_at DATETIME)`,
		`INSERT INTO nested_records (id,items) VALUES (1,'[]')`,
	} {
		if _, err := conn.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	related := &Resource{Slug: "related", Model: Model[contractRelatedRecord](), Policy: ModelPolicy(GuestAbilities[contractRelatedRecord, struct{}]{Scope: func(_ context.Context, _ *struct{}, q *model.Builder[contractRelatedRecord]) *model.Builder[contractRelatedRecord] {
		return q.Where("id", ">", 1)
	}})}
	localDir := filepath.Join(uploadBaseDir, "admin")
	if err := os.MkdirAll(localDir, 0755); err != nil {
		t.Fatal(err)
	}
	name := "nested_" + randomHex(8) + "_contract.png"
	path := filepath.Join(localDir, name)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 1025)), 0644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	for _, builder := range []bool{false, true} {
		fields := []Field{BelongsToSelect("owner", "Owner", "contract_related_records", "title"), FileUploadInput("file", "Evidence").WithAccept("image/png").WithMaxSizeKB(1)}
		parent := Repeater("items", "Items", fields...)
		if builder {
			parent = BuilderInput("items", "Items", Block("row", "Row", fields...))
		}
		p := New("Test", "/admin").WithoutAuth().WithDialect(DialectSQLite).Register(&Resource{Slug: "records", Table: "nested_records", Fields: []Field{parent}}, related)
		h := mountTestKernel(t, p)
		for _, method := range []string{"POST", "PUT"} {
			for _, tc := range []struct {
				owner int
				file  string
				bad   bool
			}{
				{999, "", true}, {1, "", true}, {2, "/admin/uploads/wrong.txt", true}, {2, "/admin/uploads/" + name, true},
				{2, "/admin/uploads/missing_contract.png", false}, {2, "https://example.com/file.txt", false}, {2, "", false},
			} {
				row := map[string]any{"owner": tc.owner, "file": tc.file}
				var item any = row
				if builder {
					item = map[string]any{"type": "row", "data": row}
				}
				body, _ := json.Marshal(map[string]any{"items": []any{item}})
				endpoint := "/admin/records"
				if method == "PUT" {
					endpoint += "/1"
				}
				req := httptest.NewRequest(method, endpoint, strings.NewReader(string(body))).WithContext(ctx)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Accept", "application/json")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if tc.bad {
					var response struct{ Errors map[string]string }
					_ = json.Unmarshal(rec.Body.Bytes(), &response)
					if rec.Code != 422 || response.Errors["items"] == "" || !strings.Contains(response.Errors["items"], "1") {
						t.Fatalf("builder=%v %s %+v: %d %s", builder, method, tc, rec.Code, rec.Body.String())
					}
				} else if rec.Code < 200 || rec.Code >= 400 {
					t.Fatalf("builder=%v %s %+v: %d %s", builder, method, tc, rec.Code, rec.Body.String())
				}
			}
		}
	}
}

func TestNestedUploadValidationRecurses(t *testing.T) {
	field := Repeater("items", "Items", BuilderInput("blocks", "Blocks", Block("image", "Image", FileUploadInput("file", "Evidence").WithAccept("image/png"))))
	value := []any{map[string]any{"blocks": []any{map[string]any{"type": "image", "data": map[string]any{"file": "/uploads/asaka/bad.txt"}}}}}
	p := New("Test", "/admin").WithoutAuth()
	r := web.NewRequest(httptest.NewRequest("POST", "/", nil))
	errs, err := p.uploadFieldErrors(r, []Field{field}, map[string]any{"items": value})
	if err != nil || !strings.Contains(errs["items"], "Evidence") || !strings.Contains(errs["items"], "Blocks") {
		t.Fatalf("%v %v", errs, err)
	}
}

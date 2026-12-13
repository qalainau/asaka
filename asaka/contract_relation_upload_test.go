package asaka

import (
	"context"
	"encoding/base64"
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

type contractRelatedRecord struct {
	ID       int64
	Title    string
	TenantID int64
}

func (contractRelatedRecord) TableName() string { return "contract_related_records" }

func TestContractRelationSamplesAndUploadMetadata(t *testing.T) {
	t.Setenv("APP_ENV", "testing")
	conn, err := db.Open(db.Config{URL: "sqlite://" + t.TempDir() + "/contract.sqlite"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	for _, sql := range []string{
		`CREATE TABLE contract_related_records (id INTEGER PRIMARY KEY, title TEXT, tenant_id INTEGER)`,
		`INSERT INTO contract_related_records VALUES (1,'A hidden',1),(2,'B allowed',1),(3,'A other tenant',2)`,
		`CREATE TABLE contract_parents (id INTEGER PRIMARY KEY, related_id INTEGER, remote_id INTEGER, tenant_id INTEGER)`,
	} {
		if _, err := conn.ExecContext(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	related := &Resource{Slug: "related", Model: Model[contractRelatedRecord](), Policy: ModelPolicy(GuestAbilities[contractRelatedRecord, struct{}]{Scope: func(ctx context.Context, _ *struct{}, q *model.Builder[contractRelatedRecord]) *model.Builder[contractRelatedRecord] {
		if ctx.(*web.Request).Header.Get("X-Role") == "none" {
			return q.Where("id", "=", -1)
		}
		return q.Where("id", ">", 1)
	}})}
	parent := &Resource{Slug: "parents", Table: "contract_parents", Fields: []Field{
		BelongsToSelect("related_id", "Related", "contract_related_records", "title"),
		BelongsToSelect("remote_id", "Remote", "contract_related_records", "title").MakeAsyncSearch(),
		FileUploadInput("attachment", "Attachment").WithAccept("text/csv").WithMaxSizeKB(10).MakeMultiple(),
	}}
	p := New("Test", "/admin").WithoutAuth().WithDialect(DialectSQLite).WithContract(ContractConfig{Enabled: true, FormScenarios: true}).WithTenancy("tenant_id", TenantConfig{ListTenants: func(context.Context) ([]TenantOption, error) { return []TenantOption{{ID: "1", Name: "One"}}, nil }}).Register(parent, related)
	h := mountTestKernel(t, p)
	for _, role := range []string{"viewer", "none"} {
		req := httptest.NewRequest(http.MethodGet, "/admin/_contract/manifest.json", nil).WithContext(ctx)
		req.Header.Set("X-Role", role)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", role, rec.Code, rec.Body.String())
		}
		var manifest contractManifest
		if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
			t.Fatal(err)
		}
		found, choose, upload := false, false, false
		for _, route := range manifest.Routes {
			if route.Name == "parents-create" {
				found = true
				fields := route.AsakaForm.Fields
				if len(fields) != 3 {
					t.Fatal(fields)
				}
				if role == "viewer" && (fields[0].Sample != "2" || fields[1].Sample != "2") {
					t.Fatalf("scoped relation samples: %+v", fields)
				}
				if fields[1].SearchEndpoint != "/admin/parents/_api/options/remote_id" {
					t.Fatal(fields[1])
				}
				if role == "viewer" && (fields[1].SearchSample == nil || fields[1].SearchSample.Query != "B a" || fields[1].SearchSample.Value != "2") {
					t.Fatal(fields[1])
				}
				if role == "none" && (fields[0].Sample != nil || fields[1].Sample != nil) {
					t.Fatalf("unavailable relation samples: %+v", fields)
				}
				reasons := map[string]bool{}
				for _, gap := range route.AsakaForm.Unsupported {
					reasons[gap.Reason] = true
				}
				if reasons["belongs_to_async_search"] || reasons["belongs_to"] || (role == "none" && !reasons["belongs_to_no_record"]) {
					t.Fatal(reasons)
				}
				file := fields[2]
				if file.UploadEndpoint != "/admin/upload" || file.Accept != "text/csv" || file.MaxSizeKB != 10 || !file.Multiple || file.UploadFile == nil || file.UploadFile.MIME != "text/csv" || file.UploadRejectFile == nil || file.UploadRejectFile.MIME == "text/csv" || file.UploadOversizeFile == nil {
					t.Fatalf("upload metadata: %+v", file)
				}
			}
			if route.Name == "parents-create-choose-related_id" {
				choose = true
				if route.Steps[0].Action != "select" || route.Steps[0].Value != "2" {
					t.Fatal(route.Steps)
				}
			}
			if route.Name == "parents-create-upload-attachment" {
				upload = true
				if route.Steps[0].Action != "upload" || route.Steps[0].File == nil || !strings.HasSuffix(route.Steps[0].Selector, "[data-asaka-file-input]") || route.Steps[1].Action != "wait_fn" || !strings.Contains(route.Steps[1].Value, "data-asaka-uploaded-file") {
					t.Fatal(route.Steps)
				}
			}
			if route.Name == "parents-create-remote_id-search" && role != "viewer" {
				t.Fatal("search scenario without a record")
			}
		}
		if !found || choose != (role == "viewer") || !upload {
			t.Fatalf("role=%s found=%v choose=%v upload=%v", role, found, choose, upload)
		}
	}
	var count int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_parents`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("manifest wrote records: %d %v", count, err)
	}
}

func TestContractUploadSamplesAndDisabledUploads(t *testing.T) {
	for _, tc := range []struct{ accept, mime string }{{"", "image/png"}, {"image/*", "image/png"}, {".png", "image/png"}, {"text/plain", "text/plain"}, {"text/csv", "text/csv"}, {"application/pdf", "application/pdf"}, {"application/zip", ""}} {
		file := contractUploadFile(Field{Accept: tc.accept})
		if tc.mime == "" {
			if file != nil {
				t.Fatal(file)
			}
			continue
		}
		if file == nil || file.MIME != tc.mime {
			t.Fatalf("%s: %+v", tc.accept, file)
		}
		data, err := base64.StdEncoding.DecodeString(file.Base64)
		if err != nil {
			t.Fatal(err)
		}
		ext, _, reason := validateUploadFile(file.Name, int64(len(data)), 1)
		if reason != "" {
			t.Fatal(reason)
		}
		if _, reason := validateUploadContent(ext, data); reason != "" {
			t.Fatal(reason)
		}
	}
	p := New("Test", "/admin")
	p.uploadsExempt = true
	route := contractRoute{Kind: "resource_create"}
	r := web.NewRequest(httptest.NewRequest("GET", "/admin/records/create", nil))
	route.addForm(translator{}, nil, []Field{FileUploadInput("file", "File")}, nil, nil, contractFormRequest{p, r, &Resource{}})
	if f := route.AsakaForm.Fields[0]; f.UploadEndpoint != "" || f.UploadGap != "uploads_disabled" {
		t.Fatalf("disabled uploads: %+v", f)
	}
	for _, scenario := range route.formScenarios() {
		for _, step := range scenario.Steps {
			if step.Action == "upload" {
				t.Fatal("disabled upload scenario")
			}
		}
	}
	if gap := contractBrowserGap(Field{Type: "file_upload", Accept: "application/zip"}, nil); gap != "file_upload_no_sample" {
		t.Fatal(gap)
	}
}

package asaka

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func TestUploadFieldValidation(t *testing.T) {
	p := New("Test", "/admin").WithoutAuth()
	r := web.NewRequest(httptest.NewRequest("POST", "/", nil))
	for _, tc := range []struct {
		accept, url string
		refused     bool
	}{
		{".pdf", "/uploads/asaka/report.pdf", false},
		{"application/pdf", "/uploads/asaka/report.PDF", false},
		{"image/*", "/uploads/asaka/logo.png", false},
		{"*/*", "/uploads/asaka/report.txt", false},
		{".png, application/pdf", "/uploads/asaka/report.pdf", false},
		{"image/*", "/uploads/asaka/report.pdf", true},
		{"application/pdf", "/uploads/asaka/logo.png", true},
		{".pdf", "/uploads/asaka/logo.png", true},
		{"image/*", "https://example.com/report.pdf", false},
		{"image/*", "/uploads/asaka/../report.pdf", false},
		{"image/*", "/uploads/asaka/sub/report.pdf", false},
		{"image/*", `/uploads/asaka/sub\report.pdf`, false},
	} {
		f := FileUploadInput("file", "File").WithAccept(tc.accept)
		errs, err := p.uploadFieldErrors(r, []Field{f}, map[string]any{"file": tc.url})
		if err != nil || (errs["file"] != "") != tc.refused {
			t.Errorf("%+v: %v %v", tc, errs, err)
		}
		if tc.refused && !strings.Contains(errs["file"], tc.accept) {
			t.Fatal(errs)
		}
	}
	localDir := p.uploadLocalDir()
	if err := os.MkdirAll(localDir, 0755); err != nil {
		t.Fatal(err)
	}
	name := "v045_" + randomHex(8) + "_contract.txt"
	path := filepath.Join(localDir, name)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 1025)), 0644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	for _, tc := range []struct {
		limit   int
		name    string
		refused bool
	}{{1, name, true}, {2, name, false}, {1, "missing_contract.txt", false}} {
		f := FileUploadInput("file", "File").WithMaxSizeKB(tc.limit)
		errs, err := p.uploadFieldErrors(r, []Field{f}, map[string]any{"file": p.uploadURLPrefix() + tc.name})
		if err != nil || (errs["file"] != "") != tc.refused {
			t.Fatalf("%+v: %v %v", tc, errs, err)
		}
	}
	for _, value := range []any{[]string{"/uploads/asaka/good.png", "/uploads/asaka/bad.txt"}, []any{"/uploads/asaka/good.png", "/uploads/asaka/bad.txt"}, `["/uploads/asaka/good.png","/uploads/asaka/bad.txt"]`} {
		errs, err := p.uploadFieldErrors(r, []Field{FileUploadInput("file", "File").WithAccept("image/*").MakeMultiple()}, map[string]any{"file": value})
		if err != nil || errs["file"] == "" {
			t.Fatalf("multiple %v: %v %v", value, errs, err)
		}
	}
}

type uploadFieldRecord struct {
	ID   int64  `json:"id"`
	File string `json:"file"`
}

func (uploadFieldRecord) TableName() string { return "upload_records" }

func TestUploadFieldsRefusedAtSave(t *testing.T) {
	conn, err := db.Open(db.Config{URL: "sqlite://" + t.TempDir() + "/upload.sqlite"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx := conn.Context(context.Background())
	for _, query := range []string{`CREATE TABLE upload_records (id INTEGER PRIMARY KEY, file TEXT, created_at DATETIME, updated_at DATETIME)`, `INSERT INTO upload_records(id,file) VALUES (1,'old')`,
		`CREATE TABLE upload_children (id INTEGER PRIMARY KEY, parent_id INTEGER, file TEXT, created_at DATETIME, updated_at DATETIME)`,
		`INSERT INTO upload_children(id,parent_id,file) VALUES (1,1,'old')`,
		`CREATE TABLE upload_pivot (parent_id INTEGER, child_id INTEGER, file TEXT)`} {
		if _, err := conn.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	field := FileUploadInput("file", "Attachment").WithAccept("image/*")
	calls := 0
	action := NewAction("upload", "Upload").WithForm(field.Node()).WithRunForm(func(context.Context, []int64, map[string]any) (string, error) { calls++; return "Saved", nil })
	res := &Resource{Slug: "records", Table: "upload_records", Fields: []Field{field, BelongsToSelect("child_id", "Child", "upload_children", "file").WithCreateOptionForm(field.Node())}, HeaderActions: []Action{action}, Relations: []RelationTab{
		{Slug: "children", Table: "upload_children", ForeignKey: "parent_id", Fields: []Field{field}, CanCreate: true, CanUpdate: true},
		{Slug: "attachments", Type: "belongs_to_many", Table: "upload_children", PivotTable: "upload_pivot", ParentPivotKey: "parent_id", RelatedPivotKey: "child_id", PivotFields: []Field{field}, CanAttach: true},
	}}
	p := New("Test", "/admin").WithoutAuth().WithDialect(DialectSQLite).Register(res).RegisterPages(&Page{Slug: "upload", FormSchema: Schema(field.Node()), OnSubmit: func(context.Context, map[string]any) (string, error) { calls++; return "Saved", nil }, HeaderActions: []Action{action}})
	p.Register(&Resource{Slug: "model-records", Model: Model[uploadFieldRecord](), Fields: []Field{field}})
	h := mountTestKernel(t, p)
	for _, tc := range []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", "/admin/records", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"PUT", "/admin/records/1", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"PATCH", "/admin/records/1/inline", map[string]any{"field": "file", "value": "/uploads/asaka/bad.txt"}},
		{"POST", "/admin/model-records", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"PUT", "/admin/model-records/1", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"PATCH", "/admin/model-records/1/inline", map[string]any{"field": "file", "value": "/uploads/asaka/bad.txt"}},
		{"POST", "/admin/records/1/related/children", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"PUT", "/admin/records/1/related/children/1", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"POST", "/admin/records/1/related/attachments/attach", map[string]any{"related_id": 1, "pivot": map[string]any{"file": "/uploads/asaka/bad.txt"}}},
		{"POST", "/admin/records/_api/options/child_id/create", map[string]any{"_screen": "create", "file": "/uploads/asaka/bad.txt"}},
		{"POST", "/admin/records/actions/upload", map[string]any{"data": map[string]any{"file": "/uploads/asaka/bad.txt"}}},
		{"POST", "/admin/pages/upload", map[string]any{"file": "/uploads/asaka/bad.txt"}},
		{"POST", "/admin/pages/upload/actions/upload", map[string]any{"data": map[string]any{"file": "/uploads/asaka/bad.txt"}}},
	} {
		body, _ := json.Marshal(tc.body)
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(string(body))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Attachment must be a file of type: image/*.") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if calls != 0 {
		t.Fatalf("refused callbacks ran %d times", calls)
	}
	var file string
	if err := conn.QueryRowContext(ctx, `SELECT file FROM upload_records WHERE id=1`).Scan(&file); err != nil || file != "old" {
		t.Fatalf("record changed: %s %v", file, err)
	}
}

func TestContractOversizeUploadSamples(t *testing.T) {
	for _, accept := range []string{"image/*", "text/plain", "text/csv", "application/pdf", ".png"} {
		f := Field{Accept: accept, MaxSizeKB: 1}
		sample := contractUploadOversizeFile(f)
		if sample == nil {
			t.Fatal(accept)
		}
		data, err := base64.StdEncoding.DecodeString(sample.Base64)
		if err != nil || len(data) < 2048 || !uploadAccepts(accept, sample.Name) {
			t.Fatalf("%s: %d %v", accept, len(data), err)
		}
		if _, reason := validateUploadContent(filepath.Ext(sample.Name), data); reason != "" {
			t.Fatal(reason)
		}
		outside := contractUploadRejectFile(f)
		if outside == nil || uploadAccepts(accept, outside.Name) {
			t.Fatal(accept)
		}
	}
	if contractUploadRejectFile(Field{Accept: "*/*"}) != nil || contractUploadOversizeFile(Field{Accept: ".zip", MaxSizeKB: 1}) != nil || contractUploadOversizeFile(Field{MaxSizeKB: 1025}) != nil {
		t.Fatal("unsupported sample emitted")
	}
}

func TestUploadFieldSizeOnDisk(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{Env: config.NewEnv(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:"}), Drivers: []db.Driver{sqlite.Driver}}, laraveltest.FakeDisk("local"))
	r := web.NewRequest(httptest.NewRequest("POST", "/", nil)).WithContext(c.Context())
	p := New("Test", "/admin").WithoutAuth().WithUploadDisk("local")
	field := FileUploadInput("file", "File").WithMaxSizeKB(1)
	disk, err := p.uploadDiskOf(r)
	if err != nil {
		t.Fatal(err)
	}
	name := "v045_disk_" + randomHex(8) + "_contract.txt"
	for _, size := range []int{1024, 1025} {
		if err := disk.Put(r, p.uploadDiskKey(name), []byte(strings.Repeat("x", size))); err != nil {
			t.Fatal(err)
		}
		errs, err := p.uploadFieldErrors(r, []Field{field}, map[string]any{"file": p.uploadURLPrefix() + name})
		if err != nil || (errs["file"] != "") != (size > 1024) {
			t.Fatalf("size %d: %v %v", size, errs, err)
		}
	}
	if err := disk.Delete(r, p.uploadDiskKey(name)); err != nil {
		t.Fatal(err)
	}
	if errs, err := p.uploadFieldErrors(r, []Field{field}, map[string]any{"file": p.uploadURLPrefix() + name}); err != nil || len(errs) != 0 {
		t.Fatalf("missing file: %v %v", errs, err)
	}
	p.WithUploadDisk("missing")
	if _, err := p.uploadFieldErrors(r, []Field{field}, map[string]any{"file": p.uploadURLPrefix() + name}); err == nil {
		t.Fatal("bad disk configuration was swallowed")
	}
}

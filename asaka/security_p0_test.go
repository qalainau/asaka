package asaka

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"go.laravel.com/web"
)

func TestQuoteIdent(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"orders", `"orders"`},
		{"tenant_id", `"tenant_id"`},
		{`bad"col`, `"bad""col"`},
		{`x"; DROP TABLE users; --`, `"x""; DROP TABLE users; --"`},
		{"", `""`},
	}
	for _, tc := range cases {
		if got := quoteIdent(tc.in); got != tc.want {
			t.Errorf("quoteIdent(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNeutralizeCSVCell(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"Acme Corp", "Acme Corp"},
		{"12345", "12345"},
		{"=CMD|' /C calc'!A0", "'=CMD|' /C calc'!A0"},
		{"+1+1", "'+1+1"},
		{"-2+3", "'-2+3"},
		{"@SUM(A1:A2)", "'@SUM(A1:A2)"},
		{"\t=1+1", "'\t=1+1"},
		{"\r=1+1", "'\r=1+1"},
	}
	for _, tc := range cases {
		if got := neutralizeCSVCell(tc.in); got != tc.want {
			t.Errorf("neutralizeCSVCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidateUploadContent_MIMESpoofingAndSVG(t *testing.T) {
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	pdfHeader := []byte("%PDF-1.4\n%test")
	cleanSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle cx="10" cy="10" r="5"/></svg>`)
	scriptSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	htmlPayload := []byte(`<!DOCTYPE html><html><body><script>alert(1)</script></body></html>`)
	scriptPayload := []byte(`<script>alert('xss')</script>`)

	if mime, errMsg := validateUploadContent(".png", pngHeader); errMsg != "" || mime != "image/png" {
		t.Fatalf("expected valid PNG, got mime=%q err=%q", mime, errMsg)
	}
	if mime, errMsg := validateUploadContent(".pdf", pdfHeader); errMsg != "" || mime != "application/pdf" {
		t.Fatalf("expected valid PDF, got mime=%q err=%q", mime, errMsg)
	}
	if mime, errMsg := validateUploadContent(".svg", cleanSVG); errMsg != "" || mime != "image/svg+xml" {
		t.Fatalf("expected clean SVG to pass, got mime=%q err=%q", mime, errMsg)
	}
	if mime, errMsg := validateUploadContent(".csv", []byte("id,name\n1,Acme\n")); errMsg != "" || mime != "text/csv" {
		t.Fatalf("expected valid CSV, got mime=%q err=%q", mime, errMsg)
	}

	// Spoofed payloads must be rejected
	spoofCases := []struct {
		ext  string
		data []byte
	}{
		{".png", htmlPayload},
		{".jpg", scriptPayload},
		{".pdf", htmlPayload},
		{".txt", htmlPayload},
		{".csv", scriptPayload},
		{".json", htmlPayload},
		{".svg", htmlPayload},
		{".svg", scriptSVG},
		{".png", nil},
	}
	for _, sc := range spoofCases {
		if _, errMsg := validateUploadContent(sc.ext, sc.data); errMsg == "" {
			t.Errorf("expected spoofed/invalid payload for %s to be rejected", sc.ext)
		}
	}
}

func TestApplyUploadServeHeaders(t *testing.T) {
	// Raster image: nosniff, no attachment disposition
	pngResp := applyUploadServeHeaders(web.Text("ok"), "123_abcd_logo.png")
	if got := pngResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected nosniff on PNG, got %q", got)
	}
	if got := pngResp.Header.Get("Content-Disposition"); got != "" {
		t.Fatalf("expected inline PNG (no Content-Disposition), got %q", got)
	}

	// SVG: must be forced as attachment with sandbox CSP and nosniff
	svgResp := applyUploadServeHeaders(web.Text("<svg/>"), "123_abcd_icon.svg")
	if got := svgResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected nosniff on SVG, got %q", got)
	}
	if got := svgResp.Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment") {
		t.Fatalf("expected attachment Content-Disposition on SVG, got %q", got)
	}
	if got := svgResp.Header.Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
		t.Fatalf("expected sandbox CSP on SVG, got %q", got)
	}
}

func TestBuildCheckUniqueQuery_SoftDeletesAndTenant(t *testing.T) {
	p := New("Admin", "/admin")
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(ctx context.Context) (any, bool) { return "t_42", true }

	resSoft := &Resource{Table: "customers", SoftDeletes: true}
	q, args := p.buildCheckUniqueQuery(context.Background(), resSoft, "email", "a@example.com", 7)
	if !strings.Contains(q, `"deleted_at" IS NULL`) {
		t.Fatalf("expected SoftDeletes predicate in checkUnique SQL, got: %s", q)
	}
	if !strings.Contains(q, `"id" != $2`) {
		t.Fatalf("expected excludeID predicate in checkUnique SQL, got: %s", q)
	}
	if !strings.Contains(q, `"tenant_id" = $3`) {
		t.Fatalf("expected tenant predicate in checkUnique SQL, got: %s", q)
	}
	if len(args) != 3 || args[0] != "a@example.com" || args[1] != int64(7) || args[2] != "t_42" {
		t.Fatalf("unexpected args: %#v", args)
	}

	resHard := &Resource{Table: "customers", SoftDeletes: false}
	qHard, _ := p.buildCheckUniqueQuery(context.Background(), resHard, "email", "a@example.com", 0)
	if strings.Contains(qHard, "deleted_at") {
		t.Fatalf("did not expect deleted_at in non-soft-delete query: %s", qHard)
	}
}

func TestBuildFilterWhere_SoftDeletes(t *testing.T) {
	res := &Resource{
		Table:       "orders",
		SoftDeletes: true,
		Filters: []Filter{
			SelectFilter("status", "Status", []Option{{Value: "open", Label: "Open"}}),
		},
	}

	// Default (no trashed filter param) excludes soft-deleted rows
	active, where, args, nextIdx := buildFilterWhere(res, url.Values{"filter_status": {"open"}}, []string{"1=1"}, nil, 1)
	if active["status"] != "open" {
		t.Fatalf("expected active status filter, got %#v", active)
	}
	joined := strings.Join(where, " AND ")
	if !strings.Contains(joined, `base."deleted_at" IS NULL`) {
		t.Fatalf("expected SoftDeletes filter in WHERE, got: %s", joined)
	}
	if len(args) != 1 || args[0] != "open" || nextIdx != 2 {
		t.Fatalf("unexpected args=%#v nextIdx=%d", args, nextIdx)
	}

	// Trashed filter "only" switches to IS NOT NULL
	res.Filters = append(res.Filters, Filter{Name: "trashed", Label: "Trashed", Type: "trashed"})
	_, whereOnly, _, _ := buildFilterWhere(res, url.Values{"filter_trashed": {"only"}}, []string{"1=1"}, nil, 1)
	if !strings.Contains(strings.Join(whereOnly, " AND "), `base."deleted_at" IS NOT NULL`) {
		t.Fatalf("expected IS NOT NULL for trashed=only, got: %v", whereOnly)
	}
}

func TestValidateProfilePayload(t *testing.T) {
	// Password with leading/trailing spaces must NOT be trimmed
	name, email, pass, errs := validateProfilePayload(map[string]any{
		"name":     "  Alice  ",
		"email":    "  alice@example.com ",
		"password": "  secret  ",
	})
	if len(errs) != 0 {
		t.Fatalf("expected valid payload, got errs=%#v", errs)
	}
	if name != "Alice" || email != "alice@example.com" {
		t.Fatalf("expected trimmed name/email, got name=%q email=%q", name, email)
	}
	if pass != "  secret  " {
		t.Fatalf("expected password whitespace preserved, got %q", pass)
	}

	// Spaces-only 8-char password is NOT trimmed to empty
	_, _, passSpaces, errs := validateProfilePayload(map[string]any{
		"name":     "Alice",
		"email":    "alice@example.com",
		"password": "        ",
	})
	if len(errs) != 0 || passSpaces != "        " {
		t.Fatalf("expected 8-space password preserved without trimming, got pass=%q errs=%#v", passSpaces, errs)
	}

	// Short password fails
	_, _, _, errs = validateProfilePayload(map[string]any{
		"name":     "Alice",
		"email":    "alice@example.com",
		"password": "short",
	})
	if errs["password"] == "" {
		t.Fatalf("expected short password error, got %#v", errs)
	}

	// Empty/nil password allowed (no password change)
	_, _, passEmpty, errs := validateProfilePayload(map[string]any{
		"name":  "Alice",
		"email": "alice@example.com",
	})
	if len(errs) != 0 || passEmpty != "" {
		t.Fatalf("expected nil password to be allowed, got pass=%q errs=%#v", passEmpty, errs)
	}

	// Missing name & invalid email fail
	_, _, _, errs = validateProfilePayload(map[string]any{
		"name":  "   ",
		"email": "not-an-email",
	})
	if errs["name"] == "" || errs["email"] == "" {
		t.Fatalf("expected name and email validation errors, got %#v", errs)
	}
}

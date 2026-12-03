package asaka

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/web"
)

func TestValidateFieldValue_Required(t *testing.T) {
	f := TextInput("order_number", "Order Number").MakeRequired()

	for _, raw := range []any{nil, "", "   "} {
		if _, errMsg := validateFieldValue(f, raw); errMsg == "" {
			t.Fatalf("expected required error for %#v, got empty", raw)
		}
	}

	val, errMsg := validateFieldValue(f, "  ORD-100  ")
	if errMsg != "" {
		t.Fatalf("unexpected error: %s", errMsg)
	}
	if val != "ORD-100" {
		t.Fatalf("expected trimmed value ORD-100, got %#v", val)
	}
}

func TestValidateFieldValue_NumberMinMaxAndInvalid(t *testing.T) {
	f := NumberInput("amount", "Amount").MakeRequired().WithMin(1).WithMax(10000)

	// Invalid number
	if _, errMsg := validateFieldValue(f, "not-a-number"); !strings.Contains(errMsg, "valid number") {
		t.Fatalf("expected invalid number error, got %q", errMsg)
	}

	// Below min (0)
	if _, errMsg := validateFieldValue(f, 0); !strings.Contains(errMsg, "at least 1") {
		t.Fatalf("expected min error for 0, got %q", errMsg)
	}

	// Below min (negative float64 from JSON)
	if _, errMsg := validateFieldValue(f, float64(-5)); !strings.Contains(errMsg, "at least 1") {
		t.Fatalf("expected min error for -5, got %q", errMsg)
	}

	// Above max
	if _, errMsg := validateFieldValue(f, 10001); !strings.Contains(errMsg, "at most 10000") {
		t.Fatalf("expected max error for 10001, got %q", errMsg)
	}

	// Boundary values pass
	for _, raw := range []any{1, float64(500), "10000"} {
		val, errMsg := validateFieldValue(f, raw)
		if errMsg != "" {
			t.Fatalf("expected valid value for %#v, got error %q", raw, errMsg)
		}
		if _, ok := val.(int64); !ok {
			t.Fatalf("expected int64 value, got %T", val)
		}
	}
}

func TestValidateFieldValue_StringRuneMinMax(t *testing.T) {
	f := TextInput("name", "Name").WithMin(3).WithMax(5)

	// Optional empty string passes
	if _, errMsg := validateFieldValue(f, ""); errMsg != "" {
		t.Fatalf("expected optional empty string to pass, got %q", errMsg)
	}

	// Too short (2 runes)
	if _, errMsg := validateFieldValue(f, "日本"); !strings.Contains(errMsg, "at least 3") {
		t.Fatalf("expected min rune length error, got %q", errMsg)
	}

	// Exactly 3 multi-byte runes passes
	if val, errMsg := validateFieldValue(f, "日本語"); errMsg != "" || val != "日本語" {
		t.Fatalf("expected 3-rune string to pass, got val=%#v err=%q", val, errMsg)
	}

	// Too long (6 runes)
	if _, errMsg := validateFieldValue(f, "あいうえおか"); !strings.Contains(errMsg, "at most 5") {
		t.Fatalf("expected max rune length error, got %q", errMsg)
	}
}

func TestValidateFieldValue_CustomValidator(t *testing.T) {
	f := TextInput("code", "Code").MakeRequired().WithValidator(func(val any) string {
		s, _ := val.(string)
		if !strings.HasPrefix(s, "ORD-") {
			return "Code must start with ORD-."
		}
		return ""
	})

	if _, errMsg := validateFieldValue(f, "INV-123"); errMsg != "Code must start with ORD-." {
		t.Fatalf("expected custom validator error, got %q", errMsg)
	}

	if val, errMsg := validateFieldValue(f, "ORD-999"); errMsg != "" || val != "ORD-999" {
		t.Fatalf("expected custom validator pass, got val=%#v err=%q", val, errMsg)
	}
}

func TestExtractFieldValues(t *testing.T) {
	res := &Resource{
		Fields: []Field{
			TextInput("order_number", "Order Number").MakeRequired(),
			NumberInput("amount", "Amount").MakeRequired().WithMin(1),
			TextInput("notes", "Notes").WithMax(10),
		},
	}

	_, _, _, errs := extractFieldValues(res, map[string]any{
		"order_number": "",
		"amount":       0,
		"notes":        "this string is way too long",
	})
	if len(errs) != 3 {
		t.Fatalf("expected 3 validation errors, got %d: %#v", len(errs), errs)
	}

	cols, placeholders, vals, errs := extractFieldValues(res, map[string]any{
		"order_number": "ORD-2026-0001",
		"amount":       float64(2500),
		"notes":        "ok",
	})
	if len(errs) != 0 {
		t.Fatalf("expected no errors, got %#v", errs)
	}
	if len(cols) != 3 || len(placeholders) != 3 || len(vals) != 3 {
		t.Fatalf("expected 3 cols/placeholders/vals, got %d/%d/%d", len(cols), len(placeholders), len(vals))
	}
	if vals[1] != int64(2500) {
		t.Fatalf("expected int64(2500), got %#v", vals[1])
	}
}

func TestPolicyDefaultsAndDeny(t *testing.T) {
	var defaultPolicy Policy
	if !defaultPolicy.AllowsView(nil) || !defaultPolicy.AllowsCreate(nil) || !defaultPolicy.AllowsUpdate(nil) || !defaultPolicy.AllowsDelete(nil) {
		t.Fatalf("expected zero-value Policy to allow all actions")
	}

	readOnly := Policy{
		CanView:   func(*web.Request) bool { return true },
		CanCreate: func(*web.Request) bool { return false },
		CanUpdate: func(*web.Request) bool { return false },
		CanDelete: func(*web.Request) bool { return false },
	}
	if !readOnly.AllowsView(nil) {
		t.Fatalf("expected AllowsView to be true")
	}
	if readOnly.AllowsCreate(nil) || readOnly.AllowsUpdate(nil) || readOnly.AllowsDelete(nil) {
		t.Fatalf("expected create/update/delete to be denied")
	}
}

func TestMultiTenantScoping(t *testing.T) {
	ctx := context.Background()
	res := &Resource{Slug: "orders", Table: "orders"}
	skipRes := &Resource{Slug: "plans", Table: "plans", SkipTenant: true}

	// 1. Unconfigured panel -> no-op
	p := New("Asaka", "/admin")
	where, args, nextIdx := p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, nil, 1)
	if len(where) != 1 || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no-op when TenantColumn is empty, got where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 2. Configured panel with active resolver
	p.TenantColumn = "tenant_id"
	p.TenantResolver = func(context.Context) (any, bool) {
		return int64(42), true
	}

	// With table alias
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, []any{}, 1)
	if len(where) != 2 || where[1] != `base."tenant_id" = $1` || len(args) != 1 || args[0] != int64(42) || nextIdx != 2 {
		t.Fatalf("unexpected aliased tenant where: where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// Without table alias, starting at argIdx=3
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "", []string{`"id" = $1`, `"status" = $2`}, []any{1, "pending"}, 3)
	if len(where) != 3 || where[2] != `"tenant_id" = $3` || len(args) != 3 || args[2] != int64(42) || nextIdx != 4 {
		t.Fatalf("unexpected unaliased tenant where: where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 3. SkipTenant resource -> no-op
	where, args, nextIdx = p.appendTenantWhere(ctx, skipRes, "base", []string{"1=1"}, nil, 1)
	if len(where) != 1 || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no-op for SkipTenant resource, got where=%v args=%v idx=%d", where, args, nextIdx)
	}

	// 4. Resolver returns (_, false) -> no-op
	p.TenantResolver = func(context.Context) (any, bool) {
		return nil, false
	}
	where, args, nextIdx = p.appendTenantWhere(ctx, res, "base", []string{"1=1"}, nil, 1)
	if len(where) != 1 || len(args) != 0 || nextIdx != 1 {
		t.Fatalf("expected no-op when resolver returns false, got where=%v args=%v idx=%d", where, args, nextIdx)
	}
}

func TestPanelGuardShortCircuit(t *testing.T) {
	calledNext := false
	p := New("Asaka", "/admin")
	p.Guard = func(*web.Request) *web.Response {
		return web.Abort(http.StatusUnauthorized)
	}

	wrapped := p.withGuard(func(*web.Request) *web.Response {
		calledNext = true
		return web.JSON(map[string]any{"ok": true})
	})

	resp := wrapped(nil)
	if resp == nil {
		t.Fatalf("expected guard response, got nil")
	}
	if calledNext {
		t.Fatalf("expected guard to short-circuit before calling handler")
	}
}

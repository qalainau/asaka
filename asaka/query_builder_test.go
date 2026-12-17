package asaka

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func sampleQueryBuilderFilter() Filter {
	statuses := []Option{
		{Value: "pending", Label: "Pending"},
		{Value: "shipped", Label: "Shipped"},
	}
	return QueryBuilderFilter("qb", "Query Builder",
		TextConstraint("order_number", "Order #"),
		NumberConstraint("amount", "Amount"),
		DateConstraint("due_date", "Due Date"),
		SelectConstraint("status", "Status", statuses),
		BooleanConstraint("is_priority", "Priority"),
	)
}

func TestQueryBuilderConstructors(t *testing.T) {
	f := sampleQueryBuilderFilter()
	if f.Type != "query_builder" {
		t.Fatalf("expected type query_builder, got %q", f.Type)
	}
	if len(f.Constraints) != 5 {
		t.Fatalf("expected 5 constraints, got %d", len(f.Constraints))
	}
	wantTypes := []string{"text", "number", "date", "select", "boolean"}
	for i, want := range wantTypes {
		if f.Constraints[i].Type != want {
			t.Errorf("constraint[%d].Type = %q, want %q", i, f.Constraints[i].Type, want)
		}
	}
	if len(f.Constraints[3].Options) != 2 {
		t.Errorf("expected 2 options on select constraint, got %d", len(f.Constraints[3].Options))
	}

	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if !strings.Contains(string(raw), `"constraints"`) {
		t.Errorf("expected JSON to include constraints: %s", string(raw))
	}
}

func TestBuildQueryBuilderClause_Combinators(t *testing.T) {
	f := sampleQueryBuilderFilter()

	tests := []struct {
		name       string
		combinator string
		wantJoin   string
	}{
		{"explicit and", "and", " AND "},
		{"explicit or", "or", " OR "},
		{"uppercase OR", "OR", " OR "},
		{"empty defaults to AND", "", " AND "},
		{"injection combinator defaults to AND", "or 1=1 --", " AND "},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{
				"combinator": tc.combinator,
				"rules": []map[string]string{
					{"field": "status", "op": "=", "value": "pending"},
					{"field": "amount", "op": ">", "value": "100"},
				},
			}
			b, _ := json.Marshal(payload)

			clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 1, DialectPostgres)
			wantClause := `(base."status" = $1` + tc.wantJoin + `base."amount" > $2)`
			if clause != wantClause {
				t.Errorf("clause = %q, want %q", clause, wantClause)
			}
			wantArgs := []any{"pending", float64(100)}
			if !reflect.DeepEqual(args, wantArgs) {
				t.Errorf("args = %#v, want %#v", args, wantArgs)
			}
			if nextIdx != 3 {
				t.Errorf("nextIdx = %d, want 3", nextIdx)
			}
		})
	}
}

func TestBuildQueryBuilderClause_TextOperators(t *testing.T) {
	f := sampleQueryBuilderFilter()

	tests := []struct {
		op       string
		value    string
		wantSQL  string
		wantArgs []any
	}{
		{"contains", "ORD", `(CAST(base."order_number" AS TEXT) ILIKE $1 ESCAPE '\')`, []any{"%ORD%"}},
		{"not_contains", "TEST", `(CAST(base."order_number" AS TEXT) NOT ILIKE $1 ESCAPE '\')`, []any{"%TEST%"}},
		{"=", "ORD-1", `(base."order_number" = $1)`, []any{"ORD-1"}},
		{"!=", "ORD-2", `(base."order_number" != $1)`, []any{"ORD-2"}},
		{"starts_with", "ORD-", `(CAST(base."order_number" AS TEXT) ILIKE $1 ESCAPE '\')`, []any{"ORD-%"}},
		{"ends_with", "-99", `(CAST(base."order_number" AS TEXT) ILIKE $1 ESCAPE '\')`, []any{"%-99"}},
		{"is_blank", "", `((base."order_number" IS NULL OR base."order_number" = ''))`, nil},
		{"is_not_blank", "", `((base."order_number" IS NOT NULL AND base."order_number" != ''))`, nil},
		{"contains", "   ", "", nil},
		{"unknown_op", "ORD", "", nil},
	}

	for _, tc := range tests {
		t.Run(tc.op+"_"+tc.value, func(t *testing.T) {
			b, _ := json.Marshal(queryBuilderPayload{
				Combinator: "and",
				Rules:      []queryBuilderRule{{Field: "order_number", Op: tc.op, Value: tc.value}},
			})
			clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 1, DialectPostgres)
			if clause != tc.wantSQL {
				t.Errorf("clause = %q, want %q", clause, tc.wantSQL)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Errorf("args = %#v, want %#v", args, tc.wantArgs)
			}
			wantNext := 1 + len(tc.wantArgs)
			if nextIdx != wantNext {
				t.Errorf("nextIdx = %d, want %d", nextIdx, wantNext)
			}
		})
	}
}

func TestBuildQueryBuilderClause_NumberDateSelectBoolean(t *testing.T) {
	f := sampleQueryBuilderFilter()

	// Number operators
	for _, op := range []string{"=", "!=", ">", ">=", "<", "<="} {
		b, _ := json.Marshal(queryBuilderPayload{
			Combinator: "and",
			Rules:      []queryBuilderRule{{Field: "amount", Op: op, Value: "42.5"}},
		})
		clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 2, DialectPostgres)
		want := `(base."amount" ` + op + ` $2)`
		if clause != want || !reflect.DeepEqual(args, []any{42.5}) || nextIdx != 3 {
			t.Errorf("number op %q: got (%q, %#v, %d), want (%q, [42.5], 3)", op, clause, args, nextIdx, want)
		}
	}

	// Invalid number skipped
	b, _ := json.Marshal(queryBuilderPayload{
		Combinator: "and",
		Rules:      []queryBuilderRule{{Field: "amount", Op: ">", Value: "not-a-number"}},
	})
	if clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 1, DialectPostgres); clause != "" || args != nil || nextIdx != 1 {
		t.Errorf("expected invalid number to be skipped, got (%q, %#v, %d)", clause, args, nextIdx)
	}

	// Date operators
	for _, op := range []string{"=", "!=", ">", ">=", "<", "<="} {
		b, _ := json.Marshal(queryBuilderPayload{
			Combinator: "and",
			Rules:      []queryBuilderRule{{Field: "due_date", Op: op, Value: "2026-12-20"}},
		})
		clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 1, DialectPostgres)
		want := `(base."due_date" ` + op + ` $1)`
		if clause != want || !reflect.DeepEqual(args, []any{"2026-12-20"}) || nextIdx != 2 {
			t.Errorf("date op %q: got (%q, %#v, %d)", op, clause, args, nextIdx)
		}
	}

	// Select operators
	for _, op := range []string{"=", "!="} {
		b, _ := json.Marshal(queryBuilderPayload{
			Combinator: "and",
			Rules:      []queryBuilderRule{{Field: "status", Op: op, Value: "shipped"}},
		})
		clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 1, DialectPostgres)
		want := `(base."status" ` + op + ` $1)`
		if clause != want || !reflect.DeepEqual(args, []any{"shipped"}) || nextIdx != 2 {
			t.Errorf("select op %q: got (%q, %#v, %d)", op, clause, args, nextIdx)
		}
	}

	// Boolean operators
	b, _ = json.Marshal(queryBuilderPayload{
		Combinator: "or",
		Rules: []queryBuilderRule{
			{Field: "is_priority", Op: "is_true"},
			{Field: "is_priority", Op: "is_false"},
			{Field: "is_priority", Op: "invalid_op"},
		},
	})
	clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 5, DialectPostgres)
	wantBool := `(base."is_priority" = TRUE OR base."is_priority" = FALSE)`
	if clause != wantBool || args != nil || nextIdx != 5 {
		t.Errorf("boolean ops: got (%q, %#v, %d), want (%q, nil, 5)", clause, args, nextIdx, wantBool)
	}
}

func TestBuildQueryBuilderClause_SecurityAndEdgeCases(t *testing.T) {
	f := sampleQueryBuilderFilter()

	// Unknown / injected field names must be ignored
	b, _ := json.Marshal(queryBuilderPayload{
		Combinator: "and",
		Rules: []queryBuilderRule{
			{Field: `id; DROP TABLE orders;--`, Op: "=", Value: "1"},
			{Field: "password_hash", Op: "contains", Value: "a"},
			{Field: "status", Op: "= 'x' OR 1=1 --", Value: "pending"},
			{Field: "status", Op: "=", Value: "pending"},
		},
	})
	clause, args, nextIdx := buildQueryBuilderClause(f, string(b), 1, DialectPostgres)
	if clause != `(base."status" = $1)` {
		t.Errorf("expected only whitelisted rule, got %q", clause)
	}
	if !reflect.DeepEqual(args, []any{"pending"}) || nextIdx != 2 {
		t.Errorf("unexpected args/nextIdx: %#v / %d", args, nextIdx)
	}

	// Malformed JSON and empty inputs
	for _, raw := range []string{"", "   ", "{bad json", "null", `{"combinator":"and","rules":[]}`} {
		if c, a, idx := buildQueryBuilderClause(f, raw, 3, DialectPostgres); c != "" || a != nil || idx != 3 {
			t.Errorf("raw=%q: got (%q, %#v, %d), want empty", raw, c, a, idx)
		}
	}

	// Rule cap at 20
	rules := make([]queryBuilderRule, 25)
	for i := range rules {
		rules[i] = queryBuilderRule{Field: "status", Op: "=", Value: "pending"}
	}
	b, _ = json.Marshal(queryBuilderPayload{Combinator: "and", Rules: rules})
	clause, args, nextIdx = buildQueryBuilderClause(f, string(b), 1, DialectPostgres)
	if len(args) != 20 {
		t.Errorf("expected max 20 args, got %d", len(args))
	}
	if nextIdx != 21 {
		t.Errorf("expected nextIdx 21, got %d", nextIdx)
	}
	if strings.Contains(clause, "$21") {
		t.Errorf("clause should not contain $21: %s", clause)
	}
}

func TestBuildFilterWhere_QueryBuilderIntegration(t *testing.T) {
	res := &Resource{
		Table: "orders",
		Filters: []Filter{
			SelectFilter("status", "Status", []Option{{Value: "pending", Label: "Pending"}}),
			sampleQueryBuilderFilter(),
		},
	}

	qbJSON := `{"combinator":"or","rules":[{"field":"order_number","op":"starts_with","value":"ORD-"},{"field":"amount","op":">=","value":"500"},{"field":"injected_col","op":"=","value":"bad"}]}`
	q := url.Values{
		"filter_status": {"pending"},
		"filter_qb":     {qbJSON},
	}

	active, where, args, nextIdx := buildFilterWhere(res, q, []string{"1=1"}, []any{}, 1)
	if active["status"] != "pending" {
		t.Errorf("active[status] = %q, want pending", active["status"])
	}
	if active["qb"] != qbJSON {
		t.Errorf("active[qb] = %q, want %q", active["qb"], qbJSON)
	}
	wantWhere := []string{
		"1=1",
		`base."status" = $1`,
		`(CAST(base."order_number" AS TEXT) ILIKE $2 ESCAPE '\' OR base."amount" >= $3)`,
	}
	if !reflect.DeepEqual(where, wantWhere) {
		t.Errorf("where = %#v, want %#v", where, wantWhere)
	}
	wantArgs := []any{"pending", "ORD-%", float64(500)}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Errorf("args = %#v, want %#v", args, wantArgs)
	}
	if nextIdx != 4 {
		t.Errorf("nextIdx = %d, want 4", nextIdx)
	}

	// Malformed QB JSON should not be added to activeFilters or whereParts
	badQ := url.Values{"filter_qb": {"not-json"}}
	active2, where2, args2, nextIdx2 := buildFilterWhere(res, badQ, []string{"1=1"}, []any{}, 1)
	if _, exists := active2["qb"]; exists {
		t.Errorf("expected malformed qb not to be in activeFilters")
	}
	if len(where2) != 1 || len(args2) != 0 || nextIdx2 != 1 {
		t.Errorf("unexpected state for malformed qb: where=%#v args=%#v nextIdx=%d", where2, args2, nextIdx2)
	}
}

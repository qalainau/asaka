package asaka

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// ExprCase is a single match/then branch inside a switch Expression.
type ExprCase struct {
	Match *Expression `json:"match"`
	Then  *Expression `json:"then"`
}

// Expression is a server- and browser-evaluable JSON AST for reactive form rules
// (hidden_when, disabled_expr, required_expr, label_expr).
type Expression struct {
	Op         string
	Path       string
	Literal    any
	Left       *Expression
	Right      *Expression
	Arg        *Expression
	Values     []*Expression
	Conditions []*Expression
	Condition  *Expression
	Then       *Expression
	Otherwise  *Expression
	Cases      []ExprCase
}

// ExprState references a form state value by dot-separated path (e.g. "status" or "shipping.country").
func ExprState(path string) *Expression {
	return &Expression{Op: "state", Path: path}
}

// ExprValue creates a constant literal expression.
func ExprValue(v any) *Expression {
	return &Expression{Op: "value", Literal: v}
}

// ExprEq compares left and right for equality.
func ExprEq(left, right *Expression) *Expression {
	return &Expression{Op: "eq", Left: left, Right: right}
}

// ExprIn reports whether val matches any expression in values.
func ExprIn(val *Expression, values ...*Expression) *Expression {
	return &Expression{Op: "in", Arg: val, Values: values}
}

// ExprGt reports whether left is numerically greater than right (supporting numeric strings).
func ExprGt(left, right *Expression) *Expression {
	return &Expression{Op: "gt", Left: left, Right: right}
}

// ExprLt reports whether left is numerically less than right (supporting numeric strings).
func ExprLt(left, right *Expression) *Expression {
	return &Expression{Op: "lt", Left: left, Right: right}
}

// ExprFilled reports whether val is non-empty (not nil, not blank string, not empty slice/map).
func ExprFilled(val *Expression) *Expression {
	return &Expression{Op: "filled", Arg: val}
}

// ExprNot negates the truthiness of val.
func ExprNot(val *Expression) *Expression {
	return &Expression{Op: "not", Arg: val}
}

// ExprAll reports whether every condition evaluates truthy.
func ExprAll(conditions ...*Expression) *Expression {
	return &Expression{Op: "all", Conditions: conditions}
}

// ExprAny reports whether any condition evaluates truthy.
func ExprAny(conditions ...*Expression) *Expression {
	return &Expression{Op: "any", Conditions: conditions}
}

// ExprIf evaluates thenExpr when cond is truthy, otherwise otherwiseExpr.
func ExprIf(cond, thenExpr, otherwiseExpr *Expression) *Expression {
	return &Expression{Op: "if", Condition: cond, Then: thenExpr, Otherwise: otherwiseExpr}
}

// ExprSwitch matches val against cases in order and falls back to otherwise.
func ExprSwitch(val *Expression, cases []ExprCase, otherwise *Expression) *Expression {
	return &Expression{Op: "switch", Arg: val, Cases: cases, Otherwise: otherwise}
}

// Case constructs a single switch branch for ExprSwitch.
func Case(match, then *Expression) ExprCase {
	return ExprCase{Match: match, Then: then}
}

func (e Expression) MarshalJSON() ([]byte, error) {
	switch e.Op {
	case "state":
		return json.Marshal(struct {
			Op   string `json:"op"`
			Path string `json:"path"`
		}{Op: "state", Path: e.Path})
	case "value":
		return json.Marshal(struct {
			Op    string `json:"op"`
			Value any    `json:"value"`
		}{Op: "value", Value: e.Literal})
	case "eq", "gt", "lt":
		return json.Marshal(struct {
			Op    string      `json:"op"`
			Left  *Expression `json:"left"`
			Right *Expression `json:"right"`
		}{Op: e.Op, Left: e.Left, Right: e.Right})
	case "in":
		vals := e.Values
		if vals == nil {
			vals = []*Expression{}
		}
		return json.Marshal(struct {
			Op     string        `json:"op"`
			Value  *Expression   `json:"value"`
			Values []*Expression `json:"values"`
		}{Op: "in", Value: e.Arg, Values: vals})
	case "filled", "not":
		return json.Marshal(struct {
			Op    string      `json:"op"`
			Value *Expression `json:"value"`
		}{Op: e.Op, Value: e.Arg})
	case "all", "any":
		conds := e.Conditions
		if conds == nil {
			conds = []*Expression{}
		}
		return json.Marshal(struct {
			Op         string        `json:"op"`
			Conditions []*Expression `json:"conditions"`
		}{Op: e.Op, Conditions: conds})
	case "if":
		return json.Marshal(struct {
			Op        string      `json:"op"`
			Condition *Expression `json:"condition"`
			Then      *Expression `json:"then"`
			Otherwise *Expression `json:"otherwise,omitempty"`
		}{Op: "if", Condition: e.Condition, Then: e.Then, Otherwise: e.Otherwise})
	case "switch":
		cases := e.Cases
		if cases == nil {
			cases = []ExprCase{}
		}
		return json.Marshal(struct {
			Op        string      `json:"op"`
			Value     *Expression `json:"value"`
			Cases     []ExprCase  `json:"cases"`
			Otherwise *Expression `json:"otherwise,omitempty"`
		}{Op: "switch", Value: e.Arg, Cases: cases, Otherwise: e.Otherwise})
	default:
		return nil, fmt.Errorf("asaka: unknown expression op %q", e.Op)
	}
}

func (e *Expression) UnmarshalJSON(data []byte) error {
	var raw struct {
		Op         string          `json:"op"`
		Path       string          `json:"path"`
		Value      json.RawMessage `json:"value"`
		Left       *Expression     `json:"left"`
		Right      *Expression     `json:"right"`
		Values     []*Expression   `json:"values"`
		Conditions []*Expression   `json:"conditions"`
		Condition  *Expression     `json:"condition"`
		Then       *Expression     `json:"then"`
		Otherwise  *Expression     `json:"otherwise"`
		Cases      []ExprCase      `json:"cases"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = Expression{Op: raw.Op}
	switch raw.Op {
	case "state":
		e.Path = raw.Path
	case "value":
		if len(raw.Value) > 0 {
			var v any
			if err := json.Unmarshal(raw.Value, &v); err != nil {
				return err
			}
			e.Literal = v
		}
	case "eq", "gt", "lt":
		e.Left = raw.Left
		e.Right = raw.Right
	case "in":
		if len(raw.Value) > 0 {
			var arg Expression
			if err := json.Unmarshal(raw.Value, &arg); err != nil {
				return err
			}
			e.Arg = &arg
		}
		e.Values = raw.Values
	case "filled", "not":
		if len(raw.Value) > 0 {
			var arg Expression
			if err := json.Unmarshal(raw.Value, &arg); err != nil {
				return err
			}
			e.Arg = &arg
		}
	case "all", "any":
		e.Conditions = raw.Conditions
	case "if":
		e.Condition = raw.Condition
		e.Then = raw.Then
		e.Otherwise = raw.Otherwise
	case "switch":
		if len(raw.Value) > 0 {
			var arg Expression
			if err := json.Unmarshal(raw.Value, &arg); err != nil {
				return err
			}
			e.Arg = &arg
		}
		e.Cases = raw.Cases
		e.Otherwise = raw.Otherwise
	default:
		return fmt.Errorf("asaka: unknown expression op %q", raw.Op)
	}
	return nil
}

// Eval evaluates the Expression against state and returns the resulting value.
func (e *Expression) Eval(state map[string]any) any {
	if e == nil {
		return nil
	}
	switch e.Op {
	case "state":
		return lookupStatePath(state, e.Path)
	case "value":
		return e.Literal
	case "eq":
		return exprEqual(e.Left.Eval(state), e.Right.Eval(state))
	case "in":
		needle := e.Arg.Eval(state)
		for _, candidate := range e.Values {
			v := candidate.Eval(state)
			if exprEqual(needle, v) {
				return true
			}
			// If a single array literal or state slice was passed, check membership within it.
			if len(e.Values) == 1 {
				if list, ok := asSlice(v); ok {
					for _, item := range list {
						if exprEqual(needle, item) {
							return true
						}
					}
				}
			}
		}
		return false
	case "gt":
		a, okA := exprToFloat(e.Left.Eval(state))
		b, okB := exprToFloat(e.Right.Eval(state))
		return okA && okB && a > b
	case "lt":
		a, okA := exprToFloat(e.Left.Eval(state))
		b, okB := exprToFloat(e.Right.Eval(state))
		return okA && okB && a < b
	case "filled":
		return exprFilled(e.Arg.Eval(state))
	case "not":
		return !exprTruthy(e.Arg.Eval(state))
	case "all":
		for _, c := range e.Conditions {
			if !exprTruthy(c.Eval(state)) {
				return false
			}
		}
		return true
	case "any":
		for _, c := range e.Conditions {
			if exprTruthy(c.Eval(state)) {
				return true
			}
		}
		return false
	case "if":
		if exprTruthy(e.Condition.Eval(state)) {
			return e.Then.Eval(state)
		}
		return e.Otherwise.Eval(state)
	case "switch":
		subject := e.Arg.Eval(state)
		for _, c := range e.Cases {
			if exprEqual(subject, c.Match.Eval(state)) {
				return c.Then.Eval(state)
			}
		}
		return e.Otherwise.Eval(state)
	default:
		return nil
	}
}

// EvalBool evaluates the Expression and coerces the result using exprTruthy.
func (e *Expression) EvalBool(state map[string]any) bool {
	return exprTruthy(e.Eval(state))
}

// EvalString evaluates the Expression and returns a string representation (empty for nil).
func (e *Expression) EvalString(state map[string]any) string {
	v := e.Eval(state)
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// Dependencies returns the sorted, deduplicated top-level field names referenced by state nodes.
func (e *Expression) Dependencies() []string {
	if e == nil {
		return nil
	}
	seen := map[string]bool{}
	var walk func(*Expression)
	walk = func(node *Expression) {
		if node == nil {
			return
		}
		if node.Op == "state" && node.Path != "" {
			root := node.Path
			if idx := strings.IndexByte(root, '.'); idx >= 0 {
				root = root[:idx]
			}
			if root != "" {
				seen[root] = true
			}
		}
		walk(node.Left)
		walk(node.Right)
		walk(node.Arg)
		walk(node.Condition)
		walk(node.Then)
		walk(node.Otherwise)
		for _, v := range node.Values {
			walk(v)
		}
		for _, c := range node.Conditions {
			walk(c)
		}
		for _, cs := range node.Cases {
			walk(cs.Match)
			walk(cs.Then)
		}
	}
	walk(e)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func lookupStatePath(state map[string]any, path string) any {
	if state == nil || path == "" {
		return nil
	}
	if v, ok := state[path]; ok {
		return v
	}
	parts := strings.Split(path, ".")
	var cur any = state
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok || m == nil {
			return nil
		}
		cur, ok = m[part]
		if !ok {
			return nil
		}
	}
	return cur
}

func exprToFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case nil, bool:
		return 0, false
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		f := float64(x)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func exprFilled(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case bool:
		return true
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return rv.Len() > 0
		case reflect.Pointer:
			if rv.IsNil() {
				return false
			}
			return exprFilled(rv.Elem().Interface())
		}
		return true
	}
}

func exprTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.TrimSpace(x)
		return s != "" && s != "false" && s != "0"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		f, ok := exprToFloat(x)
		return ok && f != 0
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return rv.Len() > 0
		case reflect.Pointer:
			if rv.IsNil() {
				return false
			}
			return exprTruthy(rv.Elem().Interface())
		}
		return true
	}
}

func isNumberLike(v any) bool {
	switch v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return true
	default:
		return false
	}
}

func exprEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if ab, okA := a.(bool); okA {
		if bb, okB := b.(bool); okB {
			return ab == bb
		}
		return false
	}
	if _, okB := b.(bool); okB {
		return false
	}
	if isNumberLike(a) || isNumberLike(b) {
		fa, okA := exprToFloat(a)
		fb, okB := exprToFloat(b)
		if okA && okB {
			return fa == fb
		}
	}
	if sa, okA := a.(string); okA {
		if sb, okB := b.(string); okB {
			return sa == sb
		}
		return false
	}
	if la, okA := asSlice(a); okA {
		lb, okB := asSlice(b)
		if !okB || len(la) != len(lb) {
			return false
		}
		for i := range la {
			if !exprEqual(la[i], lb[i]) {
				return false
			}
		}
		return true
	}
	if ma, okA := a.(map[string]any); okA {
		mb, okB := b.(map[string]any)
		if !okB || len(ma) != len(mb) {
			return false
		}
		for k, va := range ma {
			vb, ok := mb[k]
			if !ok || !exprEqual(va, vb) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func asSlice(v any) ([]any, bool) {
	if v == nil {
		return nil, false
	}
	if s, ok := v.([]any); ok {
		return s, true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

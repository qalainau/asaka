package asaka

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// Condition controls client-side reactive visibility, required, or disabled state of a schema node.
type Condition struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"` // "==", "!=", "in", "not_in", ">", "<", ">=", "<=", "truthy", "falsy"
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
}

// SchemaNode is a unified recursive layout and field node for server-driven forms.
type SchemaNode struct {
	Kind           string       `json:"kind"` // "section", "tabs", "tab", "grid", "wizard", "step", "fieldset", "split", "callout", "placeholder", "field"
	Label          string       `json:"label,omitempty"`
	Description    string       `json:"description,omitempty"`
	Icon           string       `json:"icon,omitempty"`
	Tone           string       `json:"tone,omitempty"` // info, success, warning, danger (for callout)
	Content        string       `json:"content,omitempty"`
	Columns        int          `json:"columns,omitempty"`
	Collapsible    bool         `json:"collapsible,omitempty"`
	Collapsed      bool         `json:"collapsed,omitempty"`
	Aside          bool         `json:"aside,omitempty"`
	Field          *Field       `json:"field,omitempty"`
	Children       []SchemaNode `json:"children,omitempty"`
	Visibility     *Condition   `json:"visible_when,omitempty"`
	RequiredCond   *Condition   `json:"required_when,omitempty"`
	DisabledCond   *Condition   `json:"disabled_when,omitempty"`
	HiddenWhenExpr *Expression  `json:"hidden_when,omitempty"`
	RequiredExpr   *Expression  `json:"required_expr,omitempty"`
	DisabledExpr   *Expression  `json:"disabled_expr,omitempty"`
	LabelExpr      *Expression  `json:"label_expr,omitempty"`
	// Key names a Section whose save button saves it alone (WithSaveButton).
	Key        string `json:"key,omitempty"`
	SaveButton bool   `json:"save_button,omitempty"`
}

// Schema wraps top-level SchemaNodes into a slice for Resource.FormSchema.
func Schema(nodes ...SchemaNode) []SchemaNode {
	return nodes
}

// Section creates a titled layout container with optional description and columns.
func Section(label string, children ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "section",
		Label:    label,
		Children: children,
	}
}

// Tabs creates a tabbed container whose children are Tab nodes.
func Tabs(tabs ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "tabs",
		Children: tabs,
	}
}

// Tab creates a single tab panel inside a Tabs container.
func Tab(label string, children ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "tab",
		Label:    label,
		Children: children,
	}
}

// Grid creates a responsive multi-column layout container.
func Grid(cols int, children ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "grid",
		Columns:  cols,
		Children: children,
	}
}

// Wizard creates a multi-step wizard container whose children are WizardStep nodes.
func Wizard(steps ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "wizard",
		Children: steps,
	}
}

// WizardStep creates a single step inside a Wizard container.
func WizardStep(label string, children ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "step",
		Label:    label,
		Children: children,
	}
}

// Fieldset creates a bordered fieldset group with a legend label.
func Fieldset(label string, children ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "fieldset",
		Label:    label,
		Children: children,
	}
}

// Split creates a 2-column Filament-style main + sidebar split layout.
func Split(children ...SchemaNode) SchemaNode {
	return SchemaNode{
		Kind:     "split",
		Children: children,
	}
}

// Callout renders a styled informational banner inside a form or page.
func Callout(label, content, tone string) SchemaNode {
	if tone == "" {
		tone = "info"
	}
	return SchemaNode{
		Kind:    "callout",
		Label:   label,
		Content: content,
		Tone:    tone,
	}
}

// PlaceholderNode renders a read-only label/content block inside a form.
func PlaceholderNode(label, content string) SchemaNode {
	return SchemaNode{
		Kind:    "placeholder",
		Label:   label,
		Content: content,
	}
}

// FieldNode wraps a Field as a leaf SchemaNode.
func FieldNode(f Field) SchemaNode {
	fc := f
	node := SchemaNode{
		Kind:           "field",
		Field:          &fc,
		HiddenWhenExpr: fc.HiddenWhenExpr,
		RequiredExpr:   fc.RequiredExpr,
		DisabledExpr:   fc.DisabledExpr,
		LabelExpr:      fc.LabelExpr,
	}
	return node
}

// Node converts a Field into a leaf SchemaNode for fluent composition.
func (f Field) Node() SchemaNode {
	return FieldNode(f)
}

// WithDescription sets an optional subtitle/description on a SchemaNode (e.g. Section).
func (n SchemaNode) WithDescription(desc string) SchemaNode {
	n.Description = desc
	return n
}

// WithColumns sets the responsive column count on a SchemaNode (e.g. Section or Grid).
func (n SchemaNode) WithColumns(cols int) SchemaNode {
	n.Columns = cols
	return n
}

func (n SchemaNode) WithIcon(icon string) SchemaNode {
	n.Icon = icon
	return n
}

func (n SchemaNode) MakeCollapsible() SchemaNode {
	n.Collapsible = true
	return n
}

func (n SchemaNode) MakeCollapsed() SchemaNode {
	n.Collapsible = true
	n.Collapsed = true
	return n
}

func (n SchemaNode) MakeAside() SchemaNode {
	n.Aside = true
	return n
}

// VisibleWhen attaches a reactive client-side visibility condition to any SchemaNode.
func (n SchemaNode) VisibleWhen(field, op, val string) SchemaNode {
	n.Visibility = &Condition{
		Field: field,
		Op:    op,
		Value: val,
	}
	return n
}

// VisibleWhenIn shows the node when field's value is in values.
func (n SchemaNode) VisibleWhenIn(field string, values ...string) SchemaNode {
	n.Visibility = &Condition{
		Field:  field,
		Op:     "in",
		Values: values,
	}
	return n
}

// RequiredWhen makes the field required when the condition matches.
func (n SchemaNode) RequiredWhen(field, op, val string) SchemaNode {
	n.RequiredCond = &Condition{
		Field: field,
		Op:    op,
		Value: val,
	}
	return n
}

// DisabledWhen disables the field when the condition matches.
func (n SchemaNode) DisabledWhen(field, op, val string) SchemaNode {
	n.DisabledCond = &Condition{
		Field: field,
		Op:    op,
		Value: val,
	}
	return n
}

// HiddenWhen hides the node when expr evaluates truthy (evaluated on both server and browser).
func (n SchemaNode) HiddenWhen(expr *Expression) SchemaNode {
	n.HiddenWhenExpr = expr
	return n
}

// RequiredWhenExpr makes the field required when expr evaluates truthy (evaluated on both server and browser).
func (n SchemaNode) RequiredWhenExpr(expr *Expression) SchemaNode {
	n.RequiredExpr = expr
	return n
}

// DisabledWhenExpr disables the field when expr evaluates truthy (evaluated on both server and browser).
func (n SchemaNode) DisabledWhenExpr(expr *Expression) SchemaNode {
	n.DisabledExpr = expr
	return n
}

// LabelWhenExpr computes a dynamic label from expr (evaluated on both server and browser).
func (n SchemaNode) LabelWhenExpr(expr *Expression) SchemaNode {
	n.LabelExpr = expr
	return n
}

// EffectiveFields returns all Field definitions in tree order when FormSchema is set,
// or falls back to the legacy flat Fields slice.
func (res *Resource) EffectiveFields() []Field {
	if res == nil {
		return nil
	}
	if len(res.FormSchema) > 0 {
		var out []Field
		collectSchemaFields(res.FormSchema, &out)
		return out
	}
	return res.Fields
}

func collectSchemaFields(nodes []SchemaNode, out *[]Field) {
	for _, n := range nodes {
		if n.Kind == "field" && n.Field != nil {
			*out = append(*out, *n.Field)
		}
		if len(n.Children) > 0 {
			collectSchemaFields(n.Children, out)
		}
	}
}

// WithSaveButton gives a Section a button that saves its fields alone, on the
// edit page (the create page ignores it). The key of the Section is its label
// as a slug unless WithKey sets one; two Sections of a form may not share a key.
func (n SchemaNode) WithSaveButton() SchemaNode {
	n.SaveButton = true
	return n
}

// WithKey sets the key that names a Section in a save of that Section alone.
func (n SchemaNode) WithKey(key string) SchemaNode {
	n.Key = key
	return n
}

// Matches evaluates the same declarative conditions as SchemaRenderer.
func (c *Condition) Matches(state map[string]any) bool {
	if c == nil {
		return true
	}
	raw, exists := state[c.Field]
	actual := ""
	if raw != nil {
		actual = fmt.Sprint(raw)
	}
	switch c.Op {
	case "==":
		return actual == c.Value
	case "!=":
		return actual != c.Value
	case "in", "not_in":
		found := false
		for _, v := range c.Values {
			if actual == v {
				found = true
			}
		}
		return found == (c.Op == "in")
	case "truthy", "falsy":
		truth := raw != nil
		if truth {
			switch v := raw.(type) {
			case string:
				truth = v != "" && v != "false" && v != "0"
			case bool:
				truth = v
			default:
				k := reflect.ValueOf(raw).Kind()
				if k >= reflect.Int && k <= reflect.Float64 {
					n, err := strconv.ParseFloat(actual, 64)
					truth = err == nil && n != 0 && !math.IsNaN(n)
				}
			}
		}
		return truth == (c.Op == "truthy")
	case ">", "<", ">=", "<=":
		number := func(v string) float64 {
			if strings.TrimSpace(v) == "" {
				return 0
			}
			n, e := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if e != nil {
				return math.NaN()
			}
			return n
		}
		a, b := number(actual), number(c.Value)
		if boolean, ok := raw.(bool); ok {
			a = 0
			if boolean {
				a = 1
			}
		}
		if !exists {
			a = math.NaN()
		}
		switch c.Op {
		case ">":
			return a > b
		case "<":
			return a < b
		case ">=":
			return a >= b
		default:
			return a <= b
		}
	default:
		return true
	}
}

// schemaValidationFields applies reactive visibility, disabled, and required rules without changing the schema.
func schemaValidationFields(nodes []SchemaNode, state map[string]any) []Field {
	var out []Field
	var walk func([]SchemaNode, bool, bool)
	walk = func(nodes []SchemaNode, visible bool, disabled bool) {
		for _, n := range nodes {
			shown := visible && n.Visibility.Matches(state) && (n.HiddenWhenExpr == nil || !n.HiddenWhenExpr.EvalBool(state))
			dis := disabled || (n.DisabledCond != nil && n.DisabledCond.Matches(state)) || (n.DisabledExpr != nil && n.DisabledExpr.EvalBool(state))
			if n.Field != nil && n.Kind == "field" {
				f := *n.Field
				fieldShown := shown && (f.HiddenWhenExpr == nil || !f.HiddenWhenExpr.EvalBool(state))
				fieldDis := dis || f.Disabled || (f.DisabledExpr != nil && f.DisabledExpr.EvalBool(state))
				reqExpr := (n.RequiredExpr != nil && n.RequiredExpr.EvalBool(state)) || (f.RequiredExpr != nil && f.RequiredExpr.EvalBool(state))
				f.Required = fieldShown && !fieldDis && (f.Required || (n.RequiredCond != nil && n.RequiredCond.Matches(state)) || reqExpr)
				if !fieldShown || fieldDis {
					f.Disabled = true
				}
				out = append(out, f)
			}
			walk(n.Children, shown, dis)
		}
	}
	walk(nodes, true, false)
	return out
}

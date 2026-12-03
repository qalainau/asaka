package asaka

// Condition controls client-side reactive visibility of a schema node.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"` // "==", "!="
	Value string `json:"value"`
}

// SchemaNode is a unified recursive layout and field node for server-driven forms.
type SchemaNode struct {
	Kind        string       `json:"kind"` // "section", "tabs", "tab", "grid", "field"
	Label       string       `json:"label,omitempty"`
	Description string       `json:"description,omitempty"`
	Columns     int          `json:"columns,omitempty"`
	Field       *Field       `json:"field,omitempty"`
	Children    []SchemaNode `json:"children,omitempty"`
	Visibility  *Condition   `json:"visible_when,omitempty"`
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

// FieldNode wraps a Field as a leaf SchemaNode.
func FieldNode(f Field) SchemaNode {
	fc := f
	return SchemaNode{
		Kind:  "field",
		Field: &fc,
	}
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

// VisibleWhen attaches a reactive client-side visibility condition to any SchemaNode.
func (n SchemaNode) VisibleWhen(field, op, val string) SchemaNode {
	n.Visibility = &Condition{
		Field: field,
		Op:    op,
		Value: val,
	}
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

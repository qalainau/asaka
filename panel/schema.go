package panel

import "context"

// Option represents a label/value pair for selects, filters, and badges.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
}

// Column defines a table column in Filament-like fluent style.
type Column struct {
	Name             string            `json:"name"`
	Label            string            `json:"label"`
	Type             string            `json:"type"` // text, badge, money, date, belongs_to
	Sortable         bool              `json:"sortable"`
	Searchable       bool              `json:"searchable"`
	Editable         bool              `json:"editable,omitempty"`
	Align            string            `json:"align,omitempty"`
	Colors           map[string]string `json:"colors,omitempty"`
	Labels           map[string]string `json:"labels,omitempty"`
	RelationTable    string            `json:"relation_table,omitempty"`
	RelationLabelCol string            `json:"relation_label_col,omitempty"`
}

func TextColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "text"}
}

func BadgeColumn(name, label string, options []Option) Column {
	colors := make(map[string]string, len(options))
	labels := make(map[string]string, len(options))
	for _, o := range options {
		if o.Color != "" {
			colors[o.Value] = o.Color
		}
		labels[o.Value] = o.Label
	}
	return Column{Name: name, Label: label, Type: "badge", Colors: colors, Labels: labels}
}

func MoneyColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "money", Align: "right"}
}

func DateColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "date"}
}

func BelongsToColumn(name, label, relTable, relLabelCol string) Column {
	return Column{
		Name:             name,
		Label:            label,
		Type:             "belongs_to",
		RelationTable:    relTable,
		RelationLabelCol: relLabelCol,
	}
}

func (c Column) MakeSortable() Column {
	c.Sortable = true
	return c
}

func (c Column) MakeSearchable() Column {
	c.Searchable = true
	return c
}

func (c Column) MakeEditable() Column {
	c.Editable = true
	return c
}

// Filter defines a dropdown/pill filter above the table.
type Filter struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Options []Option `json:"options"`
}

func SelectFilter(name, label string, options []Option) Filter {
	return Filter{Name: name, Label: label, Options: options}
}

// Field defines a form input for create/edit modals.
type Field struct {
	Name             string   `json:"name"`
	Label            string   `json:"label"`
	Type             string   `json:"type"` // text, email, number, select, date, textarea, belongs_to
	Required         bool     `json:"required"`
	Placeholder      string   `json:"placeholder,omitempty"`
	Default          any      `json:"default,omitempty"`
	Options          []Option `json:"options,omitempty"`
	SpanFull         bool     `json:"span_full,omitempty"`
	Section          string   `json:"section,omitempty"`
	RelationTable    string   `json:"relation_table,omitempty"`
	RelationLabelCol string   `json:"relation_label_col,omitempty"`
}

func TextInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "text"}
}

func EmailInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "email"}
}

func NumberInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "number"}
}

func DateInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "date"}
}

func TextareaInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "textarea", SpanFull: true}
}

func SelectInput(name, label string, options []Option) Field {
	var def any
	if len(options) > 0 {
		def = options[0].Value
	}
	return Field{Name: name, Label: label, Type: "select", Options: options, Default: def}
}

func BelongsToSelect(name, label, relTable, relLabelCol string) Field {
	return Field{
		Name:             name,
		Label:            label,
		Type:             "belongs_to",
		RelationTable:    relTable,
		RelationLabelCol: relLabelCol,
	}
}

func (f Field) MakeRequired() Field {
	f.Required = true
	return f
}

func (f Field) WithPlaceholder(p string) Field {
	f.Placeholder = p
	return f
}

func (f Field) WithDefault(v any) Field {
	f.Default = v
	return f
}

func (f Field) InSection(name string) Field {
	f.Section = name
	return f
}

// RelationTab defines a related records tab inside the Edit modal.
type RelationTab struct {
	Slug       string   `json:"slug"`
	Label      string   `json:"label"`
	Table      string   `json:"-"`
	ForeignKey string   `json:"-"`
	Columns    []Column `json:"columns"`
}

// StatCard renders an overview metric above the resource table.
type StatCard struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Tone        string `json:"tone,omitempty"` // default, emerald, amber, sky, rose
}

// NavItem represents a sidebar navigation entry.
type NavItem struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
	Group string `json:"group"`
	Count int64  `json:"count"`
}

// Resource declares a full CRUD admin screen from a single Go struct.
type Resource struct {
	Slug          string
	Table         string
	Label         string
	SingularLabel string
	Icon          string // lucide icon key: shopping-cart, building, package, users
	Group         string
	DefaultSort   string
	DefaultDir    string // asc or desc
	PerPage       int
	Columns       []Column
	Filters       []Filter
	Fields        []Field
	Relations     []RelationTab
	Stats         func(ctx context.Context) ([]StatCard, error)
}

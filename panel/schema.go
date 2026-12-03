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
	Name       string            `json:"name"`
	Label      string            `json:"label"`
	Type       string            `json:"type"` // text, badge, money, date
	Sortable   bool              `json:"sortable"`
	Searchable bool              `json:"searchable"`
	Align      string            `json:"align,omitempty"`
	Colors     map[string]string `json:"colors,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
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

func (c Column) MakeSortable() Column {
	c.Sortable = true
	return c
}

func (c Column) MakeSearchable() Column {
	c.Searchable = true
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
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // text, email, number, select, date, textarea
	Required    bool     `json:"required"`
	Placeholder string   `json:"placeholder,omitempty"`
	Default     any      `json:"default,omitempty"`
	Options     []Option `json:"options,omitempty"`
	SpanFull    bool     `json:"span_full,omitempty"`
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
	Stats         func(ctx context.Context) ([]StatCard, error)
}

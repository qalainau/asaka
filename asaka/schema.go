package asaka

import (
	"context"

	"go.laravel.com/web"
)

// Option represents a label/value pair for selects, filters, and badges.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
}

// Policy controls per-resource CRUD authorization.
// Any nil callback defaults to allowed (true).
type Policy struct {
	CanView   func(*web.Request) bool
	CanCreate func(*web.Request) bool
	CanUpdate func(*web.Request) bool
	CanDelete func(*web.Request) bool
}

func (p Policy) AllowsView(r *web.Request) bool {
	if p.CanView == nil {
		return true
	}
	return p.CanView(r)
}

func (p Policy) AllowsCreate(r *web.Request) bool {
	if p.CanCreate == nil {
		return true
	}
	return p.CanCreate(r)
}

func (p Policy) AllowsUpdate(r *web.Request) bool {
	if p.CanUpdate == nil {
		return true
	}
	return p.CanUpdate(r)
}

func (p Policy) AllowsDelete(r *web.Request) bool {
	if p.CanDelete == nil {
		return true
	}
	return p.CanDelete(r)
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
	Summarize        string            `json:"summarize,omitempty"` // sum, avg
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

func (c Column) SummarizeSum() Column {
	c.Summarize = "sum"
	return c
}

func (c Column) SummarizeAvg() Column {
	c.Summarize = "avg"
	return c
}

// Action defines a custom row or bulk action button.
type Action struct {
	Name           string                                               `json:"name"`
	Label          string                                               `json:"label"`
	Tone           string                                               `json:"tone,omitempty"` // default, emerald, sky, amber, rose
	ConfirmMessage string                                               `json:"confirm_message,omitempty"`
	Run            func(ctx context.Context, ids []int64) (string, error) `json:"-"`
}

// Filter defines a dropdown, date range, or number range filter above the table.
type Filter struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Type    string   `json:"type,omitempty"` // select (default), date_range, number_range
	Options []Option `json:"options,omitempty"`
}

func SelectFilter(name, label string, options []Option) Filter {
	return Filter{Name: name, Label: label, Type: "select", Options: options}
}

func DateRangeFilter(name, label string) Filter {
	return Filter{Name: name, Label: label, Type: "date_range"}
}

func NumberRangeFilter(name, label string) Filter {
	return Filter{Name: name, Label: label, Type: "number_range"}
}

// BuilderBlock defines a block type inside a Builder form field.
type BuilderBlock struct {
	Type   string  `json:"type"`
	Label  string  `json:"label"`
	Fields []Field `json:"fields"`
}

// Block creates a BuilderBlock definition for use with BuilderInput.
func Block(blockType, label string, fields ...Field) BuilderBlock {
	return BuilderBlock{
		Type:   blockType,
		Label:  label,
		Fields: fields,
	}
}

// Field defines a form input for create/edit drawers.
type Field struct {
	Name             string               `json:"name"`
	Label            string               `json:"label"`
	Type             string               `json:"type"` // text, email, number, password, select, belongs_to, textarea, repeater, date, datetime, time, checkbox, toggle, checkbox_list, radio, file_upload, rich_editor, markdown_editor, builder, tags, key_value, color, toggle_buttons, slider, code_editor, hidden, custom
	Required         bool                 `json:"required"`
	Unique           bool                 `json:"unique,omitempty"`
	Searchable       bool                 `json:"searchable,omitempty"`
	Multiple         bool                 `json:"multiple,omitempty"`
	Inline           bool                 `json:"inline,omitempty"`
	Columns          int                  `json:"columns,omitempty"`
	Min              *int64               `json:"min,omitempty"`
	Max              *int64               `json:"max,omitempty"`
	Step             *float64             `json:"step,omitempty"`
	Validator        func(val any) string `json:"-"`
	Placeholder      string               `json:"placeholder,omitempty"`
	Default          any                  `json:"default,omitempty"`
	Options          []Option             `json:"options,omitempty"`
	Suggestions      []string             `json:"suggestions,omitempty"`
	Accept           string               `json:"accept,omitempty"`
	MaxSizeKB        int                  `json:"max_size_kb,omitempty"`
	KeyLabel         string               `json:"key_label,omitempty"`
	ValueLabel       string               `json:"value_label,omitempty"`
	Language         string               `json:"language,omitempty"`
	CustomComponent  string               `json:"custom_component,omitempty"`
	SpanFull         bool                 `json:"span_full,omitempty"`
	Section          string               `json:"section,omitempty"`
	RelationTable    string               `json:"relation_table,omitempty"`
	RelationLabelCol string               `json:"relation_label_col,omitempty"`
	SubFields        []Field              `json:"sub_fields,omitempty"`
	Blocks           []BuilderBlock       `json:"blocks,omitempty"`
	AddLabel         string               `json:"add_label,omitempty"`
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

func PasswordInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "password"}
}

func DateInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "date"}
}

func DateTimeInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "datetime"}
}

func TimeInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "time"}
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

func CheckboxInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "checkbox", Default: false}
}

func ToggleInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "toggle", Default: false}
}

func CheckboxListInput(name, label string, options []Option) Field {
	return Field{Name: name, Label: label, Type: "checkbox_list", Options: options, Columns: 2, SpanFull: true}
}

func RadioInput(name, label string, options []Option) Field {
	var def any
	if len(options) > 0 {
		def = options[0].Value
	}
	return Field{Name: name, Label: label, Type: "radio", Options: options, Default: def}
}

func FileUploadInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "file_upload", SpanFull: true, MaxSizeKB: 5120}
}

func RichEditorInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "rich_editor", SpanFull: true}
}

func MarkdownEditorInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "markdown_editor", SpanFull: true}
}

func BuilderInput(name, label string, blocks ...BuilderBlock) Field {
	return Field{
		Name:     name,
		Label:    label,
		Type:     "builder",
		SpanFull: true,
		Blocks:   blocks,
		AddLabel: "Add block",
	}
}

func TagsInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "tags", SpanFull: true}
}

func KeyValueInput(name, label string) Field {
	return Field{
		Name:       name,
		Label:      label,
		Type:       "key_value",
		SpanFull:   true,
		KeyLabel:   "Key",
		ValueLabel: "Value",
	}
}

func ColorPickerInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "color", Default: "#06b6d4"}
}

func ToggleButtonsInput(name, label string, options []Option) Field {
	var def any
	if len(options) > 0 {
		def = options[0].Value
	}
	return Field{Name: name, Label: label, Type: "toggle_buttons", Options: options, Default: def}
}

func SliderInput(name, label string) Field {
	minV := int64(0)
	maxV := int64(100)
	stepV := float64(1)
	return Field{
		Name:    name,
		Label:   label,
		Type:    "slider",
		Min:     &minV,
		Max:     &maxV,
		Step:    &stepV,
		Default: int64(50),
	}
}

func CodeEditorInput(name, label string) Field {
	return Field{Name: name, Label: label, Type: "code_editor", SpanFull: true, Language: "json"}
}

func HiddenInput(name string) Field {
	return Field{Name: name, Label: name, Type: "hidden"}
}

func CustomField(name, label, componentName string) Field {
	return Field{
		Name:            name,
		Label:           label,
		Type:            "custom",
		CustomComponent: componentName,
	}
}

func Repeater(name, label string, subFields ...Field) Field {
	return Field{
		Name:      name,
		Label:     label,
		Type:      "repeater",
		SpanFull:  true,
		SubFields: subFields,
		AddLabel:  "Add item",
	}
}

func (f Field) MakeRequired() Field {
	f.Required = true
	return f
}

func (f Field) MakeUnique() Field {
	f.Unique = true
	return f
}

func (f Field) MakeSearchable() Field {
	f.Searchable = true
	return f
}

func (f Field) MakeMultiple() Field {
	f.Multiple = true
	if f.Type == "select" || f.Type == "toggle_buttons" {
		if _, isStr := f.Default.(string); isStr {
			f.Default = []string{}
		}
	}
	return f
}

func (f Field) MakeInline() Field {
	f.Inline = true
	return f
}

func (f Field) MakeSpanFull() Field {
	f.SpanFull = true
	return f
}

func (f Field) WithColumns(n int) Field {
	f.Columns = n
	return f
}

func (f Field) WithAddLabel(label string) Field {
	f.AddLabel = label
	return f
}

func (f Field) WithMin(n int64) Field {
	v := n
	f.Min = &v
	return f
}

func (f Field) WithMax(n int64) Field {
	v := n
	f.Max = &v
	return f
}

func (f Field) WithStep(s float64) Field {
	v := s
	f.Step = &v
	return f
}

func (f Field) WithAccept(accept string) Field {
	f.Accept = accept
	return f
}

func (f Field) WithMaxSizeKB(kb int) Field {
	f.MaxSizeKB = kb
	return f
}

func (f Field) WithSuggestions(items ...string) Field {
	f.Suggestions = items
	return f
}

func (f Field) WithKeyLabel(label string) Field {
	f.KeyLabel = label
	return f
}

func (f Field) WithValueLabel(label string) Field {
	f.ValueLabel = label
	return f
}

func (f Field) WithLanguage(lang string) Field {
	f.Language = lang
	return f
}

func (f Field) WithValidator(fn func(val any) string) Field {
	f.Validator = fn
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
	SkipTenant    bool
	Policy        Policy
	Columns       []Column
	Filters       []Filter
	Fields        []Field
	FormSchema    []SchemaNode
	RowActions    []Action
	BulkActions   []Action
	Relations     []RelationTab
	Stats         func(ctx context.Context) ([]StatCard, error)
}

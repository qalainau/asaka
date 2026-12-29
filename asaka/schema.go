package asaka

import (
	"context"
	"reflect"
	"strings"

	"go.laravel.com/web"
)

// Option represents a label/value pair for selects, filters, and badges.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Color string `json:"color,omitempty"`
	Group string `json:"group,omitempty"`
}

// Policy controls per-resource and per-record CRUD authorization.
// Any nil callback defaults to allowed (true).
type Policy struct {
	CanView         func(*web.Request) bool
	CanCreate       func(*web.Request) bool
	CanUpdate       func(*web.Request) bool
	CanDelete       func(*web.Request) bool
	CanViewRecord   func(*web.Request, map[string]any) bool
	CanUpdateRecord func(*web.Request, map[string]any) bool
	CanDeleteRecord func(*web.Request, map[string]any) bool

	// model is set by ModelPolicy.
	model *modelPolicyInfo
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

func (p Policy) AllowsViewRecord(r *web.Request, record map[string]any) bool {
	if !p.AllowsView(r) {
		return false
	}
	if p.CanViewRecord == nil {
		return true
	}
	return p.CanViewRecord(r, record)
}

func (p Policy) AllowsUpdateRecord(r *web.Request, record map[string]any) bool {
	if !p.AllowsUpdate(r) {
		return false
	}
	if p.CanUpdateRecord == nil {
		return true
	}
	return p.CanUpdateRecord(r, record)
}

func (p Policy) AllowsDeleteRecord(r *web.Request, record map[string]any) bool {
	if !p.AllowsDelete(r) {
		return false
	}
	if p.CanDeleteRecord == nil {
		return true
	}
	return p.CanDeleteRecord(r, record)
}

// ResourceHooks defines Filament-style lifecycle callbacks around CRUD operations.
type ResourceHooks struct {
	BeforeFill   func(ctx context.Context, record map[string]any) map[string]any
	BeforeCreate func(ctx context.Context, data map[string]any) (map[string]any, error)
	AfterCreate  func(ctx context.Context, id int64, data map[string]any) error
	BeforeUpdate func(ctx context.Context, id int64, data map[string]any) (map[string]any, error)
	AfterUpdate  func(ctx context.Context, id int64, data map[string]any) error
	BeforeDelete func(ctx context.Context, id int64) error
	AfterDelete  func(ctx context.Context, id int64) error
}

// Column defines a table column in Filament-like fluent style.
type Column struct {
	Name                   string            `json:"name"`
	Label                  string            `json:"label"`
	Type                   string            `json:"type"` // text, badge, money, date, belongs_to, icon, boolean, image, color, toggle, checkbox, select, text_input
	Sortable               bool              `json:"sortable"`
	Searchable             bool              `json:"searchable"`
	Editable               bool              `json:"editable,omitempty"`
	Copyable               bool              `json:"copyable,omitempty"`
	Toggleable             bool              `json:"toggleable,omitempty"`
	ToggledHiddenByDefault bool              `json:"toggled_hidden_by_default,omitempty"`
	Align                  string            `json:"align,omitempty"`
	Summarize              string            `json:"summarize,omitempty"` // sum, avg, count, range
	Colors                 map[string]string `json:"colors,omitempty"`
	Labels                 map[string]string `json:"labels,omitempty"`
	Options                []Option          `json:"options,omitempty"`
	RelationTable          string            `json:"relation_table,omitempty"`
	RelationLabelCol       string            `json:"relation_label_col,omitempty"`
	DescriptionCol         string            `json:"description_col,omitempty"`
	Prefix                 string            `json:"prefix,omitempty"`
	Suffix                 string            `json:"suffix,omitempty"`
	// Currency is the ISO 4217 code a money column shows its values in ("JPY",
	// "EUR"); the screen writes the number in the language's own format. Empty
	// means USD.
	Currency        string `json:"currency,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	Wrap            bool   `json:"wrap,omitempty"`
	Tooltip         string `json:"tooltip,omitempty"`
	Placeholder     string `json:"placeholder,omitempty"`
	URLCol          string `json:"url_col,omitempty"`
	Circular        bool   `json:"circular,omitempty"`
	Translatable    bool   `json:"translatable,omitempty"`
	SharedTagsPool  string `json:"shared_tags_pool,omitempty"`
	MediaCollection string `json:"media_collection,omitempty"`
	// VisibleIf is set by VisibleFor.
	VisibleIf func(*web.Request) bool `json:"-"`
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

func IconColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "icon", Align: "center"}
}

func BooleanColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "boolean", Align: "center"}
}

func ImageColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "image"}
}

func ColorColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "color", Copyable: true}
}

func ToggleColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "toggle", Editable: true, Align: "center"}
}

func CheckboxColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "checkbox", Editable: true, Align: "center"}
}

func SelectColumn(name, label string, options []Option) Column {
	return Column{Name: name, Label: label, Type: "select", Options: options, Editable: true}
}

func TextInputColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "text_input", Editable: true}
}

// MediaColumn displays thumbnails from an asaka_media collection.
func MediaColumn(name, label string) Column {
	return Column{Name: name, Label: label, Type: "media", MediaCollection: name}
}

// SharedTagsColumn displays shared tags from an asaka_tags pool.
func SharedTagsColumn(name, label string, pool ...string) Column {
	p := name
	if len(pool) > 0 && strings.TrimSpace(pool[0]) != "" {
		p = strings.TrimSpace(pool[0])
	}
	return Column{Name: name, Label: label, Type: "shared_tags", SharedTagsPool: p}
}

// VisibleFor shows the column only to a request for which allow returns true.
// For any other request the column is absent from every answer of the panel: the
// list (its definition, values and summary), the CSV and PDF exports, Cmd+K,
// the label of a bulk result and the 409 of a stale save. A search, a sort, a
// filter or a group on it is ignored, as if the column did not exist. The name
// hides the field of the same name too. Use Allows to ask an auth.Ability.
func (c Column) VisibleFor(allow func(*web.Request) bool) Column {
	c.VisibleIf = allow
	return c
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

func (c Column) MakeCopyable() Column {
	c.Copyable = true
	return c
}

func (c Column) MakeToggleable(hiddenByDefault ...bool) Column {
	c.Toggleable = true
	if len(hiddenByDefault) > 0 && hiddenByDefault[0] {
		c.ToggledHiddenByDefault = true
	}
	return c
}

func (c Column) WithDescriptionCol(col string) Column {
	c.DescriptionCol = col
	return c
}

// WithCurrency sets the ISO 4217 currency of a money column ("JPY", "EUR").
// The default is "USD".
func (c Column) WithCurrency(code string) Column {
	c.Currency = strings.ToUpper(strings.TrimSpace(code))
	return c
}

func (c Column) WithPrefix(p string) Column {
	c.Prefix = p
	return c
}

func (c Column) WithSuffix(s string) Column {
	c.Suffix = s
	return c
}

func (c Column) WithLimit(n int) Column {
	c.Limit = n
	return c
}

func (c Column) MakeWrap() Column {
	c.Wrap = true
	return c
}

func (c Column) WithTooltip(t string) Column {
	c.Tooltip = t
	return c
}

func (c Column) WithPlaceholder(p string) Column {
	c.Placeholder = p
	return c
}

func (c Column) WithURLCol(col string) Column {
	c.URLCol = col
	return c
}

func (c Column) MakeCircular() Column {
	c.Circular = true
	return c
}

// MakeTranslatable displays the value in the active content locale (falling back
// to the default content locale).
func (c Column) MakeTranslatable() Column {
	c.Translatable = true
	return c
}

// MakeSharedTags backs the column with the named shared tag pool (defaults to
// the column name when omitted).
func (c Column) MakeSharedTags(pool ...string) Column {
	p := c.Name
	if len(pool) > 0 && strings.TrimSpace(pool[0]) != "" {
		p = strings.TrimSpace(pool[0])
	}
	c.Type = "shared_tags"
	c.SharedTagsPool = p
	return c
}

// WithCollection overrides the media collection name on a MediaColumn.
func (c Column) WithCollection(collection string) Column {
	if strings.TrimSpace(collection) != "" {
		c.MediaCollection = strings.TrimSpace(collection)
	}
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

func (c Column) SummarizeCount() Column {
	c.Summarize = "count"
	return c
}

func (c Column) SummarizeRange() Column {
	c.Summarize = "range"
	return c
}

// Action defines a custom row, header, or bulk action button with optional modal form.
type Action struct {
	typedInput           bool
	inputType            reflect.Type
	API                  bool                                                                        `json:"-"`
	Idempotent           bool                                                                        `json:"-"`
	Name                 string                                                                      `json:"name"`
	Label                string                                                                      `json:"label"`
	Icon                 string                                                                      `json:"icon,omitempty"`
	Tone                 string                                                                      `json:"tone,omitempty"` // default, emerald, sky, amber, rose
	Group                string                                                                      `json:"group,omitempty"`
	ConfirmMessage       string                                                                      `json:"confirm_message,omitempty"`
	RequiresConfirmation bool                                                                        `json:"requires_confirmation,omitempty"`
	ModalHeading         string                                                                      `json:"modal_heading,omitempty"`
	ModalDescription     string                                                                      `json:"modal_description,omitempty"`
	ModalSubmitLabel     string                                                                      `json:"modal_submit_label,omitempty"`
	SlideOver            bool                                                                        `json:"slide_over,omitempty"`
	Form                 []SchemaNode                                                                `json:"form,omitempty"`
	URL                  string                                                                      `json:"url,omitempty"`
	OpenInNewTab         bool                                                                        `json:"open_in_new_tab,omitempty"`
	Run                  func(ctx context.Context, ids []int64) (string, error)                      `json:"-"`
	RunWithForm          func(ctx context.Context, ids []int64, data map[string]any) (string, error) `json:"-"`
	RunKeys              func(ctx context.Context, keys []any) (string, error)                       `json:"-"`
	RunWithFormKeys      func(ctx context.Context, keys []any, data map[string]any) (string, error)  `json:"-"`
	FillForm             func(ctx context.Context, record map[string]any) (map[string]any, error)    `json:"-"`
	InitialData          map[string]any                                                              `json:"initial_data,omitempty"`
	// Visible hides an action when false; header actions receive nil since v0.44.
	Visible func(record map[string]any) bool `json:"-"`
	// Disabled disables the button and refuses execution when true; header actions receive nil since v0.44.
	Disabled func(record map[string]any) bool `json:"-"`
	// IsDisabled is what the page is told about a header action; the panel fills it from Disabled.
	IsDisabled bool                               `json:"disabled,omitempty"`
	URLFunc    func(record map[string]any) string `json:"-"`
	// OnRecordPage shows a row action in the header of the View and Edit pages.
	OnRecordPage bool `json:"on_record_page,omitempty"`
	// Authorize decides who may press the action. A row or bulk action is
	// refused (403) and hidden when it returns false for a selected record; a
	// header action is asked with a nil record, and is left off the page when
	// it returns false (v0.26). Unset, it allows everyone.
	Authorize func(r *web.Request, record map[string]any) bool `json:"-"`
	resume    resumer
	// replicate marks the action that ReplicateAction made: a link to the
	// create page filled from the row, which the panel builds and checks.
	replicate bool
	// Each runs the action one record at a time (see WithEach).
	Each          func(ctx context.Context, record map[string]any, data map[string]any) error `json:"-"`
	queued        bool
	stopOnFailure bool
	bulkLimit     int
}

func NewAction(name, label string) Action {
	return Action{Name: name, Label: label}
}

func (a Action) WithIcon(icon string) Action   { a.Icon = icon; return a }
func (a Action) WithTone(tone string) Action   { a.Tone = tone; return a }
func (a Action) WithGroup(group string) Action { a.Group = group; return a }
func (a Action) WithConfirm(msg string) Action {
	a.ConfirmMessage = msg
	a.RequiresConfirmation = true
	return a
}
func (a Action) WithModal(heading, desc, submit string) Action {
	a.ModalHeading = heading
	a.ModalDescription = desc
	a.ModalSubmitLabel = submit
	return a
}
func (a Action) AsSlideOver() Action                 { a.SlideOver = true; return a }
func (a Action) WithForm(nodes ...SchemaNode) Action { a.Form = nodes; return a }
func (a Action) WithRun(fn func(context.Context, []int64) (string, error)) Action {
	a.Run = fn
	return a
}
func (a Action) WithRunForm(fn func(context.Context, []int64, map[string]any) (string, error)) Action {
	a.RunWithForm = fn
	return a
}

// WithRunKeys runs the action with the selected records' typed keys (int64, uuid.UUID, string, etc.).
// Prefer WithRunKeys or WithEach on Resources whose Model uses UUID or ULID primary keys.
func (a Action) WithRunKeys(fn func(context.Context, []any) (string, error)) Action {
	a.RunKeys = fn
	return a
}

// WithRunFormKeys runs the action with typed keys and validated modal form data.
func (a Action) WithRunFormKeys(fn func(context.Context, []any, map[string]any) (string, error)) Action {
	a.RunWithFormKeys = fn
	return a
}

func (a Action) usesInt64IDs() bool {
	return a.Run != nil || a.RunWithForm != nil
}

func (a Action) hasServerHandler(isHeader bool) bool {
	if a.Run != nil || a.RunWithForm != nil || a.RunKeys != nil || a.RunWithFormKeys != nil {
		return true
	}
	return !isHeader && a.Each != nil
}
func (a Action) WithFillForm(fn func(context.Context, map[string]any) (map[string]any, error)) Action {
	a.FillForm = fn
	return a
}

// WithEach runs the action for one record at a time, in the order selected,
// and records what happened to each. The function gets the record as the list
// shows it and the action's form data. Return nil when the record is done,
// asaka.Reject("reason") to refuse that record (it is skipped, the rest go on)
// and any other error for a failure (the user sees "failed"; the error itself
// goes to the log). Unlike Run, one refused or failed record does not stop the
// others (see StopOnFailure). Asaka opens no transaction: use db.Transaction
// inside the function when a record's writes belong together.
func (a Action) WithEach(fn func(ctx context.Context, record map[string]any, data map[string]any) error) Action {
	a.Each = fn
	return a
}

// WithBulkLimit sets the most rows that this action may take at once, over the
// Resource's and the panel's limit: a read-only action can take 10,000 while
// bulk delete stays small.
func (a Action) WithBulkLimit(n int) Action {
	a.bulkLimit = n
	return a
}

// StopOnFailure makes a WithEach action stop at the first record that fails.
// The records after it are reported as skipped. A refused record (Reject) does
// not stop it.
func (a Action) StopOnFailure() Action {
	a.stopOnFailure = true
	return a
}

func (a Action) WithVisible(fn func(map[string]any) bool) Action  { a.Visible = fn; return a }
func (a Action) WithDisabled(fn func(map[string]any) bool) Action { a.Disabled = fn; return a }
func (a Action) ShowOnRecordPage() Action                         { a.OnRecordPage = true; return a }
func (a Action) WithAuthorize(fn func(r *web.Request, record map[string]any) bool) Action {
	a.Authorize = fn
	return a
}
func (a Action) WithURL(u string, openInNewTab ...bool) Action {
	a.URL = u
	if len(openInNewTab) > 0 {
		a.OpenInNewTab = openInNewTab[0]
	}
	return a
}
func (a Action) WithURLFunc(fn func(map[string]any) string, openInNewTab ...bool) Action {
	a.URLFunc = fn
	if len(openInNewTab) > 0 {
		a.OpenInNewTab = openInNewTab[0]
	}
	return a
}

// ReplicateAction is the row action of a Resource with Replicate: a link to the
// create page filled with the values of the row. Put it in RowActions to choose
// where it stands; without it, a Resource with Replicate gets one at the end.
// It is shown to a user who may create and may read the row.
func ReplicateAction() Action {
	return Action{Name: "replicate", Label: "Replicate", Icon: "copy", OnRecordPage: true, replicate: true}
}

// Replication says how a Resource is replicated (Resource.Replicate). The copy
// is the create form filled with the values of a row, saved by the ordinary
// create: the policy, the hooks, the unique checks and the tenant apply as for
// any new record, and a unique value stays to be changed by the user.
type Replication struct {
	// Exclude names the fields that are not copied. The key, the timestamps,
	// the tenant column and the fields that the user may not see or edit are
	// never copied.
	Exclude []string
	// Mutate changes the values before the form shows them (add "(copy)" to a
	// name, put a status back to "draft").
	Mutate func(ctx context.Context, values map[string]any)
	// Relations copies what belongs to the row (its lines). It runs in the
	// transaction of the create, with the key of the source and of the new
	// record; an error saves nothing.
	Relations func(ctx context.Context, from, to any) error
}

// Filter defines a dropdown, date range, number range, ternary, custom, or query builder filter above the table.
type Filter struct {
	Name           string            `json:"name"`
	Label          string            `json:"label"`
	Type           string            `json:"type,omitempty"` // select (default), date_range, number_range, ternary, custom, trashed, query_builder
	Options        []Option          `json:"options,omitempty"`
	Constraints    []QueryConstraint `json:"constraints,omitempty"`
	TrueLabel      string            `json:"true_label,omitempty"`
	FalseLabel     string            `json:"false_label,omitempty"`
	SharedTagsPool string            `json:"shared_tags_pool,omitempty"`
	WhereSQL       string            `json:"-"`
	WhereArgs      []any             `json:"-"`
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

func TernaryFilter(name, label, trueLabel, falseLabel string) Filter {
	if trueLabel == "" {
		trueLabel = "Yes"
	}
	if falseLabel == "" {
		falseLabel = "No"
	}
	return Filter{Name: name, Label: label, Type: "ternary", TrueLabel: trueLabel, FalseLabel: falseLabel}
}

func CustomFilter(name, label, whereSQL string, args ...any) Filter {
	return Filter{Name: name, Label: label, Type: "custom", WhereSQL: whereSQL, WhereArgs: args}
}

// SharedTagsFilter filters records by a tag in the named shared tag pool.
func SharedTagsFilter(name, label string, pool ...string) Filter {
	p := name
	if len(pool) > 0 && strings.TrimSpace(pool[0]) != "" {
		p = strings.TrimSpace(pool[0])
	}
	return Filter{Name: name, Label: label, Type: "shared_tags", SharedTagsPool: p}
}

// TableTab defines a Filament-style list page tab with live count badge.
type TableTab struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Icon       string `json:"icon,omitempty"`
	BadgeColor string `json:"badge_color,omitempty"`
	WhereSQL   string `json:"-"`
	WhereArgs  []any  `json:"-"`
	Count      int64  `json:"count"`
}

// TableGroup defines a row grouping option for the resource table.
type TableGroup struct {
	Column      string `json:"column"`
	Label       string `json:"label"`
	Collapsible bool   `json:"collapsible,omitempty"`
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

// Field defines a form input for create/edit drawers, pages, and action modals.
type Field struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// tx writes the messages of the validation of this field.
	tx                translator
	Type              string                                                                 `json:"type"` // text, email, number, password, select, belongs_to, textarea, repeater, date, datetime, time, checkbox, toggle, checkbox_list, radio, file_upload, rich_editor, markdown_editor, builder, tags, key_value, color, toggle_buttons, slider, code_editor, hidden, custom
	Required          bool                                                                   `json:"required"`
	Unique            bool                                                                   `json:"unique,omitempty"`
	Searchable        bool                                                                   `json:"searchable,omitempty"`
	Multiple          bool                                                                   `json:"multiple,omitempty"`
	Inline            bool                                                                   `json:"inline,omitempty"`
	Columns           int                                                                    `json:"columns,omitempty"`
	Min               *int64                                                                 `json:"min,omitempty"`
	Max               *int64                                                                 `json:"max,omitempty"`
	Step              *float64                                                               `json:"step,omitempty"`
	Validator         func(val any) string                                                   `json:"-"`
	Placeholder       string                                                                 `json:"placeholder,omitempty"`
	HelperText        string                                                                 `json:"helper_text,omitempty"`
	Hint              string                                                                 `json:"hint,omitempty"`
	Prefix            string                                                                 `json:"prefix,omitempty"`
	Suffix            string                                                                 `json:"suffix,omitempty"`
	Disabled          bool                                                                   `json:"disabled,omitempty"`
	ReadOnly          bool                                                                   `json:"read_only,omitempty"`
	SkipSave          bool                                                                   `json:"skip_save,omitempty"`
	HiddenOn          string                                                                 `json:"hidden_on,omitempty"` // "", "create", "edit"
	Live              bool                                                                   `json:"live,omitempty"`
	LiveDebounceMs    int                                                                    `json:"live_debounce_ms,omitempty"`
	AsyncSearch       bool                                                                   `json:"async_search,omitempty"`
	CreateOptionForm  []SchemaNode                                                           `json:"create_option_form,omitempty"`
	AfterStateUpdated func(ctx context.Context, state map[string]any, set func(string, any)) `json:"-"`
	OptionsResolver   func(ctx context.Context, state map[string]any) ([]Option, error)      `json:"-"`
	// Sensitive marks a field as PII so that masked staging backups
	// (GET {prefix}/backup.sql.gz?mask=1) automatically anonymize its values.
	Sensitive bool `json:"-"`
	// MaskFunc optionally overrides the default anonymizer used for Sensitive
	// fields during masked staging backups.
	MaskFunc         func(any) any  `json:"-"`
	Default          any            `json:"default,omitempty"`
	Options          []Option       `json:"options,omitempty"`
	Suggestions      []string       `json:"suggestions,omitempty"`
	Accept           string         `json:"accept,omitempty"`
	MaxSizeKB        int            `json:"max_size_kb,omitempty"`
	KeyLabel         string         `json:"key_label,omitempty"`
	ValueLabel       string         `json:"value_label,omitempty"`
	Language         string         `json:"language,omitempty"`
	CustomComponent  string         `json:"custom_component,omitempty"`
	SpanFull         bool           `json:"span_full,omitempty"`
	Section          string         `json:"section,omitempty"`
	RelationTable    string         `json:"relation_table,omitempty"`
	RelationLabelCol string         `json:"relation_label_col,omitempty"`
	SubFields        []Field        `json:"sub_fields,omitempty"`
	Blocks           []BuilderBlock `json:"blocks,omitempty"`
	AddLabel         string         `json:"add_label,omitempty"`
	Addable          *bool          `json:"addable,omitempty"`
	Deletable        *bool          `json:"deletable,omitempty"`
	Duplicable       *bool          `json:"duplicable,omitempty"`
	Reorderable      *bool          `json:"reorderable,omitempty"`
	MinItems         int            `json:"min_items,omitempty"`
	MaxItems         int            `json:"max_items,omitempty"`
	Compact          bool           `json:"compact,omitempty"`
	ColumnWidth      string         `json:"column_width,omitempty"`
	Translatable     bool           `json:"translatable,omitempty"`
	SharedTagsPool   string         `json:"shared_tags_pool,omitempty"`
	MediaCollection  string         `json:"media_collection,omitempty"`
	MediaImage       bool           `json:"media_image,omitempty"`
	MediaPrivate     bool           `json:"media_private,omitempty"`
	MediaMaxFiles    int            `json:"media_max_files,omitempty"`
	// VisibleIf and EditableIf are set by VisibleFor and EditableFor.
	VisibleIf  func(*web.Request) bool `json:"-"`
	EditableIf func(*web.Request) bool `json:"-"`
	// NotEditable is set by the panel, on the copy of the Field that it sends,
	// when EditableFor refuses the request: the form shows the value read-only.
	NotEditable bool `json:"not_editable,omitempty"`
	// Reactive Expression AST rules (also promoted to SchemaNode by FieldNode).
	HiddenWhenExpr *Expression `json:"hidden_when,omitempty"`
	RequiredExpr   *Expression `json:"required_expr,omitempty"`
	DisabledExpr   *Expression `json:"disabled_expr,omitempty"`
	LabelExpr      *Expression `json:"label_expr,omitempty"`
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

// MediaField attaches files to a record in asaka_media with automatic image
// thumbnails (320px / 1280px), alt text, ordering, and HMAC-signed upload tokens.
func MediaField(name, label string) Field {
	return Field{
		Name:            name,
		Label:           label,
		Type:            "media",
		SpanFull:        true,
		MaxSizeKB:       10240,
		MediaCollection: name,
		MediaMaxFiles:   1,
	}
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

// MakeCompact renders a Repeater as a slim, dense table (one row per item, WarpWorks/Filament table style).
func (f Field) MakeCompact() Field {
	f.Compact = true
	return f
}

// AsTable is an alias for MakeCompact for Filament 4 Repeater::table() ergonomics.
func (f Field) AsTable() Field {
	f.Compact = true
	return f
}

// WithWidth sets an optional CSS column width (e.g. "6rem", "12rem") for a compact table Repeater sub-field.
func (f Field) WithWidth(width string) Field {
	f.ColumnWidth = width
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

// MakeTranslatable marks a text, textarea, rich_editor, or markdown_editor field
// as storing per-locale translations as a JSON object in the column.
func (f Field) MakeTranslatable() Field {
	f.Translatable = true
	return f
}

// MakeSharedTags stores a TagsInput field in asaka_tags / asaka_taggables under
// the named pool (defaults to the field name when omitted).
func (f Field) MakeSharedTags(pool ...string) Field {
	p := f.Name
	if len(pool) > 0 && strings.TrimSpace(pool[0]) != "" {
		p = strings.TrimSpace(pool[0])
	}
	f.SharedTagsPool = p
	return f
}

// WithCollection overrides the media collection name on a MediaField.
func (f Field) WithCollection(collection string) Field {
	if strings.TrimSpace(collection) != "" {
		f.MediaCollection = strings.TrimSpace(collection)
	}
	return f
}

// MakeImage restricts a MediaField to image files and enables thumbnail previews.
func (f Field) MakeImage() Field {
	f.MediaImage = true
	return f
}

// MakePrivate marks a MediaField as requiring per-record access verification.
func (f Field) MakePrivate() Field {
	f.MediaPrivate = true
	return f
}

// WithMaxFiles sets the maximum number of files a MediaField may hold.
func (f Field) WithMaxFiles(n int) Field {
	if n > 0 {
		f.MediaMaxFiles = n
		if n > 1 {
			f.Multiple = true
		}
	}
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

func (f Field) WithHelperText(text string) Field { f.HelperText = text; return f }
func (f Field) WithHint(hint string) Field       { f.Hint = hint; return f }
func (f Field) WithPrefix(p string) Field        { f.Prefix = p; return f }
func (f Field) WithSuffix(s string) Field        { f.Suffix = s; return f }
func (f Field) MakeDisabled() Field              { f.Disabled = true; return f }
func (f Field) MakeReadOnly() Field              { f.ReadOnly = true; return f }

// VisibleFor shows the field only to a request for which allow returns true.
// For any other request the field is absent from every answer of the panel:
// the create and edit forms (their schema and values), the View page, the
// 409 of a stale save and the answer of an inline edit. A search, a sort, a
// filter or a group on it is ignored, as if the field did not exist, and the
// name hides the column of the same name too. A field that is not visible is
// not editable either (see EditableFor), and it is refused a value even when
// the value equals the stored one, so that a guess cannot be tested.
func (f Field) VisibleFor(allow func(*web.Request) bool) Field {
	f.VisibleIf = allow
	return f
}

// EditableFor lets a request change the field only when allow returns true.
// For any other request the form shows the value read-only. A save that sends
// a value other than the stored one is refused with a 422 on the field ("You
// may not change this field."); a save that leaves the field out or sends the
// stored value goes through. Creating a record with a value for it is a 422
// (an empty value, or the field's default, counts as no value), and an inline
// edit of it is a 403. A create that cannot send a field fills it from
// WithDefault when there is one; without a default the field is left out of
// the INSERT, so a required column with no default of its own fails in the
// database. Use Allows to ask an auth.Ability.
func (f Field) EditableFor(allow func(*web.Request) bool) Field {
	f.EditableIf = allow
	return f
}
func (f Field) MakeDehydrated(save bool) Field          { f.SkipSave = !save; return f }
func (f Field) HiddenWhen(expr *Expression) Field       { f.HiddenWhenExpr = expr; return f }
func (f Field) RequiredWhenExpr(expr *Expression) Field { f.RequiredExpr = expr; return f }
func (f Field) DisabledWhenExpr(expr *Expression) Field { f.DisabledExpr = expr; return f }
func (f Field) LabelWhenExpr(expr *Expression) Field    { f.LabelExpr = expr; return f }
func (f Field) MakeAddable(v bool) Field                { f.Addable = &v; return f }
func (f Field) MakeDeletable(v bool) Field              { f.Deletable = &v; return f }
func (f Field) MakeDuplicable(v bool) Field             { f.Duplicable = &v; return f }
func (f Field) MakeReorderable(v bool) Field            { f.Reorderable = &v; return f }
func (f Field) WithMinItems(n int) Field                { f.MinItems = n; return f }
func (f Field) WithMaxItems(n int) Field                { f.MaxItems = n; return f }
func (f Field) MakeHiddenOn(op string) Field            { f.HiddenOn = op; return f }
func (f Field) MakeLive(debounceMs ...int) Field {
	f.Live = true
	if len(debounceMs) > 0 {
		f.LiveDebounceMs = debounceMs[0]
	}
	return f
}
func (f Field) MakeSensitive() Field {
	f.Sensitive = true
	return f
}
func (f Field) WithMask(fn func(any) any) Field {
	f.Sensitive = true
	f.MaskFunc = fn
	return f
}
func (f Field) WithAfterStateUpdated(fn func(context.Context, map[string]any, func(string, any))) Field {
	f.Live = true
	f.AfterStateUpdated = fn
	return f
}
func (f Field) WithOptionsResolver(fn func(context.Context, map[string]any) ([]Option, error)) Field {
	f.OptionsResolver = fn
	return f
}
func (f Field) MakeAsyncSearch() Field {
	f.AsyncSearch = true
	f.Searchable = true
	return f
}
func (f Field) WithCreateOptionForm(nodes ...SchemaNode) Field {
	f.CreateOptionForm = nodes
	return f
}

// RelationTab defines a related records manager (HasMany, HasOne, or BelongsToMany)
// inside Edit modals, View pages, and Edit pages.
type RelationTab struct {
	userRoles       bool
	Slug            string       `json:"slug"`
	Label           string       `json:"label"`
	Type            string       `json:"type,omitempty"` // has_many (default), belongs_to_many, has_one
	Table           string       `json:"-"`
	ForeignKey      string       `json:"-"`
	PivotTable      string       `json:"-"`
	ParentPivotKey  string       `json:"-"`
	RelatedPivotKey string       `json:"-"`
	TitleColumn     string       `json:"title_column,omitempty"`
	Columns         []Column     `json:"columns"`
	Fields          []Field      `json:"fields,omitempty"`
	FormSchema      []SchemaNode `json:"form_schema,omitempty"`
	PivotFields     []Field      `json:"pivot_fields,omitempty"`
	CanCreate       bool         `json:"can_create,omitempty"`
	CanUpdate       bool         `json:"can_update,omitempty"`
	CanDelete       bool         `json:"can_delete,omitempty"`
	CanAttach       bool         `json:"can_attach,omitempty"`
	CanDetach       bool         `json:"can_detach,omitempty"`
	// CanDissociate lets a has_many tab clear the foreign key of a child
	// (set it to NULL) without deleting it. The foreign key has to be nullable.
	CanDissociate bool `json:"can_dissociate,omitempty"`
	// Resource is the Slug of the Resource of the panel that owns Table, for
	// the tab to write through. When it is empty the first Resource on the
	// table other than the owner of the tab is used, and then every other
	// Resource on the table must also let the user write the record: its
	// record policy and its Scope.
	Resource string `json:"-"`
	// Model binds the relation tab directly to a Laravel for Go model so that
	// creates, updates, deletes and dissociates run model hooks and dispatch
	// model events even when the child table is not registered as its own
	// panel Resource.
	Model ModelBinding `json:"-"`
}

func (rt RelationTab) tableName() string {
	if rt.Table != "" {
		return rt.Table
	}
	if rt.Model != nil {
		return rt.Model.table()
	}
	return ""
}

func (rt RelationTab) EffectiveFields() []Field {
	if len(rt.FormSchema) > 0 {
		var out []Field
		collectSchemaFields(rt.FormSchema, &out)
		return out
	}
	return rt.Fields
}

// StatCard renders an overview metric above the resource table.
type StatCard struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Tone        string `json:"tone,omitempty"` // default, emerald, amber, sky, rose
}

// NavItem represents a sidebar or topbar navigation entry.
type NavItem struct {
	Slug       string `json:"slug"`
	Label      string `json:"label"`
	Icon       string `json:"icon"`
	Group      string `json:"group"`
	Count      int64  `json:"count"`
	Badge      string `json:"badge,omitempty"`
	BadgeColor string `json:"badge_color,omitempty"`
	Sort       int    `json:"sort,omitempty"`
	Cluster    string `json:"cluster,omitempty"`
	Kind       string `json:"kind,omitempty"` // resource (default), page
}

// Resource declares a full CRUD admin screen from a single Go struct.
type Resource struct {
	superAdminProtected bool
	API                 bool
	MCPPrompts          []MCPPrompt
	// hiddenFields are the names that VisibleFor hides from the user of the
	// request this copy was made for; only forRequest sets it.
	hiddenFields    map[string]bool
	Slug            string
	Table           string
	Label           string
	SingularLabel   string
	Icon            string // lucide icon key: shopping-cart, building, package, users
	Group           string
	Cluster         string
	NavigationSort  int
	NavigationBadge func(ctx context.Context) (text string, color string)
	DefaultSort     string
	DefaultDir      string // asc or desc
	PerPage         int
	PaginationMode  PaginationMode // offset (default), simple, cursor
	PageMode        string         // modal (default), page, slideover
	HasViewPage     bool
	SoftDeletes     bool
	ReorderColumn   string
	TableLayout     string // table (default), grid, split
	PollIntervalSec int
	SkipTenant      bool
	// BulkLimit overrides Panel.BulkLimit for this Resource (0 uses the panel's).
	BulkLimit int
	// GlobalSearch is how Cmd+K finds rows of the Resource: SearchColumns (the
	// default) or SearchEngine.
	GlobalSearch   GlobalSearchMode
	Policy         Policy
	Hooks          ResourceHooks
	Columns        []Column
	Filters        []Filter
	Tabs           []TableTab
	Groups         []TableGroup
	Fields         []Field
	FormSchema     []SchemaNode
	InfolistSchema []InfolistNode
	HeaderActions  []Action
	RowActions     []Action
	BulkActions    []Action
	Relations      []RelationTab
	// HasManySyncs declares normalized child tables saved atomically inside
	// this Resource's create and update transactions (e.g. invoice line items
	// submitted by a Repeater or Warp Repeater).
	HasManySyncs  []HasManySync
	HeaderWidgets []Widget
	FooterWidgets []Widget
	Stats         func(ctx context.Context) ([]StatCard, error)

	// Model binds the Resource to a Laravel for Go model (see Model). Writes
	// made in the panel then run the model's hooks and dispatch its events.
	// Table is read from the model and may be left empty.
	//
	// A create writes every field of the model, as the framework's model.Create
	// does: a column that has no Field is written as the Go zero value of its
	// struct field, not left to the database default. Tag a column that the
	// database defaults `db:",default"` (its zero value is then left out of the
	// INSERT), or make it a pointer. When the panel has a TenantColumn but no
	// tenant resolves for the request, the column is not set and is written as zero.
	Model ModelBinding
	// ImportDispatchesEvents makes CSV imports dispatch the model's events.
	// By default an import mutes them (the model's hooks still run), so that
	// importing thousands of rows does not send thousands of emails.
	ImportDispatchesEvents bool
	// LastWriteWins turns off the stale-data check: a save never compares the
	// version of the record that the form opened with, so the last save wins.
	// By default the edit page hands out a version, and a save that carries an
	// older one is refused with a 409 (see stale.go).
	LastWriteWins bool
	// RequireVersion enforces strict optimistic locking: when true (and
	// LastWriteWins is false), PUT updates without _version and PATCH inline
	// updates without expected are refused with 422 instead of bypassing the
	// stale-write check.
	RequireVersion bool
	// Replicate adds a "Replicate" action to rows and to the record pages: a
	// link to the create form filled from the row (see Replication). Nil means
	// the Resource cannot be replicated.
	Replicate *Replication
	// DisablePresence, DisableComments, and DisableLiveFields opt a single
	// Resource out when Panel.WithCollaboration enables them panel-wide.
	DisablePresence   bool
	DisableComments   bool
	DisableLiveFields bool
	// DisableLiveValidation disables blur validation; Precognition requests still never save.
	DisableLiveValidation bool
	// Approval defines a declarative multi-stage approval flow for this Resource.
	Approval *ApprovalFlow
	// BusinessRules defines declarative business-anomaly checks for this Resource.
	BusinessRules []BusinessRule
	// Numbering configures automatic transaction-locked document numbering on create.
	Numbering *DocumentNumbering
	// PeriodLock enforces accounting/monthly period closing on create, update, and delete.
	PeriodLock *PeriodLock
	// MagicLink configures time-limited signed URLs for external partner viewing/actions.
	MagicLink *MagicLinkConfig
}

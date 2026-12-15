package asaka

import (
	"strings"

	"go.laravel.com/web"
)

// InfolistEntry defines a read-only display entry inside a Filament-style Infolist.
type InfolistEntry struct {
	Name        string            `json:"name"`
	Label       string            `json:"label"`
	Type        string            `json:"type"` // text, badge, icon, image, color, key_value, repeatable, code, money, date, boolean, belongs_to
	Copyable    bool              `json:"copyable,omitempty"`
	Badge       bool              `json:"badge,omitempty"`
	Color       string            `json:"color,omitempty"`
	Colors      map[string]string `json:"colors,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Icon        string            `json:"icon,omitempty"`
	Limit       int               `json:"limit,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Prefix      string            `json:"prefix,omitempty"`
	Suffix      string            `json:"suffix,omitempty"`
	// Currency is the ISO 4217 code of a money entry; empty is USD.
	Currency         string          `json:"currency,omitempty"`
	SpanFull         bool            `json:"span_full,omitempty"`
	Language         string          `json:"language,omitempty"`
	Circular         bool            `json:"circular,omitempty"`
	Size             int             `json:"size,omitempty"`
	URL              string          `json:"url,omitempty"`
	OpenInNewTab     bool            `json:"open_in_new_tab,omitempty"`
	RelationTable    string          `json:"relation_table,omitempty"`
	RelationLabelCol string          `json:"relation_label_col,omitempty"`
	Options          []Option        `json:"options,omitempty"`
	SubEntries       []InfolistEntry `json:"sub_entries,omitempty"`
}

func TextEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "text"}
}

func BadgeEntry(name, label string, options []Option) InfolistEntry {
	colors := make(map[string]string, len(options))
	labels := make(map[string]string, len(options))
	for _, o := range options {
		if o.Color != "" {
			colors[o.Value] = o.Color
		}
		labels[o.Value] = o.Label
	}
	return InfolistEntry{Name: name, Label: label, Type: "badge", Badge: true, Colors: colors, Labels: labels}
}

func IconEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "icon"}
}

func BooleanEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "boolean"}
}

func ImageEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "image", Size: 64}
}

func ColorEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "color", Copyable: true}
}

func MoneyEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "money"}
}

func DateEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "date"}
}

func KeyValueEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "key_value", SpanFull: true}
}

func CodeEntry(name, label string) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "code", SpanFull: true, Language: "json"}
}

func RepeatableEntry(name, label string, subEntries ...InfolistEntry) InfolistEntry {
	return InfolistEntry{Name: name, Label: label, Type: "repeatable", SpanFull: true, SubEntries: subEntries}
}

func (e InfolistEntry) MakeCopyable() InfolistEntry {
	e.Copyable = true
	return e
}

func (e InfolistEntry) MakeBadge() InfolistEntry {
	e.Badge = true
	return e
}

func (e InfolistEntry) WithColor(color string) InfolistEntry {
	e.Color = color
	return e
}

func (e InfolistEntry) WithIcon(icon string) InfolistEntry {
	e.Icon = icon
	return e
}

func (e InfolistEntry) WithLimit(limit int) InfolistEntry {
	e.Limit = limit
	return e
}

func (e InfolistEntry) WithPlaceholder(p string) InfolistEntry {
	e.Placeholder = p
	return e
}

func (e InfolistEntry) WithPrefix(p string) InfolistEntry {
	e.Prefix = p
	return e
}

func (e InfolistEntry) WithSuffix(s string) InfolistEntry {
	e.Suffix = s
	return e
}

// WithCurrency sets the ISO 4217 currency of a money entry ("JPY"); the default is "USD".
func (e InfolistEntry) WithCurrency(code string) InfolistEntry {
	e.Currency = strings.ToUpper(strings.TrimSpace(code))
	return e
}

func (e InfolistEntry) MakeSpanFull() InfolistEntry {
	e.SpanFull = true
	return e
}

func (e InfolistEntry) WithLanguage(lang string) InfolistEntry {
	e.Language = lang
	return e
}

func (e InfolistEntry) MakeCircular() InfolistEntry {
	e.Circular = true
	return e
}

func (e InfolistEntry) WithSize(px int) InfolistEntry {
	e.Size = px
	return e
}

func (e InfolistEntry) WithURL(u string, openInNewTab bool) InfolistEntry {
	if u != "" && !bellURLAllowed(u) {
		return e
	}
	e.URL = u
	e.OpenInNewTab = openInNewTab
	return e
}

func (e InfolistEntry) Node() InfolistNode {
	return EntryNode(e)
}

// InfolistNode is a recursive layout or entry node for server-driven View pages.
type InfolistNode struct {
	Kind        string         `json:"kind"` // section, tabs, tab, grid, split, fieldset, entry
	Label       string         `json:"label,omitempty"`
	Description string         `json:"description,omitempty"`
	Icon        string         `json:"icon,omitempty"`
	Columns     int            `json:"columns,omitempty"`
	Collapsible bool           `json:"collapsible,omitempty"`
	Collapsed   bool           `json:"collapsed,omitempty"`
	Aside       bool           `json:"aside,omitempty"`
	Entry       *InfolistEntry `json:"entry,omitempty"`
	Children    []InfolistNode `json:"children,omitempty"`
	Visibility  *Condition     `json:"visible_when,omitempty"`
	// VisibleIf is set by VisibleFor.
	VisibleIf func(*web.Request) bool `json:"-"`
}

// VisibleFor shows the node only to a request for which allow returns true.
// An entry also follows the Field or Column of the same name: it is absent
// when that one is not visible.
func (n InfolistNode) VisibleFor(allow func(*web.Request) bool) InfolistNode {
	n.VisibleIf = allow
	return n
}

func Infolist(nodes ...InfolistNode) []InfolistNode {
	return nodes
}

func InfoSection(label string, children ...InfolistNode) InfolistNode {
	return InfolistNode{Kind: "section", Label: label, Children: children}
}

func InfoTabs(tabs ...InfolistNode) InfolistNode {
	return InfolistNode{Kind: "tabs", Children: tabs}
}

func InfoTab(label string, children ...InfolistNode) InfolistNode {
	return InfolistNode{Kind: "tab", Label: label, Children: children}
}

func InfoGrid(cols int, children ...InfolistNode) InfolistNode {
	return InfolistNode{Kind: "grid", Columns: cols, Children: children}
}

func InfoSplit(children ...InfolistNode) InfolistNode {
	return InfolistNode{Kind: "split", Children: children}
}

func InfoFieldset(label string, children ...InfolistNode) InfolistNode {
	return InfolistNode{Kind: "fieldset", Label: label, Children: children}
}

func EntryNode(e InfolistEntry) InfolistNode {
	ec := e
	return InfolistNode{Kind: "entry", Entry: &ec}
}

func (n InfolistNode) WithDescription(desc string) InfolistNode {
	n.Description = desc
	return n
}

func (n InfolistNode) WithIcon(icon string) InfolistNode {
	n.Icon = icon
	return n
}

func (n InfolistNode) WithColumns(cols int) InfolistNode {
	n.Columns = cols
	return n
}

func (n InfolistNode) MakeCollapsible() InfolistNode {
	n.Collapsible = true
	return n
}

func (n InfolistNode) MakeCollapsed() InfolistNode {
	n.Collapsible = true
	n.Collapsed = true
	return n
}

func (n InfolistNode) MakeAside() InfolistNode {
	n.Aside = true
	return n
}

func (n InfolistNode) VisibleWhen(field, op, val string) InfolistNode {
	n.Visibility = &Condition{Field: field, Op: op, Value: val}
	return n
}

// EffectiveInfolist returns Resource.InfolistSchema if configured, or synthesizes
// a clean default Infolist from Resource.Columns and EffectiveFields.
func (res *Resource) EffectiveInfolist() []InfolistNode {
	if res == nil {
		return nil
	}
	if len(res.InfolistSchema) > 0 {
		return res.InfolistSchema
	}

	seen := map[string]bool{}
	var entries []InfolistNode

	for _, c := range res.Columns {
		seen[c.Name] = true
		entry := InfolistEntry{
			Name:             c.Name,
			Label:            c.Label,
			Type:             c.Type,
			Colors:           c.Colors,
			Labels:           c.Labels,
			Badge:            c.Type == "badge",
			RelationTable:    c.RelationTable,
			RelationLabelCol: c.RelationLabelCol,
			Copyable:         c.Copyable,
			Prefix:           c.Prefix,
			Suffix:           c.Suffix,
			Currency:         c.Currency,
		}
		if entry.Type == "" {
			entry.Type = "text"
		}
		entries = append(entries, EntryNode(entry))
	}

	for _, f := range res.EffectiveFields() {
		if seen[f.Name] || f.Type == "hidden" || f.Type == "password" {
			continue
		}
		seen[f.Name] = true
		entry := InfolistEntry{
			Name:  f.Name,
			Label: f.Label,
			Type:  "text",
		}
		switch f.Type {
		case "checkbox", "toggle":
			entry.Type = "boolean"
		case "color":
			entry.Type = "color"
			entry.Copyable = true
		case "key_value":
			entry.Type = "key_value"
			entry.SpanFull = true
		case "permission_matrix":
			entry.Type = "permission_matrix"
			entry.SpanFull = true
		case "code_editor":
			entry.Type = "code"
			entry.Language = f.Language
			entry.SpanFull = true
		case "textarea", "rich_editor", "markdown_editor":
			entry.SpanFull = true
		case "date", "datetime":
			entry.Type = "date"
		case "belongs_to":
			entry.Type = "belongs_to"
			entry.RelationTable = f.RelationTable
			entry.RelationLabelCol = f.RelationLabelCol
		}
		entries = append(entries, EntryNode(entry))
	}

	return Infolist(
		InfoSection(res.SingularLabel+" Details", entries...).WithColumns(2),
	)
}

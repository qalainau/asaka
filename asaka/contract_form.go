package asaka

import (
	"encoding/json"
	"fmt"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"regexp"
	"strconv"
	"strings"
)

type contractValidationCase struct {
	Rule     string `json:"rule"`
	Case     string `json:"case"`
	Expected bool   `json:"expected"`
	Actual   bool   `json:"actual"`
}
type contractFieldValidation struct {
	Field             string                   `json:"field,omitempty"`
	Label             string                   `json:"label,omitempty"`
	Control           string                   `json:"control,omitempty"`
	Selector          string                   `json:"selector,omitempty"`
	Editable          bool                     `json:"editable"`
	Visible           *bool                    `json:"visible,omitempty"`
	BrowserAttributes map[string]string        `json:"browser_attributes,omitempty"`
	Cases             []contractValidationCase `json:"cases,omitempty"`
	SkippedRules      []string                 `json:"skipped_rules,omitempty"`
	Status            string                   `json:"status"`
	Reason            string                   `json:"reason,omitempty"`
}
type contractForm struct {
	Wizards []contractWizard     `json:"wizards,omitempty"`
	Actions []contractFormAction `json:"actions,omitempty"`
	Partial bool                 `json:"partial,omitempty"`
}
type contractWizard struct {
	Next     string               `json:"next,omitempty"`
	Previous string               `json:"previous,omitempty"`
	ID       string               `json:"id"`
	Start    int                  `json:"start"`
	Steps    []contractWizardStep `json:"steps"`
}
type contractWizardStep struct {
	Selector string   `json:"selector,omitempty"`
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Fields   []string `json:"fields"`
}
type contractFormAction struct {
	Selector    string `json:"selector,omitempty"`
	Dialog      string `json:"dialog,omitempty"`
	Close       string `json:"close,omitempty"`
	Name        string `json:"name"`
	Label       string `json:"label"`
	Modal       bool   `json:"modal"`
	CloseButton bool   `json:"close_button"`
	Handler     string `json:"handler"`
}
type contractAsakaForm struct {
	LiveEndpoint string         `json:"live_endpoint,omitempty"`
	Initial      map[string]any `json:"initial"`
	initial      map[string]any
	Contract     string                   `json:"contract"`
	Fields       []contractContractField  `json:"fields,omitempty"`
	Wizards      []contractLayout         `json:"wizards,omitempty"`
	Tabs         []contractLayout         `json:"tabs,omitempty"`
	Actions      []contractActionContract `json:"actions,omitempty"`
	Unsupported  []contractUnsupported    `json:"unsupported,omitempty"`
}
type contractFormRequest struct {
	panel    *Panel
	request  *web.Request
	resource *Resource
}

type contractSearchSample struct {
	Query string `json:"query"`
	Value string `json:"value"`
	Label string `json:"label"`
}

type contractContractField struct {
	SearchEndpoint string                  `json:"search_endpoint,omitempty"`
	SearchSample   *contractSearchSample   `json:"search_sample,omitempty"`
	OptionsFrom    string                  `json:"options_from,omitempty"`
	LiveUpdate     bool                    `json:"live_update,omitempty"`
	Children       []contractContractField `json:"children,omitempty"`
	BlockType      string                  `json:"block_type,omitempty"`
	RowSample      map[string]any          `json:"row_sample,omitempty"`

	UploadEndpoint     string         `json:"upload_endpoint,omitempty"`
	Accept             string         `json:"accept,omitempty"`
	MaxSizeKB          int            `json:"max_size_kb,omitempty"`
	UploadRejectFile   *contractFile  `json:"upload_reject_file,omitempty"`
	UploadOversizeFile *contractFile  `json:"upload_oversize_file,omitempty"`
	UploadFile         *contractFile  `json:"upload_file,omitempty"`
	UploadGap          string         `json:"upload_gap,omitempty"`
	Sample             any            `json:"sample"`
	Name               string         `json:"name"`
	Label              string         `json:"label"`
	Type               string         `json:"type"`
	Selector           string         `json:"selector,omitempty"`
	Required           bool           `json:"required"`
	VisibleWhen        []*Condition   `json:"visible_when"`
	RequiredWhen       *Condition     `json:"required_when"`
	DisabledWhen       *Condition     `json:"disabled_when"`
	Options            []string       `json:"options,omitempty"`
	Min                *int64         `json:"min"`
	Max                *int64         `json:"max"`
	Step               *float64       `json:"step"`
	Multiple           bool           `json:"multiple"`
	Editable           bool           `json:"editable"`
	NotEditable        bool           `json:"not_editable"`
	Reveal             []contractStep `json:"reveal,omitempty"`
	field              Field
	visible            bool
	blocked            bool
}
type contractLayout struct {
	initialIndex int
	Key          string                `json:"key"`
	Steps        []contractLayoutChild `json:"steps,omitempty"`
	Tabs         []contractLayoutChild `json:"tabs,omitempty"`
}
type contractLayoutChild struct {
	Index       int          `json:"index"`
	Label       string       `json:"label"`
	Fields      []string     `json:"fields"`
	VisibleWhen []*Condition `json:"visible_when"`
}
type contractUnsupported struct {
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}
type contractActionContract struct {
	Name       string                  `json:"name"`
	Label      string                  `json:"label"`
	Confirm    bool                    `json:"confirm"`
	FormFields []contractContractField `json:"form_fields"`
	Cancel     contractCancelContract  `json:"cancel"`
	Success    contractSuccessContract `json:"success"`
}
type contractCancelContract struct {
	ClosesDialog    bool `json:"closes_dialog"`
	SendsRequest    bool `json:"sends_request"`
	KeepsFormValues bool `json:"keeps_form_values"`
}
type contractSuccessContract struct {
	ClosesDialog bool `json:"closes_dialog"`
	Reloads      bool `json:"reloads"`
	Flash        bool `json:"flash"`
	SideEffects  bool `json:"side_effects"`
}

var contractNonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func contractLayoutKey(n SchemaNode) string {
	fallback := "tabs"
	if n.Kind == "wizard" {
		fallback = "wizard"
	}
	if len(n.Children) == 0 || n.Children[0].Label == "" {
		return fallback
	}
	return strings.Trim(contractNonSlug.ReplaceAllString(strings.ToLower(n.Children[0].Label), "-"), "-")
}
func contractAttr(name, value string) string {
	value = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\a `, "\r", `\d `, "\x00", "�").Replace(value)
	return fmt.Sprintf(`[%s="%s"]`, name, value)
}
func contractNative(f Field) bool {
	switch f.Type {
	case "text", "email", "number", "url", "tel", "textarea", "date", "time", "datetime":
		return true
	case "select":
		return !f.Searchable && !f.Multiple
	case "belongs_to":
		return !f.AsyncSearch && !f.Searchable && !f.Multiple
	}
	return false
}
func contractChoice(f Field) bool {
	return (f.Type == "select" || (f.Type == "belongs_to" && !f.AsyncSearch)) && len(f.Options) > 0
}

func contractEditor(f Field) bool {
	return f.Type == "rich_editor" || f.Type == "markdown_editor" || f.Type == "code_editor"
}

func contractRows(f Field) bool {
	return f.Type == "repeater" || f.Type == "builder" || f.Type == "key_value"
}

func contractRowCount(f Field, initial any) int {
	data, _ := json.Marshal(initial)
	if text, ok := initial.(string); ok {
		data = []byte(text)
	}
	if f.Type == "key_value" {
		var object map[string]any
		_ = json.Unmarshal(data, &object)
		if len(object) == 0 {
			return 1
		}
		return len(object)
	}
	var rows []json.RawMessage
	_ = json.Unmarshal(data, &rows)
	count := 0
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		if f.Type == "builder" {
			var block map[string]any
			if json.Unmarshal(row, &block) != nil || block["type"] == nil || fmt.Sprint(block["type"]) == "" {
				continue
			}
			count++
		} else if row[0] == '{' || row[0] == '[' {
			count++
		}
	}
	return count
}

func contractBrowserGap(f Field, initial any) string {
	switch {
	case f.Type == "custom":
		return "custom_value_unknown"
	case f.Type == "file_upload":
		if contractUploadFile(f) == nil {
			return "file_upload_no_sample"
		}
	case f.Type == "belongs_to":
		if len(f.Options) == 0 {
			return "belongs_to_no_record"
		}
	case f.Type == "select" && f.OptionsResolver == nil && len(f.Options) == 0:
		return "empty_options"
	case f.Type == "select" && f.Multiple && len(f.Options) < 2:
		return "multiple_select_needs_two_options"
	case f.Type == "builder" && len(f.Blocks) == 0:
		return "builder_without_blocks"
	case contractRows(f):
		count := int64(contractRowCount(f, initial))
		if (f.Max != nil && count >= *f.Max) || (f.Min != nil && count < *f.Min) {
			return "row_bounds"
		}
	}
	return ""
}

func contractText(f Field) bool {
	return f.Type == "text" || f.Type == "email" || f.Type == "textarea" || f.Type == "url" || f.Type == "tel"
}
func contractEditable(f Field, disabled *Condition) bool {
	return (f.Type == "text" || f.Type == "email" || f.Type == "number" || f.Type == "textarea") && !f.Disabled && !f.ReadOnly && !f.NotEditable && disabled == nil
}
func contractSample(f Field) string {
	if (f.Type == "select" || f.Type == "radio" || f.Type == "toggle_buttons") && len(f.Options) > 0 {
		return f.Options[0].Value
	}
	if f.Type == "url" {
		return "https://example.com"
	}
	if f.Type == "date" {
		return "2026-01-01"
	}
	if f.Type == "number" {
		if f.Min != nil {
			return fmt.Sprint(*f.Min)
		}
		if f.Max != nil && *f.Max < 1 {
			return fmt.Sprint(*f.Max)
		}
		return "1"
	}
	s := "Example"
	if f.Type == "email" {
		s = "a@b.test"
	}
	if f.Min != nil && *f.Min > int64(len(s)) && *f.Min <= 4096 {
		s += strings.Repeat("x", int(*f.Min)-len(s))
	}
	if f.Max != nil && *f.Max >= 0 && *f.Max < int64(len(s)) {
		s = s[:int(*f.Max)]
	}
	return s
}
func contractFieldChecks(t translator, f Field, visible bool, selector string, disabled *Condition) contractFieldValidation {
	out := contractFieldValidation{Field: f.Name, Label: f.Label, Control: f.Type, Selector: selector, Visible: &visible, Editable: contractEditable(f, disabled), Status: "SKIP", Reason: "no_declarative_cases"}
	for _, x := range []struct {
		yes  bool
		name string
	}{{f.Validator != nil, "custom"}, {f.Unique, "unique"}, {f.Type == "belongs_to", "relation"}, {f.OptionsResolver != nil, "options_resolver"}, {f.AfterStateUpdated != nil, "after_state_updated"}} {
		if x.yes {
			out.SkippedRules = append(out.SkippedRules, x.name)
		}
	}
	if out.Editable {
		out.BrowserAttributes = map[string]string{}
		if f.Required {
			out.BrowserAttributes["required"] = "true"
		}
		if f.Type == "number" || f.Type == "email" {
			out.BrowserAttributes["type"] = f.Type
		}
		if f.Min != nil {
			if f.Type == "number" {
				out.BrowserAttributes["min"] = fmt.Sprint(*f.Min)
			} else {
				out.BrowserAttributes["minlength"] = fmt.Sprint(*f.Min)
			}
		}
		if f.Max != nil {
			if f.Type == "number" {
				out.BrowserAttributes["max"] = fmt.Sprint(*f.Max)
			} else {
				out.BrowserAttributes["maxlength"] = fmt.Sprint(*f.Max)
			}
		}
	}
	// Probes must never execute application callbacks or query the database.
	f.Validator = nil
	f.Unique = false
	f.OptionsResolver = nil
	f.AfterStateUpdated = nil
	f.tx = t
	if f.Type == "repeater" || f.Type == "builder" {
		return out
	}
	add := func(rule, kind string, value any, expected bool) {
		_, msg := validateFieldValue(f, value)
		out.Cases = append(out.Cases, contractValidationCase{rule, kind, expected, msg == ""})
	}
	if f.Required {
		add("required", "empty", "", false)
		var sample any = contractSample(f)
		switch f.Type {
		case "checkbox", "toggle":
			sample = true
		case "belongs_to":
			sample = "1"
		case "slider":
			sample = "1"
			if f.Min != nil {
				sample = fmt.Sprint(*f.Min)
			}
		case "key_value":
			sample = map[string]string{"key": "value"}
		case "select":
			if len(f.Options) > 0 {
				sample = f.Options[0].Value
			}
		}
		add("required", "present", sample, true)
	}
	for _, bound := range []struct {
		p     *int64
		name  string
		delta int64
	}{{f.Min, "min", -1}, {f.Max, "max", 1}} {
		if bound.p == nil {
			continue
		}
		n := *bound.p
		if f.Type == "number" {
			add(bound.name+":"+fmt.Sprint(n), "boundary", n, true)
			// Avoid integer overflow at the two extreme bounds.
			outside := n + bound.delta
			if (bound.delta < 0 && outside < n) || (bound.delta > 0 && outside > n) {
				add(bound.name+":"+fmt.Sprint(n), "outside", outside, false)
			}
		} else if contractText(f) && n > 0 && n <= 4096 {
			add(bound.name+":"+fmt.Sprint(n), "boundary", strings.Repeat("x", int(n)), true)
			add(bound.name+":"+fmt.Sprint(n), "outside", strings.Repeat("x", int(n+bound.delta)), false)
		}
	}
	if len(out.Cases) > 0 {
		out.Status = "PASS"
		out.Reason = ""
		for _, c := range out.Cases {
			if c.Expected != c.Actual {
				out.Status = "FAIL"
			}
		}
	}
	return out
}

func (route *contractRoute) addForm(t translator, nodes []SchemaNode, fields []Field, state map[string]any, actions []Action, requests ...contractFormRequest) {
	if len(nodes) == 0 {
		for _, f := range fields {
			nodes = append(nodes, f.Node())
		}
	}
	if state == nil {
		state = map[string]any{}
	}
	initial := map[string]any{}
	var defaults []Field
	collectSchemaFields(nodes, &defaults)
	allowed := map[string]bool{}
	for _, f := range defaults {
		if f.Default != nil && (route.Kind == "resource_create" || strings.HasPrefix(route.Kind, "action:")) {
			initial[f.Name] = f.Default
		}
		allowed[f.Name] = true
	}
	for k, v := range state {
		initial[k] = v
	}
	exported := map[string]any{}
	for name, value := range initial {
		if allowed[name] {
			exported[name] = value
		}
	}
	contract := &contractAsakaForm{Contract: "asaka-form/1", initial: initial, Initial: exported}
	resourceForm := len(requests) > 0 && requests[0].resource != nil && (route.Kind == "resource_create" || route.Kind == "resource_edit")
	base := ""
	if resourceForm {
		base = requests[0].panel.Prefix + "/" + requests[0].resource.Slug
		contract.LiveEndpoint = base + "/live"
	}

	form := &contractForm{}
	unsupported := func(field, reason string) {
		contract.Unsupported = append(contract.Unsupported, contractUnsupported{field, reason})
	}
	counts := map[string]int{}
	var count func([]SchemaNode)
	count = func(ns []SchemaNode) {
		for _, n := range ns {
			if n.Kind == "wizard" || n.Kind == "tabs" {
				counts[n.Kind+":"+contractLayoutKey(n)]++
			}
			count(n.Children)
		}
	}
	count(nodes)
	safeCondition := func(c *Condition, name string) *Condition {
		if c == nil {
			return nil
		}
		if !allowed[c.Field] {
			unsupported(name, "condition_unavailable")
			return nil
		}
		switch c.Op {
		case "==", "!=", "in", "not_in", ">", "<", ">=", "<=", "truthy", "falsy":
		default:
			unsupported(name, "unknown_condition_op")
			return nil
		}
		cp := *c
		cp.Values = append([]string(nil), c.Values...)
		return &cp
	}
	var walk func([]SchemaNode, []*Condition, []contractStep, bool, string)
	walk = func(ns []SchemaNode, conditions []*Condition, reveal []contractStep, visible bool, blocked string) {
		for _, n := range ns {
			cs := append([]*Condition{}, conditions...)
			shown := visible && n.Visibility.Matches(initial)
			block := blocked
			if n.Visibility != nil {
				name := ""
				if n.Field != nil {
					name = n.Field.Name
				}
				if c := safeCondition(n.Visibility, name); c != nil {
					cs = append(cs, c)
				} else {
					block = "condition_unavailable"
				}
			}
			if n.Kind == "section" && n.Collapsed {
				block = "collapsed_section"
				shown = false
			}
			if n.Kind == "field" && n.Field != nil {
				f := *n.Field
				if f.Type == "belongs_to" {
					f.Options = nil
					if len(requests) > 0 && f.RelationTable != "" && f.RelationLabelCol != "" && f.OptionsResolver == nil {
						q := requests[0]
						if conn := db.From(q.request); conn != nil && conn.Pool() != nil {
							if f.AsyncSearch && resourceForm {
								f.Options, _ = q.panel.fieldOptions(q.request, q.resource, f, "", 1)
							} else if !f.AsyncSearch {
								f.Options = q.panel.relationFieldOptions(q.request, conn, q.resource, f, 1)
							}
						}
					}
				}
				resolverEmpty := false
				if f.OptionsResolver != nil && resourceForm {
					state := map[string]any{}
					for name, value := range exported {
						state[name] = value
					}
					var err error
					f.Options, err = f.OptionsResolver(requests[0].request, state)
					resolverEmpty = err != nil || len(f.Options) == 0
					if resolverEmpty {
						f.Options = nil
					}
				}
				if f.Type == "hidden" {
					continue
				}

				sel := ""
				scope := "record"
				if route.Kind == "page" {
					scope = "page"
				} else if strings.HasPrefix(route.Kind, "action:") {
					scope = route.Kind
				}
				wrapper := contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name)
				if contractNative(f) {
					sel = wrapper + " " + contractAttr("name", f.Name)
				} else if contractChoice(f) || contractRows(f) {
					sel = wrapper
				} else if contractEditor(f) {
					sel = wrapper + " [data-asaka-editor]"
				}
				req := safeCondition(n.RequiredCond, f.Name)
				dis := safeCondition(n.DisabledCond, f.Name)
				cf := contractContractField{Sample: contractSampleValue(f), Name: f.Name, Label: f.Label, Type: f.Type, Selector: sel, Required: f.Required, VisibleWhen: cs, RequiredWhen: req, DisabledWhen: dis, Min: f.Min, Max: f.Max, Step: f.Step, Multiple: f.Multiple, Editable: contractEditable(f, n.DisabledCond), NotEditable: f.NotEditable, field: f, visible: shown, blocked: block != ""}
				for _, o := range f.Options {
					cf.Options = append(cf.Options, o.Value)
				}
				if f.OptionsResolver != nil && resourceForm {
					cf.OptionsFrom = "resolver"
				}
				if f.Type == "belongs_to" && f.AsyncSearch && resourceForm {
					cf.SearchEndpoint = base + "/_api/options/" + f.Name
					if len(f.Options) > 0 {
						o := f.Options[0]
						query := []rune(o.Label)
						if len(query) > 3 {
							query = query[:3]
						}
						cf.SearchSample = &contractSearchSample{string(query), o.Value, o.Label}
					}
				}
				cf.LiveUpdate = f.AfterStateUpdated != nil
				if f.Type == "custom" || f.Type == "file_upload" || contractRows(f) || resolverEmpty {
					cf.Sample = nil
				}
				if f.Type == "repeater" || f.Type == "builder" {
					cf.Children = contractChildUploads(f, requests)
					if len(cf.Children) > 0 {
						unsupported(f.Name, "nested_file_upload_browser")
					}
				}
				if (f.Type == "belongs_to" || f.Type == "file_upload") && !f.Disabled && !f.ReadOnly && !f.NotEditable {
					cf.Editable = true
				}
				if f.Type == "file_upload" {
					cf.Accept, cf.MaxSizeKB, cf.UploadFile = f.Accept, f.MaxSizeKB, contractUploadFile(f)
					cf.UploadRejectFile, cf.UploadOversizeFile = contractUploadRejectFile(f), contractUploadOversizeFile(f)
					if len(requests) > 0 {
						q := requests[0]
						if q.panel.uploadsExempt {
							cf.UploadGap = "uploads_disabled"
						} else {
							cf.UploadEndpoint = q.panel.Prefix + "/upload"
						}
					} else {
						cf.UploadGap = "upload_endpoint_unavailable"
					}
					if cf.UploadGap != "" {
						unsupported(f.Name, cf.UploadGap)
					}
				}
				if block == "" {
					cf.Reveal = append([]contractStep(nil), reveal...)
				} else {
					unsupported(f.Name, block)
				}
				if n.RequiredCond != nil && n.RequiredCond.Matches(initial) {
					f.Required = true
				}
				route.FieldValidation = append(route.FieldValidation, contractFieldChecks(t, f, shown, sel, n.DisabledCond))
				contract.Fields = append(contract.Fields, cf)
				reason := contractBrowserGap(f, initial[f.Name])
				if f.Type == "belongs_to" && f.AsyncSearch && !resourceForm {
					reason = ""
				}
				if reason != "" {
					unsupported(f.Name, reason)
				}
				if f.Type == "belongs_to" && f.AsyncSearch && !resourceForm {
					unsupported(f.Name, "belongs_to_async_search_no_endpoint")
				}
				if f.OptionsResolver != nil {
					if !resourceForm {
						unsupported(f.Name, "options_resolver_no_live_endpoint")
					} else if resolverEmpty {
						unsupported(f.Name, "options_resolver_empty_at_start")
					}
				}
				if f.AfterStateUpdated != nil {
					if !resourceForm {
						unsupported(f.Name, "after_state_updated_no_live_endpoint")
					} else if cf.Sample == nil {
						unsupported(f.Name, "after_state_updated_no_sample")
					}
				}
				continue
			}
			if n.Kind == "wizard" || n.Kind == "tabs" {
				key := contractLayoutKey(n)
				duplicate := counts[n.Kind+":"+key] > 1
				if duplicate {
					unsupported("", "duplicate_"+n.Kind+"_key")
				}
				layout := contractLayout{Key: key}
				wiz := contractWizard{Next: contractAttr("data-asaka-wizard", key) + " [data-asaka-wizard-next]", Previous: contractAttr("data-asaka-wizard", key) + " [data-asaka-wizard-previous]", Start: 1}
				first := -1
				rank := 0
				for j, child := range n.Children {
					if n.Kind == "tabs" && child.Kind != "tab" {
						continue
					}
					childShown := child.Visibility.Matches(initial)
					if childShown && first < 0 {
						first = j
					}
					var fs []Field
					collectSchemaFields(child.Children, &fs)
					names := []string{}
					for _, f := range fs {
						if f.Type != "hidden" {
							names = append(names, f.Name)
						}
					}
					childCS := append([]*Condition{}, cs...)
					if child.Visibility != nil {
						if c := safeCondition(child.Visibility, ""); c != nil {
							childCS = append(childCS, c)
						}
					}
					lc := contractLayoutChild{j, child.Label, names, childCS}
					rr := append([]contractStep{}, reveal...)
					if n.Kind == "wizard" {
						layout.Steps = append(layout.Steps, lc)
						if childShown {
							wiz.Steps = append(wiz.Steps, contractWizardStep{Selector: contractAttr("data-asaka-wizard", key) + " " + contractAttr("data-asaka-step", strconv.Itoa(j)), Label: child.Label, Fields: names})
							for k := 0; k < rank; k++ {
								rr = append(rr, contractStep{Action: "click", Selector: wiz.Next})
							}
							rank++
						} else {
							unsupported("", "conditional_wizard_step")
						}
					} else {
						layout.Tabs = append(layout.Tabs, lc)
						if j != first {
							rr = append(rr, contractStep{Action: "click", Selector: contractAttr("data-asaka-tabs", key) + " " + contractAttr("data-asaka-tab", strconv.Itoa(j))})
						}
					}
					childBlock := block
					if duplicate {
						childBlock = "duplicate_" + n.Kind + "_key"
					} else if !childShown {
						childBlock = "conditional_" + n.Kind + "_step"
					}
					walk([]SchemaNode{child}, cs, rr, shown && j == first, childBlock)
				}
				if n.Kind == "wizard" {
					contract.Wizards = append(contract.Wizards, layout)
					if !duplicate && block == "" && shown && len(wiz.Steps) > 0 {
						form.Wizards = append(form.Wizards, wiz)
					}
				} else {
					layout.initialIndex = first
					contract.Tabs = append(contract.Tabs, layout)
				}
				continue
			}
			walk(n.Children, cs, reveal, shown, block)
		}
	}
	walk(nodes, nil, nil, true, "")
	for _, a := range actions {
		if a.IsDisabled {
			continue
		}
		if a.URL != "" || a.URLFunc != nil || a.replicate {
			if a.URLFunc != nil {
				unsupported("", "action_url_func")
			}
			continue
		}
		form.Actions = append(form.Actions, contractFormAction{Selector: contractAttr("data-asaka-action", a.Name), Dialog: contractAttr("data-asaka-action-dialog", a.Name), Close: contractAttr("data-asaka-action-dialog", a.Name) + " [data-asaka-action-cancel]", Name: a.Name, Label: a.Label, Modal: true, CloseButton: true})
		ac := contractActionContract{Name: a.Name, Label: a.Label, Confirm: a.RequiresConfirmation || a.ConfirmMessage != "", FormFields: []contractContractField{}, Cancel: contractCancelContract{true, false, true}, Success: contractSuccessContract{true, true, true, true}}

		if len(a.Form) > 0 {
			actionRoute := contractRoute{Kind: "action:" + a.Name}
			actionRoute.addForm(t, a.Form, nil, nil, nil, requests...)
			ac.FormFields = actionRoute.AsakaForm.Fields
			contract.Unsupported = append(contract.Unsupported, actionRoute.AsakaForm.Unsupported...)
		}

		// Run, Visible, Disabled and Authorize were already applied for this request; their code is never exposed.
		contract.Actions = append(contract.Actions, ac)
	}
	form.Partial = len(contract.Unsupported) > 0
	route.Form = form
	route.AsakaForm = contract
	route.Hash = hashContractValue(struct {
		Base       string
		Validation []contractFieldValidation
		Form       *contractForm
		Asaka      *contractAsakaForm
	}{route.Hash, route.FieldValidation, form, contract})
}

func requestFormActions(r *web.Request, actions []Action) []Action {
	out := make([]Action, 0, len(actions))
	for _, a := range actions {
		var fs []Field
		collectSchemaFields(a.Form, &fs)
		rules := collectRules(r, nil, fs, nil)
		a.Form = filterSchemaNodes(a.Form, rules.field)
		out = append(out, a)
	}
	return out
}

func contractSampleValue(f Field) any {
	switch f.Type {
	case "belongs_to":
		if len(f.Options) > 0 {
			return f.Options[0].Value
		}
		return nil
	case "file_upload":
		return nil
	case "toggle", "checkbox":
		return false
	case "color":
		return "#336699"
	case "slider":
		f.Type = "number"
		return contractSample(f)
	case "datetime":
		return "2026-01-01T12:00"
	case "time":
		return "12:00"
	default:
		return contractSample(f)
	}
}

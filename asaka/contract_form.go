package asaka

import (
	"fmt"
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
	initial     map[string]any
	Contract    string                   `json:"contract"`
	Fields      []contractContractField  `json:"fields,omitempty"`
	Wizards     []contractLayout         `json:"wizards,omitempty"`
	Tabs        []contractLayout         `json:"tabs,omitempty"`
	Actions     []contractActionContract `json:"actions,omitempty"`
	Unsupported []contractUnsupported    `json:"unsupported,omitempty"`
}
type contractContractField struct {
	Name         string         `json:"name"`
	Label        string         `json:"label"`
	Type         string         `json:"type"`
	Selector     string         `json:"selector,omitempty"`
	Required     bool           `json:"required"`
	VisibleWhen  []*Condition   `json:"visible_when"`
	RequiredWhen *Condition     `json:"required_when"`
	DisabledWhen *Condition     `json:"disabled_when"`
	Options      []string       `json:"options,omitempty"`
	Min          *int64         `json:"min"`
	Max          *int64         `json:"max"`
	Step         *float64       `json:"step"`
	Multiple     bool           `json:"multiple"`
	Editable     bool           `json:"editable"`
	NotEditable  bool           `json:"not_editable"`
	Reveal       []contractStep `json:"reveal,omitempty"`
	field        Field
	visible      bool
	blocked      bool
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
	}
	return false
}
func contractText(f Field) bool {
	return f.Type == "text" || f.Type == "email" || f.Type == "textarea" || f.Type == "url" || f.Type == "tel"
}
func contractEditable(f Field, disabled *Condition) bool {
	return (f.Type == "text" || f.Type == "email" || f.Type == "number" || f.Type == "textarea") && !f.Disabled && !f.ReadOnly && !f.NotEditable && disabled == nil
}
func contractSample(f Field) string {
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

func (route *contractRoute) addForm(t translator, nodes []SchemaNode, fields []Field, state map[string]any, actions []Action) {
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
	contract := &contractAsakaForm{Contract: "asaka-form/1", initial: initial}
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
				if contractNative(f) {
					sel = contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name) + " " + contractAttr("name", f.Name)
				}
				req := safeCondition(n.RequiredCond, f.Name)
				dis := safeCondition(n.DisabledCond, f.Name)
				cf := contractContractField{Name: f.Name, Label: f.Label, Type: f.Type, Selector: sel, Required: f.Required, VisibleWhen: cs, RequiredWhen: req, DisabledWhen: dis, Min: f.Min, Max: f.Max, Step: f.Step, Multiple: f.Multiple, Editable: contractEditable(f, n.DisabledCond), NotEditable: f.NotEditable, field: f, visible: shown, blocked: block != ""}
				if f.Type != "belongs_to" && f.OptionsResolver == nil {
					for _, o := range f.Options {
						cf.Options = append(cf.Options, o.Value)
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
				for _, x := range []struct {
					yes    bool
					reason string
				}{{f.Type == "repeater", "repeater"}, {f.Type == "builder", "builder"}, {f.Type == "key_value", "key_value"}, {f.Type == "rich_editor", "rich_editor"}, {f.Type == "markdown_editor", "markdown_editor"}, {f.Type == "code_editor", "code_editor"}, {f.Type == "file_upload", "file_upload"}, {f.Type == "custom", "custom"}, {f.Type == "select" && f.Searchable, "searchable_select"}, {f.Type == "select" && f.Multiple, "multiple_select"}, {f.Type == "belongs_to", "belongs_to"}, {f.OptionsResolver != nil, "options_resolver"}, {f.AfterStateUpdated != nil, "after_state_updated"}} {
					if x.yes {
						unsupported(f.Name, x.reason)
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
			actionRoute.addForm(t, a.Form, nil, nil, nil)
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

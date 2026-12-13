package asaka

import (
	"encoding/json"
	"fmt"
	"strings"
)

func contractJS(v any) string { b, _ := json.Marshal(v); return string(b) }
func (route contractRoute) formScenarios() []contractRoute {
	if route.AsakaForm == nil {
		return nil
	}
	var out []contractRoute
	choiceState := map[string][]string{}
	emit := func(kind, target string, steps []contractStep) {
		out = append(out, contractRoute{Name: route.Name + "-" + kind + "-" + target, Path: route.Path, Kind: "form_scenario", Resource: route.Resource, Hash: hashContractValue(struct {
			Base  string
			Steps []contractStep
		}{route.Hash, steps}), Steps: steps})
		choiceState = map[string][]string{}
	}
	fields := route.AsakaForm.Fields
	scope := "record"
	if route.Kind == "page" {
		scope = "page"
	}
	var first *contractContractField
	for i := range fields {
		if contractEditable(fields[i].field, fields[i].DisabledWhen) && fields[i].visible && !fields[i].blocked {
			first = &fields[i]
			break
		}
	}
	find := func(name string) *contractContractField {
		for i := range fields {
			if fields[i].Name == name {
				return &fields[i]
			}
		}
		return nil
	}
	values := func(c *Condition) (*contractContractField, string, string, bool) {
		if c == nil {
			return nil, "", "", false
		}
		f := find(c.Field)
		if f == nil || !f.visible || f.blocked || f.Selector == "" || f.field.Disabled || f.field.ReadOnly || f.NotEditable || f.DisabledWhen != nil || f.field.OptionsResolver != nil || f.field.AfterStateUpdated != nil {
			return nil, "", "", false
		}
		if !f.Editable && !contractChoice(f.field) {
			return nil, "", "", false
		}
		candidates := []string{c.Value, "Example", "", "0", "1", "false", "true", "other"}
		candidates = append(candidates, c.Values...)
		if f.Type == "number" {
			if n, ok := parseNumericValue(c.Value); ok {
				candidates = append(candidates, fmt.Sprint(n-1), fmt.Sprint(n+1))
			}
		}
		if f.Type == "select" {
			candidates = f.Options
		}
		var yes, no string
		hasYes, hasNo := false, false
		for _, v := range candidates {
			if f.Type == "number" && v != "" {
				if _, ok := parseNumericValue(v); !ok {
					continue
				}
			}
			state := map[string]any{c.Field: v}
			if c.Matches(state) {
				yes = v
				hasYes = true
			} else {
				no = v
				hasNo = true
			}
		}
		return f, yes, no, hasYes && hasNo
	}
	set := func(f *contractContractField, v string) []contractStep {
		if f.Type != "select" && f.Type != "belongs_to" {
			return []contractStep{{Action: "fill", Selector: f.Selector, Value: v}}
		}
		if !f.field.Searchable && !f.Multiple {
			return []contractStep{{Action: "select", Selector: f.Selector, Value: v}}
		}
		wrapper := contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name)
		var steps []contractStep
		if f.Multiple {
			selected, ok := choiceState[f.Name]
			if !ok {
				selected = contractChoiceValues(route.AsakaForm.initial[f.Name])
			}
			for _, value := range selected {
				steps = append(steps, contractStep{Action: "click", Selector: wrapper + " " + contractAttr("data-asaka-remove-value", value)})
			}
			choiceState[f.Name] = []string{v}
		}
		steps = append(steps, contractStep{Action: "click", Selector: wrapper + " [data-asaka-trigger]"})
		if f.OptionsFrom == "resolver" {
			steps = append(steps, contractStep{Action: "wait_visible", Selector: wrapper + " " + contractAttr("data-asaka-option", v)})
		}
		steps = append(steps, contractStep{Action: "click", Selector: wrapper + " " + contractAttr("data-asaka-option", v)})
		if f.Multiple {
			steps = append(steps, contractStep{Action: "click", Selector: wrapper + " [data-asaka-trigger]"})
		}
		return steps
	}
	reverse := func(f contractContractField) ([]contractStep, bool) {
		var steps []contractStep
		for i := len(f.Reveal) - 1; i >= 0; i-- {
			s := f.Reveal[i]
			if strings.Contains(s.Selector, "data-asaka-tab=") {
				pos := strings.LastIndex(s.Selector, `[data-asaka-tab=`)
				initial := 0
				for _, tabs := range route.AsakaForm.Tabs {
					if s.Selector[:pos] == contractAttr("data-asaka-tabs", tabs.Key)+" " {
						initial = tabs.initialIndex
						break
					}
				}
				steps = append(steps, contractStep{Action: "click", Selector: s.Selector[:pos] + contractAttr("data-asaka-tab", fmt.Sprint(initial))})
			} else if strings.Contains(s.Selector, "data-asaka-wizard-next") {
				steps = append(steps, contractStep{Action: "click", Selector: strings.ReplaceAll(s.Selector, "data-asaka-wizard-next", "data-asaka-wizard-previous")})
			} else {
				return nil, false
			}
		}
		return steps, true
	}
	var permission []contractStep
	names := []string{}
	for _, f := range fields {
		names = append(names, f.Name)
		if f.NotEditable && !f.blocked {
			permission = append(permission, f.Reveal...)
			selector := f.Selector
			if selector == "" || !contractNative(f.field) {
				selector = contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name) + " > fieldset"
			}
			permission = append(permission, contractStep{Action: "assert_disabled", Selector: selector})
			if back, ok := reverse(f); ok {
				permission = append(permission, back...)
			}
		}
		if f.blocked {
			continue
		}
		choiceState = map[string][]string{}
		state := map[string]any{}
		for key, value := range route.AsakaForm.initial {
			state[key] = value
		}
		var prepareField []contractStep
		canReveal := true
		for _, condition := range f.VisibleWhen {
			if condition.Matches(state) {
				continue
			}
			driver, value, _, ok := values(condition)
			if !ok || driver.Name == f.Name {
				canReveal = false
				break
			}
			prepareField = append(prepareField, set(driver, value)...)
			state[driver.Name] = value
		}
		wrapper := contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name)
		emitField := func(kind string, steps []contractStep) {
			emit(kind, f.Name, steps)
			out[len(out)-1].Name = route.Name + "-" + f.Name + "-" + kind
		}
		if f.Type == "custom" && canReveal {
			steps := append(append([]contractStep{}, prepareField...), f.Reveal...)
			steps = append(steps, contractStep{Action: "wait_visible", Selector: wrapper}, contractStep{Action: "assert_eval", Value: "document.querySelector(" + contractJS(wrapper) + ")?.textContent.trim().length>0 && !document.querySelector('[data-asaka-custom-missing]')"})
			emitField("renders", steps)
		}
		if f.SearchSample != nil && canReveal && !f.NotEditable && !f.field.Disabled && !f.field.ReadOnly && f.DisabledWhen == nil {
			option := wrapper + " " + contractAttr("data-asaka-search-option", f.SearchSample.Value)
			steps := append(append([]contractStep{}, prepareField...), f.Reveal...)
			steps = append(steps, contractStep{Action: "click", Selector: wrapper + " [data-asaka-trigger]"}, contractStep{Action: "fill", Selector: wrapper + " [data-asaka-search]", Value: f.SearchSample.Query}, contractStep{Action: "wait_visible", Selector: option}, contractStep{Action: "click", Selector: option}, contractStep{Action: "assert_eval", Value: "document.querySelector(" + contractJS(wrapper) + ")?.getAttribute('data-asaka-value')===" + contractJS(f.SearchSample.Value)})
			emitField("search", steps)
		}
		if f.LiveUpdate && route.AsakaForm.LiveEndpoint != "" && f.Sample != nil && canReveal && !f.NotEditable && !f.field.Disabled && !f.field.ReadOnly && f.DisabledWhen == nil && (contractNative(f.field) || contractChoice(f.field) || contractEditor(f.field)) {
			steps := append(append([]contractStep{}, prepareField...), f.Reveal...)
			if (contractNative(f.field) || contractEditor(f.field)) && f.Type != "select" && f.Type != "belongs_to" {
				clear := ""
				if fmt.Sprint(f.Sample) == "" {
					clear = "x"
				}
				steps = append(steps, contractStep{Action: "fill", Selector: f.Selector, Value: clear})
			}
			steps = append(steps, set(&f, fmt.Sprint(f.Sample))...)
			form := contractJS(contractAttr("data-asaka-form", scope))
			steps = append(steps, contractStep{Action: "wait_fn", Value: "Number(document.querySelector(" + form + ")?.getAttribute('data-asaka-live'))>=1"}, contractStep{Action: "assert_eval", Value: "!document.querySelector(" + form + ")?.hasAttribute('data-asaka-live-error')"})
			emitField("live", steps)
		}
		if !f.field.Disabled && !f.field.ReadOnly && !f.NotEditable && f.DisabledWhen == nil && contractBrowserGap(f.field, route.AsakaForm.initial[f.Name]) == "" && canReveal && contractConditionsMatch(f.VisibleWhen, state) {
			steps := append(prepareField, f.Reveal...)
			wrapper := contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name)
			switch {
			case f.Type == "file_upload" && f.UploadFile != nil && f.UploadEndpoint != "":
				existing := []string{}
				if f.Multiple {
					existing = append(existing, contractChoiceValues(route.AsakaForm.initial[f.Name])...)
				} else if value := route.AsakaForm.initial[f.Name]; value != nil && fmt.Sprint(value) != "" {
					existing = append(existing, fmt.Sprint(value))
				}
				uploaded := "Array.from(document.querySelectorAll(" + contractJS(wrapper+" [data-asaka-uploaded-file]") + ")).some(el=>!" + contractJS(existing) + ".includes(el.getAttribute('data-asaka-uploaded-file')))"
				steps = append(steps, contractStep{Action: "upload", Selector: wrapper + " [data-asaka-file-input]", File: f.UploadFile}, contractStep{Action: "wait_fn", Value: uploaded})
				emit("upload", f.Name, steps)
			case contractChoice(f.field):
				value := f.Options[0]
				if f.OptionsFrom == "resolver" {
					selector := wrapper + " " + contractAttr("data-asaka-option", value)
					if contractNative(f.field) {
						selector = f.Selector + " option[value=" + contractJS(value) + "]"
					}
					if !contractNative(f.field) {
						selector = wrapper + " [data-asaka-trigger]"
					}
					steps = append(steps, contractStep{Action: "wait_fn", Value: "document.querySelector(" + contractJS(selector) + ")!==null"})
				}
				steps = append(steps, set(&f, value)...)
				selected := "document.querySelector(" + contractJS(wrapper) + ")?.getAttribute('data-asaka-value')"
				if f.Multiple {
					steps = append(steps, contractStep{Action: "wait_fn", Value: selected + "===" + contractJS(contractJS([]string{value}))})
					if len(f.Options) > 1 {
						steps = append(steps, contractStep{Action: "click", Selector: wrapper + " [data-asaka-trigger]"}, contractStep{Action: "click", Selector: wrapper + " " + contractAttr("data-asaka-option", f.Options[1])}, contractStep{Action: "click", Selector: wrapper + " [data-asaka-trigger]"})
						steps = append(steps, contractStep{Action: "wait_fn", Value: selected + "===" + contractJS(contractJS([]string{value, f.Options[1]}))})
						steps = append(steps, contractStep{Action: "click", Selector: wrapper + " " + contractAttr("data-asaka-remove-value", value)}, contractStep{Action: "wait_fn", Value: selected + "===" + contractJS(contractJS([]string{f.Options[1]}))})
					}
				} else {
					steps = append(steps, contractStep{Action: "wait_fn", Value: selected + "===" + contractJS(value)})
				}
				emit("choose", f.Name, steps)
			case contractRows(f.field):
				count := contractRowCount(f.field, route.AsakaForm.initial[f.Name])
				rows := wrapper + " [data-asaka-row]"
				row := wrapper + " " + contractAttr("data-asaka-row", fmt.Sprint(count))
				expr := "document.querySelectorAll(" + contractJS(rows) + ").length==="
				steps = append(steps, contractStep{Action: "wait_fn", Value: expr + fmt.Sprint(count)}, contractStep{Action: "click", Selector: wrapper + " [data-asaka-add-row]"}, contractStep{Action: "wait_fn", Value: expr + fmt.Sprint(count+1)})
				plain := f.field.SubFields
				if f.Type == "builder" {
					plain = f.field.Blocks[0].Fields
				}
				input := ""
				if f.Type == "key_value" {
					input = row + ` input[type="text"]`
				} else {
					for i, sub := range plain {
						if sub.Type == "text" || sub.Type == "email" || sub.Type == "number" || sub.Type == "date" {
							input = row + " > :last-child > :nth-child(" + fmt.Sprint(i+1) + ") input"
							if f.Type == "repeater" && f.field.Compact {
								input = row + " > td:nth-child(" + fmt.Sprint(i+2) + ") input"
							}
							steps = append(steps, contractStep{Action: "fill", Selector: input, Value: contractSample(sub)}, contractStep{Action: "assert_value", Selector: input, Value: contractSample(sub)})
							break
						}
					}
				}
				if f.Type == "key_value" {
					steps = append(steps, contractStep{Action: "fill", Selector: input, Value: "Example"}, contractStep{Action: "assert_value", Selector: input, Value: "Example"})
				}
				steps = append(steps, contractStep{Action: "click", Selector: row + " [data-asaka-remove-row]"}, contractStep{Action: "wait_fn", Value: expr + fmt.Sprint(count)})
				emit("rows", f.Name, steps)
			case contractEditor(f.field):
				value := contractSample(f.field)
				property := "value"
				if f.Type == "rich_editor" {
					property = "textContent"
				}
				steps = append(steps, contractStep{Action: "fill", Selector: f.Selector, Value: value}, contractStep{Action: "wait_fn", Value: "document.querySelector(" + contractJS(f.Selector) + ")?." + property + "===" + contractJS(value)})
				emit("edit", f.Name, steps)
			}
		}
		choiceState = map[string][]string{}
		if len(f.VisibleWhen) > 0 {
			c := f.VisibleWhen[0]
			control, yes, no, ok := values(c)
			prepare := []contractStep{}
			state := map[string]any{}
			for key, value := range route.AsakaForm.initial {
				state[key] = value
			}
			for _, condition := range f.VisibleWhen {
				driver, value, _, canSet := values(condition)
				if !canSet || driver.Name == f.Name {
					ok = false
					break
				}
				state[driver.Name] = value
				prepare = append(prepare, set(driver, value)...)
			}
			if ok {
				state[control.Name] = yes
				for _, condition := range f.VisibleWhen {
					if !condition.Matches(state) {
						ok = false
					}
				}
			}
			if ok && control.Name != f.Name {
				back, canReturn := reverse(f)
				if canReturn {
					target := contractAttr("data-asaka-form", scope) + " " + contractAttr("data-asaka-field", f.Name)
					steps := append(prepare, set(control, yes)...)
					steps = append(steps, f.Reveal...)
					steps = append(steps, contractStep{Action: "wait_visible", Selector: target})
					if f.Editable && contractNative(f.field) {
						steps = append(steps, contractStep{Action: "fill", Selector: f.Selector, Value: contractSample(f.field)})
					}
					steps = append(steps, back...)
					steps = append(steps, set(control, no)...)
					steps = append(steps, f.Reveal...)
					steps = append(steps, contractStep{Action: "wait_hidden", Selector: target})
					steps = append(steps, back...)
					steps = append(steps, set(control, yes)...)
					steps = append(steps, f.Reveal...)
					steps = append(steps, contractStep{Action: "wait_visible", Selector: target})
					if f.Editable && contractNative(f.field) {
						steps = append(steps, contractStep{Action: "assert_value", Selector: f.Selector, Value: contractSample(f.field)})
					}
					emit("visible", f.Name, steps)
				}
			}
		}

		choiceState = map[string][]string{}
		if f.RequiredWhen != nil && !f.Required && contractNative(f.field) {
			control, yes, no, ok := values(f.RequiredWhen)
			if ok {
				state := map[string]any{}
				for key, value := range route.AsakaForm.initial {
					state[key] = value
				}
				for _, value := range []string{yes, no} {
					state[control.Name] = value
					for _, condition := range f.VisibleWhen {
						if !condition.Matches(state) {
							ok = false
						}
					}
				}
			}
			back, canReturn := reverse(f)
			if ok && canReturn {
				expr := "document.querySelector(" + contractJS(f.Selector) + ")?.required==="
				steps := set(control, yes)
				steps = append(steps, f.Reveal...)
				steps = append(steps, contractStep{Action: "wait_fn", Value: expr + "true"})
				steps = append(steps, back...)
				steps = append(steps, set(control, no)...)
				steps = append(steps, f.Reveal...)
				steps = append(steps, contractStep{Action: "wait_fn", Value: expr + "false"})
				emit("required", f.Name, steps)
			}
		}

	}
	onlyAllowed := contractStep{Action: "assert_eval", Value: `Array.from(document.querySelectorAll(` + contractJS(contractAttr("data-asaka-form", scope)+` [data-asaka-field]`) + `)).every(el=>` + contractJS(names) + `.includes(el.getAttribute('data-asaka-field')))`}
	permission = append(permission, onlyAllowed)
	// Inactive tabs and later wizard steps are not in the DOM until opened, so each is opened and checked too.
	checked := map[string]bool{}
	for _, f := range fields {
		if f.blocked || len(f.Reveal) == 0 {
			continue
		}
		key, _ := json.Marshal(f.Reveal)
		if checked[string(key)] {
			continue
		}
		back, ok := reverse(f)
		if !ok {
			continue
		}
		checked[string(key)] = true
		permission = append(permission, f.Reveal...)
		permission = append(permission, onlyAllowed)
		permission = append(permission, back...)
	}
	emit("permission", "fields", permission)
	for _, w := range route.Form.Wizards {
		if len(w.Steps) < 2 {
			continue
		}
		for _, name := range w.Steps[0].Fields {
			f := find(name)
			if f == nil || !f.Editable || !contractNative(f.field) || !f.visible || f.blocked {
				continue
			}
			value := contractSample(f.field)
			steps := []contractStep{{Action: "fill", Selector: f.Selector, Value: value}, {Action: "click", Selector: w.Next}, {Action: "wait_visible", Selector: w.Steps[1].Selector}, {Action: "click", Selector: w.Previous}, {Action: "wait_visible", Selector: w.Steps[0].Selector}, {Action: "assert_value", Selector: f.Selector, Value: value}}
			key := strings.TrimSuffix(strings.TrimPrefix(w.Next, `[data-asaka-wizard="`), `"] [data-asaka-wizard-next]`)
			emit("wizard", key+"-return", steps)
			break
		}
	}
	if first != nil {
		for i, a := range route.Form.Actions {
			value := contractSample(first.field)
			steps := []contractStep{{Action: "fill", Selector: first.Selector, Value: value}, {Action: "scroll", Value: "top"}, {Action: "click", Selector: a.Selector}, {Action: "wait_visible", Selector: a.Dialog}}
			if i < len(route.AsakaForm.Actions) {
				for _, f := range route.AsakaForm.Actions[i].FormFields {
					if contractEditable(f.field, f.DisabledWhen) && f.visible && !f.blocked && f.Selector != "" {
						steps = append(steps, contractStep{Action: "fill", Selector: f.Selector, Value: contractSample(f.field)})
						break
					}
				}
			}
			steps = append(steps, contractStep{Action: "click", Selector: a.Close}, contractStep{Action: "wait_hidden", Selector: a.Dialog}, contractStep{Action: "assert_value", Selector: first.Selector, Value: value})
			emit("action", a.Name+"-cancel", steps)
		}
	}
	return out
}

func contractConditionsMatch(conditions []*Condition, state map[string]any) bool {
	for _, condition := range conditions {
		if !condition.Matches(state) {
			return false
		}
	}
	return true
}

func contractChoiceValues(initial any) []string {
	data, _ := json.Marshal(initial)
	if text, ok := initial.(string); ok {
		text = strings.TrimSpace(text)
		if !strings.HasPrefix(text, "[") {
			data, _ = json.Marshal(strings.Split(text, ","))
		} else {
			data = []byte(text)
		}
	}
	var values []any
	if json.Unmarshal(data, &values) != nil {
		return nil
	}
	var selected []string
	for _, value := range values {
		if value != nil {
			if text := strings.TrimSpace(fmt.Sprint(value)); text != "" {
				selected = append(selected, text)
			}
		}
	}
	return selected
}

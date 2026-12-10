package asaka

import (
	"encoding/json"
	"fmt"
	"strings"
)

func loupeJS(v any) string { b, _ := json.Marshal(v); return string(b) }
func (route loupeRoute) formScenarios() []loupeRoute {
	if route.AsakaForm == nil {
		return nil
	}
	var out []loupeRoute
	emit := func(kind, target string, steps []loupeStep) {
		out = append(out, loupeRoute{Name: route.Name + "-" + kind + "-" + target, Path: route.Path, Kind: "form_scenario", Resource: route.Resource, Hash: hashLoupeValue(struct {
			Base  string
			Steps []loupeStep
		}{route.Hash, steps}), Steps: steps})
	}
	fields := route.AsakaForm.Fields
	scope := "record"
	if route.Kind == "page" {
		scope = "page"
	}
	var first *loupeContractField
	for i := range fields {
		if fields[i].Editable && fields[i].visible && !fields[i].blocked {
			first = &fields[i]
			break
		}
	}
	find := func(name string) *loupeContractField {
		for i := range fields {
			if fields[i].Name == name {
				return &fields[i]
			}
		}
		return nil
	}
	values := func(c *Condition) (*loupeContractField, string, string, bool) {
		if c == nil {
			return nil, "", "", false
		}
		f := find(c.Field)
		if f == nil || !f.visible || f.blocked || f.Selector == "" || f.field.Disabled || f.field.ReadOnly || f.NotEditable || f.DisabledWhen != nil || f.field.OptionsResolver != nil {
			return nil, "", "", false
		}
		if !f.Editable && !(f.Type == "select" && !f.field.Searchable && !f.Multiple) {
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
	set := func(f *loupeContractField, v string) loupeStep {
		action := "fill"
		if f.Type == "select" {
			action = "select"
		}
		return loupeStep{Action: action, Selector: f.Selector, Value: v}
	}
	reverse := func(f loupeContractField) ([]loupeStep, bool) {
		var steps []loupeStep
		for i := len(f.Reveal) - 1; i >= 0; i-- {
			s := f.Reveal[i]
			if strings.Contains(s.Selector, "data-asaka-tab=") {
				pos := strings.LastIndex(s.Selector, `[data-asaka-tab=`)
				initial := 0
				for _, tabs := range route.AsakaForm.Tabs {
					if s.Selector[:pos] == loupeAttr("data-asaka-tabs", tabs.Key)+" " {
						initial = tabs.initialIndex
						break
					}
				}
				steps = append(steps, loupeStep{Action: "click", Selector: s.Selector[:pos] + loupeAttr("data-asaka-tab", fmt.Sprint(initial))})
			} else if strings.Contains(s.Selector, "data-asaka-wizard-next") {
				steps = append(steps, loupeStep{Action: "click", Selector: strings.ReplaceAll(s.Selector, "data-asaka-wizard-next", "data-asaka-wizard-previous")})
			} else {
				return nil, false
			}
		}
		return steps, true
	}
	var permission []loupeStep
	names := []string{}
	for _, f := range fields {
		names = append(names, f.Name)
		if f.NotEditable && !f.blocked {
			permission = append(permission, f.Reveal...)
			selector := f.Selector
			if selector == "" {
				selector = loupeAttr("data-asaka-form", scope) + " " + loupeAttr("data-asaka-field", f.Name) + " > fieldset"
			}
			permission = append(permission, loupeStep{Action: "assert_disabled", Selector: selector})
			if back, ok := reverse(f); ok {
				permission = append(permission, back...)
			}
		}
		if f.blocked {
			continue
		}
		if len(f.VisibleWhen) > 0 {
			c := f.VisibleWhen[0]
			control, yes, no, ok := values(c)
			prepare := []loupeStep{}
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
				prepare = append(prepare, set(driver, value))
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
					target := loupeAttr("data-asaka-form", scope) + " " + loupeAttr("data-asaka-field", f.Name)
					steps := append(prepare, set(control, yes))
					steps = append(steps, f.Reveal...)
					steps = append(steps, loupeStep{Action: "wait_visible", Selector: target})
					if f.Editable {
						steps = append(steps, loupeStep{Action: "fill", Selector: f.Selector, Value: loupeSample(f.field)})
					}
					steps = append(steps, back...)
					steps = append(steps, set(control, no))
					steps = append(steps, f.Reveal...)
					steps = append(steps, loupeStep{Action: "wait_hidden", Selector: target})
					steps = append(steps, back...)
					steps = append(steps, set(control, yes))
					steps = append(steps, f.Reveal...)
					steps = append(steps, loupeStep{Action: "wait_visible", Selector: target})
					if f.Editable {
						steps = append(steps, loupeStep{Action: "assert_value", Selector: f.Selector, Value: loupeSample(f.field)})
					}
					emit("visible", f.Name, steps)
				}
			}
		}

		if f.RequiredWhen != nil && !f.Required && f.Selector != "" {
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
				expr := "document.querySelector(" + loupeJS(f.Selector) + ")?.required==="
				steps := []loupeStep{set(control, yes)}
				steps = append(steps, f.Reveal...)
				steps = append(steps, loupeStep{Action: "wait_fn", Value: expr + "true"})
				steps = append(steps, back...)
				steps = append(steps, set(control, no))
				steps = append(steps, f.Reveal...)
				steps = append(steps, loupeStep{Action: "wait_fn", Value: expr + "false"})
				emit("required", f.Name, steps)
			}
		}

	}
	onlyAllowed := loupeStep{Action: "assert_eval", Value: `Array.from(document.querySelectorAll(` + loupeJS(loupeAttr("data-asaka-form", scope)+` [data-asaka-field]`) + `)).every(el=>` + loupeJS(names) + `.includes(el.getAttribute('data-asaka-field')))`}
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
			if f == nil || !f.Editable || !f.visible || f.blocked {
				continue
			}
			value := loupeSample(f.field)
			steps := []loupeStep{{Action: "fill", Selector: f.Selector, Value: value}, {Action: "click", Selector: w.Next}, {Action: "wait_visible", Selector: w.Steps[1].Selector}, {Action: "click", Selector: w.Previous}, {Action: "wait_visible", Selector: w.Steps[0].Selector}, {Action: "assert_value", Selector: f.Selector, Value: value}}
			key := strings.TrimSuffix(strings.TrimPrefix(w.Next, `[data-asaka-wizard="`), `"] [data-asaka-wizard-next]`)
			emit("wizard", key+"-return", steps)
			break
		}
	}
	if first != nil {
		for i, a := range route.Form.Actions {
			value := loupeSample(first.field)
			steps := []loupeStep{{Action: "fill", Selector: first.Selector, Value: value}, {Action: "scroll", Value: "top"}, {Action: "click", Selector: a.Selector}, {Action: "wait_visible", Selector: a.Dialog}}
			if i < len(route.AsakaForm.Actions) {
				for _, f := range route.AsakaForm.Actions[i].FormFields {
					if f.Editable && f.visible && !f.blocked && f.Selector != "" {
						steps = append(steps, loupeStep{Action: "fill", Selector: f.Selector, Value: loupeSample(f.field)})
						break
					}
				}
			}
			steps = append(steps, loupeStep{Action: "click", Selector: a.Close}, loupeStep{Action: "wait_hidden", Selector: a.Dialog}, loupeStep{Action: "assert_value", Selector: first.Selector, Value: value})
			emit("action", a.Name+"-cancel", steps)
		}
	}
	return out
}

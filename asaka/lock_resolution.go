package asaka

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/web"
)

// LockResolutionError is returned when reactive protection rules (hidden_when,
// visible_when, disabled_expr, disabled_when) cannot be deterministically resolved
// — for example due to a circular dependency or a hidden controlling field.
type LockResolutionError struct {
	Reason  string   `json:"reason"` // "circular_dependency" | "hidden_controller"
	Fields  []string `json:"fields"`
	Message string   `json:"message"`
}

func (e *LockResolutionError) Error() string {
	return e.Message
}

// Response converts a LockResolutionError into a 422 JSON response matching the Asaka contract.
func (e *LockResolutionError) Response() *web.Response {
	return web.JSON(map[string]any{
		"code":   "lock_resolution",
		"reason": e.Reason,
		"fields": e.Fields,
		"errors": map[string]string{
			"_form": e.Message,
		},
	}).WithStatus(http.StatusUnprocessableEntity)
}

// ResolvedSchemaState holds the server-evaluated visibility, disabled, required,
// and label state of every field in a schema after lock resolution.
type ResolvedSchemaState struct {
	Hidden           map[string]bool
	Disabled         map[string]bool
	Required         map[string]bool
	Labels           map[string]string
	EffectiveState   map[string]any
	SanitizedPayload map[string]any
	Fields           []Field
}

type schemaFieldRules struct {
	field           Field
	staticHidden    bool
	staticDisabled  bool
	visibilityConds []*Condition
	hiddenExprs     []*Expression
	disabledConds   []*Condition
	disabledExprs   []*Expression
	requiredConds   []*Condition
	requiredExprs   []*Expression
	labelExpr       *Expression
	protectionDeps  []string
}

func collectSchemaFieldRules(nodes []SchemaNode, screen string) []schemaFieldRules {
	var out []schemaFieldRules
	var walk func(
		nodes []SchemaNode,
		visConds []*Condition,
		hidExprs []*Expression,
		disConds []*Condition,
		disExprs []*Expression,
	)
	walk = func(
		nodes []SchemaNode,
		visConds []*Condition,
		hidExprs []*Expression,
		disConds []*Condition,
		disExprs []*Expression,
	) {
		for _, n := range nodes {
			vc := visConds
			if n.Visibility != nil {
				vc = append(slices.Clone(vc), n.Visibility)
			}
			he := hidExprs
			if n.HiddenWhenExpr != nil {
				he = append(slices.Clone(he), n.HiddenWhenExpr)
			}
			dc := disConds
			if n.DisabledCond != nil {
				dc = append(slices.Clone(dc), n.DisabledCond)
			}
			de := disExprs
			if n.DisabledExpr != nil {
				de = append(slices.Clone(de), n.DisabledExpr)
			}

			if n.Kind == "field" && n.Field != nil {
				f := *n.Field
				fhe := he
				if f.HiddenWhenExpr != nil && f.HiddenWhenExpr != n.HiddenWhenExpr {
					fhe = append(slices.Clone(fhe), f.HiddenWhenExpr)
				}
				fde := de
				if f.DisabledExpr != nil && f.DisabledExpr != n.DisabledExpr {
					fde = append(slices.Clone(fde), f.DisabledExpr)
				}
				var reqConds []*Condition
				if n.RequiredCond != nil {
					reqConds = append(reqConds, n.RequiredCond)
				}
				var reqExprs []*Expression
				if n.RequiredExpr != nil {
					reqExprs = append(reqExprs, n.RequiredExpr)
				}
				if f.RequiredExpr != nil && f.RequiredExpr != n.RequiredExpr {
					reqExprs = append(reqExprs, f.RequiredExpr)
				}
				lblExpr := n.LabelExpr
				if lblExpr == nil {
					lblExpr = f.LabelExpr
				}

				depSet := map[string]bool{}
				for _, c := range vc {
					if c.Field != "" {
						depSet[c.Field] = true
					}
				}
				for _, e := range fhe {
					for _, d := range e.Dependencies() {
						depSet[d] = true
					}
				}
				for _, c := range dc {
					if c.Field != "" {
						depSet[c.Field] = true
					}
				}
				for _, e := range fde {
					for _, d := range e.Dependencies() {
						depSet[d] = true
					}
				}
				deps := make([]string, 0, len(depSet))
				for d := range depSet {
					deps = append(deps, d)
				}
				slices.Sort(deps)

				out = append(out, schemaFieldRules{
					field:           f,
					staticHidden:    screen != "" && f.HiddenOn == screen,
					staticDisabled:  f.Disabled || f.ReadOnly || f.NotEditable,
					visibilityConds: vc,
					hiddenExprs:     fhe,
					disabledConds:   dc,
					disabledExprs:   fde,
					requiredConds:   reqConds,
					requiredExprs:   reqExprs,
					labelExpr:       lblExpr,
					protectionDeps:  deps,
				})
			}

			if len(n.Children) > 0 {
				walk(n.Children, vc, he, dc, de)
			}
		}
	}
	walk(nodes, nil, nil, nil, nil)
	return out
}

// ResolveSchemaLocks evaluates reactive visibility, disabled, required, and label
// rules in topological dependency order. It rejects circular protection dependencies
// and protection rules that depend on a hidden controlling field with a
// LockResolutionError (422), and strips hidden/disabled fields from SanitizedPayload.
func ResolveSchemaLocks(
	nodes []SchemaNode,
	submitted map[string]any,
	baseline map[string]any,
	hiddenByPolicy map[string]bool,
	screen string,
) (*ResolvedSchemaState, *LockResolutionError) {
	rules := collectSchemaFieldRules(nodes, screen)
	byName := make(map[string]*schemaFieldRules, len(rules))
	orderNames := make([]string, 0, len(rules))
	for i := range rules {
		name := rules[i].field.Name
		if _, exists := byName[name]; !exists {
			byName[name] = &rules[i]
			orderNames = append(orderNames, name)
		}
	}

	// 1. Cycle detection + topological ordering over protection dependencies.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(byName))
	var topo []string
	var stack []string

	var dfs func(name string) *LockResolutionError
	dfs = func(name string) *LockResolutionError {
		color[name] = visiting
		stack = append(stack, name)
		r := byName[name]
		for _, dep := range r.protectionDeps {
			if _, inSchema := byName[dep]; !inSchema {
				continue
			}
			switch color[dep] {
			case visiting:
				idx := slices.Index(stack, dep)
				cycle := slices.Clone(stack[idx:])
				return &LockResolutionError{
					Reason:  "circular_dependency",
					Fields:  cycle,
					Message: fmt.Sprintf("Cannot resolve field protection rules: circular dependency involving %s.", strings.Join(cycle, ", ")),
				}
			case unvisited:
				if err := dfs(dep); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[name] = visited
		topo = append(topo, name)
		return nil
	}

	for _, name := range orderNames {
		if color[name] == unvisited {
			if err := dfs(name); err != nil {
				return nil, err
			}
		}
	}

	// 2. Seed effective state from non-schema submitted keys, authoritative baseline, and field defaults.
	effective := make(map[string]any, len(baseline)+len(submitted)+len(rules))
	for k, v := range submitted {
		if _, inSchema := byName[k]; !inSchema && !hiddenByPolicy[k] {
			effective[k] = v
		}
	}
	for k, v := range baseline {
		effective[k] = v
	}
	for _, r := range rules {
		if _, exists := effective[r.field.Name]; !exists && r.field.Default != nil {
			effective[r.field.Name] = r.field.Default
		}
	}

	hidden := make(map[string]bool, len(hiddenByPolicy)+len(rules))
	for k, v := range hiddenByPolicy {
		if v {
			hidden[k] = true
		}
	}
	disabled := make(map[string]bool, len(rules))

	// 3. Evaluate visibility & disabled in topological order (controllers first).
	for _, name := range topo {
		r := byName[name]

		// Check whether any controlling field is hidden (by policy, HiddenOn, or reactive rule).
		for _, dep := range r.protectionDeps {
			if hidden[dep] {
				return nil, &LockResolutionError{
					Reason:  "hidden_controller",
					Fields:  []string{name, dep},
					Message: fmt.Sprintf("Cannot resolve protection rules for field %q: controlling field %q is hidden.", name, dep),
				}
			}
		}

		isHidden := r.staticHidden || hidden[name]
		if !isHidden {
			for _, cond := range r.visibilityConds {
				if !cond.Matches(effective) {
					isHidden = true
					break
				}
			}
		}
		if !isHidden {
			for _, expr := range r.hiddenExprs {
				if expr.EvalBool(effective) {
					isHidden = true
					break
				}
			}
		}

		isDisabled := r.staticDisabled
		if !isDisabled {
			for _, cond := range r.disabledConds {
				if cond.Matches(effective) {
					isDisabled = true
					break
				}
			}
		}
		if !isDisabled {
			for _, expr := range r.disabledExprs {
				if expr.EvalBool(effective) {
					isDisabled = true
					break
				}
			}
		}

		hidden[name] = isHidden
		disabled[name] = isDisabled

		// Only adopt submitted values for fields that are visible and editable.
		if !isHidden && !isDisabled {
			if val, ok := submitted[name]; ok {
				effective[name] = val
			}
		}
	}

	// 4. Evaluate required and dynamic labels, and build sanitized payload + resolved fields.
	required := make(map[string]bool, len(rules))
	labels := make(map[string]string, len(rules))
	resolvedFields := make([]Field, 0, len(rules))

	for _, r := range rules {
		f := r.field
		isHidden := hidden[f.Name]
		isDisabled := disabled[f.Name]

		req := false
		if !isHidden && !isDisabled {
			req = f.Required
			if !req {
				for _, cond := range r.requiredConds {
					if cond.Matches(effective) {
						req = true
						break
					}
				}
			}
			if !req {
				for _, expr := range r.requiredExprs {
					if expr.EvalBool(effective) {
						req = true
						break
					}
				}
			}
		}
		required[f.Name] = req
		f.Required = req

		if r.labelExpr != nil {
			if lbl := r.labelExpr.EvalString(effective); lbl != "" {
				f.Label = lbl
				labels[f.Name] = lbl
			}
		}

		if isHidden || isDisabled {
			f.Disabled = true
		}
		resolvedFields = append(resolvedFields, f)
	}

	sanitized := make(map[string]any, len(submitted))
	for k, v := range submitted {
		if hidden[k] || disabled[k] {
			continue
		}
		sanitized[k] = v
	}

	return &ResolvedSchemaState{
		Hidden:           hidden,
		Disabled:         disabled,
		Required:         required,
		Labels:           labels,
		EffectiveState:   effective,
		SanitizedPayload: sanitized,
		Fields:           resolvedFields,
	}, nil
}

// schemaHasReactiveRules reports whether any node in nodes uses Expression or Condition rules.
func schemaHasReactiveRules(nodes []SchemaNode) bool {
	for _, n := range nodes {
		if n.Visibility != nil || n.RequiredCond != nil || n.DisabledCond != nil ||
			n.HiddenWhenExpr != nil || n.RequiredExpr != nil || n.DisabledExpr != nil || n.LabelExpr != nil {
			return true
		}
		if n.Field != nil && (n.Field.HiddenWhenExpr != nil || n.Field.RequiredExpr != nil || n.Field.DisabledExpr != nil || n.Field.LabelExpr != nil) {
			return true
		}
		if schemaHasReactiveRules(n.Children) {
			return true
		}
	}
	return false
}

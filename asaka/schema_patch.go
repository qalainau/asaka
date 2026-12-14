package asaka

import (
	"fmt"
	"reflect"
)

// HiddenSchemaComponent is a zero-leakage placeholder emitted in place of any
// schema component hidden by permissions or reactive rules (hidden_when / visible_when).
// It preserves tree position stability while exposing no props, values, or children.
type HiddenSchemaComponent struct {
	Type   string         `json:"type"`
	Key    string         `json:"key"`
	Hidden bool           `json:"hidden"`
	Props  map[string]any `json:"props"`
}

// NewHiddenSchemaComponent creates a placeholder with empty props and hidden=true.
func NewHiddenSchemaComponent(nodeType, key string) HiddenSchemaComponent {
	if nodeType == "" {
		nodeType = "component"
	}
	return HiddenSchemaComponent{
		Type:   nodeType,
		Key:    key,
		Hidden: true,
		Props:  map[string]any{},
	}
}

// SchemaNodeKey returns a stable key for node within a schema tree.
func SchemaNodeKey(node SchemaNode, path string) string {
	if node.Key != "" {
		return node.Key
	}
	if node.Kind == "field" && node.Field != nil && node.Field.Name != "" {
		return node.Field.Name
	}
	if node.Kind == "section" {
		if sk := node.sectionKey(); sk != "" {
			return "section:" + sk
		}
	}
	return fmt.Sprintf("%s:%s", node.Kind, path)
}

func isSchemaNodeHidden(node SchemaNode, key string, state map[string]any, hiddenByPolicy map[string]bool) bool {
	if hiddenByPolicy != nil && hiddenByPolicy[key] {
		return true
	}
	if node.Kind == "field" && node.Field != nil && hiddenByPolicy != nil && hiddenByPolicy[node.Field.Name] {
		return true
	}
	if node.Visibility != nil && !node.Visibility.Matches(state) {
		return true
	}
	if node.HiddenWhenExpr != nil && node.HiddenWhenExpr.EvalBool(state) {
		return true
	}
	if node.Field != nil && node.Field.HiddenWhenExpr != nil && node.Field.HiddenWhenExpr.EvalBool(state) {
		return true
	}
	return false
}

func evaluateVisibleSchemaNode(node SchemaNode, key string, state map[string]any, dynamicOptions map[string][]Option) SchemaNode {
	out := node
	out.Key = key
	if out.Kind == "field" && out.Field != nil {
		f := *out.Field
		if out.RequiredCond != nil && out.RequiredCond.Matches(state) {
			f.Required = true
		}
		if (out.RequiredExpr != nil && out.RequiredExpr.EvalBool(state)) ||
			(f.RequiredExpr != nil && f.RequiredExpr.EvalBool(state)) {
			f.Required = true
		}
		if (out.DisabledCond != nil && out.DisabledCond.Matches(state)) ||
			(out.DisabledExpr != nil && out.DisabledExpr.EvalBool(state)) ||
			(f.DisabledExpr != nil && f.DisabledExpr.EvalBool(state)) {
			f.Disabled = true
		}
		lblExpr := out.LabelExpr
		if lblExpr == nil {
			lblExpr = f.LabelExpr
		}
		if lblExpr != nil {
			if lbl := lblExpr.EvalString(state); lbl != "" {
				f.Label = lbl
			}
		}
		if opts, ok := dynamicOptions[f.Name]; ok {
			f.Options = opts
		}
		out.Field = &f
	} else if out.LabelExpr != nil {
		if lbl := out.LabelExpr.EvalString(state); lbl != "" {
			out.Label = lbl
		}
	}
	return out
}

// EvaluateSchemaNodesWithPlaceholders walks nodes and replaces any hidden component
// (by policy or reactive rule) with a zero-leakage HiddenSchemaComponent placeholder.
func EvaluateSchemaNodesWithPlaceholders(
	nodes []SchemaNode,
	state map[string]any,
	hiddenByPolicy map[string]bool,
	dynamicOptions map[string][]Option,
) []any {
	var walk func(list []SchemaNode, prefix string) []any
	walk = func(list []SchemaNode, prefix string) []any {
		out := make([]any, 0, len(list))
		for i, n := range list {
			path := fmt.Sprintf("%d", i)
			if prefix != "" {
				path = prefix + "." + path
			}
			key := SchemaNodeKey(n, path)
			if isSchemaNodeHidden(n, key, state, hiddenByPolicy) {
				out = append(out, NewHiddenSchemaComponent(n.Kind, key))
				continue
			}
			evaluated := evaluateVisibleSchemaNode(n, key, state, dynamicOptions)
			if len(n.Children) > 0 {
				// Keep evaluated children as []any only when a child is hidden; otherwise SchemaNode.
				childAny := walk(n.Children, path)
				var hasHiddenChild bool
				for _, ch := range childAny {
					if _, isHidden := ch.(HiddenSchemaComponent); isHidden {
						hasHiddenChild = true
						break
					}
				}
				if hasHiddenChild {
					out = append(out, map[string]any{
						"kind":        evaluated.Kind,
						"key":         evaluated.Key,
						"label":       evaluated.Label,
						"description": evaluated.Description,
						"children":    childAny,
					})
					continue
				}
				typedChildren := make([]SchemaNode, 0, len(childAny))
				for _, ch := range childAny {
					if sn, ok := ch.(SchemaNode); ok {
						typedChildren = append(typedChildren, sn)
					}
				}
				evaluated.Children = typedChildren
			}
			out = append(out, evaluated)
		}
		return out
	}
	return walk(nodes, "")
}

// ComputeSchemaNodePatches computes a key-indexed map of changed (or reactive/hidden)
// schema components for partial frontend re-rendering in live/RPC responses.
// Hidden components are emitted exclusively as HiddenSchemaComponent placeholders.
func ComputeSchemaNodePatches(
	nodes []SchemaNode,
	prevState map[string]any,
	nextState map[string]any,
	hiddenByPolicy map[string]bool,
	dynamicOptions map[string][]Option,
) map[string]any {
	patches := map[string]any{}
	var walk func(list []SchemaNode, prefix string, parentHidden bool)
	walk = func(list []SchemaNode, prefix string, parentHidden bool) {
		for i, n := range list {
			path := fmt.Sprintf("%d", i)
			if prefix != "" {
				path = prefix + "." + path
			}
			key := SchemaNodeKey(n, path)
			nowHidden := parentHidden || isSchemaNodeHidden(n, key, nextState, hiddenByPolicy)
			hasDynamicOpts := n.Kind == "field" && n.Field != nil && dynamicOptions != nil && dynamicOptions[n.Field.Name] != nil
			hasReactive := n.Visibility != nil || n.HiddenWhenExpr != nil ||
				n.RequiredCond != nil || n.RequiredExpr != nil ||
				n.DisabledCond != nil || n.DisabledExpr != nil ||
				n.LabelExpr != nil ||
				(n.Field != nil && (n.Field.HiddenWhenExpr != nil || n.Field.RequiredExpr != nil || n.Field.DisabledExpr != nil || n.Field.LabelExpr != nil))

			if prevState != nil {
				wasHidden := isSchemaNodeHidden(n, key, prevState, hiddenByPolicy)
				if wasHidden != nowHidden {
					if nowHidden {
						patches[key] = NewHiddenSchemaComponent(n.Kind, key)
					} else {
						patches[key] = evaluateVisibleSchemaNode(n, key, nextState, dynamicOptions)
					}
				} else if !nowHidden && (hasReactive || hasDynamicOpts) {
					prevNode := evaluateVisibleSchemaNode(n, key, prevState, nil)
					nextNode := evaluateVisibleSchemaNode(n, key, nextState, dynamicOptions)
					if !reflect.DeepEqual(prevNode, nextNode) {
						patches[key] = nextNode
					}
				}
			} else if hasReactive || hasDynamicOpts || (hiddenByPolicy != nil && hiddenByPolicy[key]) {
				if nowHidden {
					patches[key] = NewHiddenSchemaComponent(n.Kind, key)
				} else {
					patches[key] = evaluateVisibleSchemaNode(n, key, nextState, dynamicOptions)
				}
			}

			if len(n.Children) > 0 && !nowHidden {
				walk(n.Children, path, false)
			}
		}
	}
	walk(nodes, "", false)
	return patches
}

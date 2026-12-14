package asaka

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.laravel.com/web"
)

// RepeaterOperation describes a granular server-validated mutation on a Repeater field.
type RepeaterOperation struct {
	Field string         `json:"field"`
	Op    string         `json:"op"` // "add", "delete", "duplicate", "reorder"
	Key   string         `json:"key,omitempty"`
	After string         `json:"after,omitempty"`
	Order []string       `json:"order,omitempty"`
	Item  map[string]any `json:"item,omitempty"`
}

// RepeaterState holds ordered Repeater items indexed by stable item keys (e.g. "k3f9").
type RepeaterState struct {
	Order []string                  `json:"order"`
	Items map[string]map[string]any `json:"items"`
}

// RepeaterOperationError is returned as HTTP 422 when a Repeater operation is
// forbidden by field permissions/limits or references an invalid item key.
type RepeaterOperationError struct {
	Code    string `json:"code"` // "repeater_operation_denied" | "invalid_repeater_operation"
	Field   string `json:"field"`
	Op      string `json:"op"`
	Message string `json:"message"`
}

func (e *RepeaterOperationError) Error() string {
	return e.Message
}

func (e *RepeaterOperationError) Response() *web.Response {
	return web.JSON(map[string]any{
		"code":  e.Code,
		"field": e.Field,
		"op":    e.Op,
		"errors": map[string]string{
			"_form": e.Message,
		},
	}).WithStatus(http.StatusUnprocessableEntity)
}

// ToSlice converts RepeaterState into an ordered slice of item maps, each carrying "_key".
func (s RepeaterState) ToSlice() []map[string]any {
	out := make([]map[string]any, 0, len(s.Order))
	for _, k := range s.Order {
		row := cloneMapShallow(s.Items[k])
		row["_key"] = k
		out = append(out, row)
	}
	return out
}

func (f Field) IsAddable() bool {
	return f.Addable == nil || *f.Addable
}

func (f Field) IsDeletable() bool {
	return f.Deletable == nil || *f.Deletable
}

func (f Field) IsDuplicable() bool {
	return f.Duplicable == nil || *f.Duplicable
}

func (f Field) IsReorderable() bool {
	return f.Reorderable == nil || *f.Reorderable
}

// ParseRepeaterState parses either an ordered slice of item objects (with optional "_key")
// or a keyed { "order": [...], "items": { ... } } object into a RepeaterState.
func ParseRepeaterState(raw any) (RepeaterState, error) {
	state := RepeaterState{
		Order: []string{},
		Items: map[string]map[string]any{},
	}
	if raw == nil {
		return state, nil
	}

	if rs, ok := raw.(RepeaterState); ok {
		out := RepeaterState{
			Order: slices.Clone(rs.Order),
			Items: make(map[string]map[string]any, len(rs.Items)),
		}
		if out.Order == nil {
			out.Order = []string{}
		}
		for k, v := range rs.Items {
			row := cloneMapShallow(v)
			row["_key"] = k
			out.Items[k] = row
		}
		return out, nil
	}

	if s, ok := raw.(string); ok {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return state, nil
		}
		var decoded any
		if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
			return state, err
		}
		return ParseRepeaterState(decoded)
	}

	// Keyed representation: { "order": [...], "items": { ... } }
	if m, ok := raw.(map[string]any); ok {
		itemsRaw, hasItems := m["items"].(map[string]any)
		orderRaw, hasOrder := m["order"].([]any)
		if hasItems && hasOrder {
			for _, ko := range orderRaw {
				key, ok := ko.(string)
				if !ok || key == "" {
					continue
				}
				rowRaw, exists := itemsRaw[key]
				if !exists {
					continue
				}
				rowMap, ok := rowRaw.(map[string]any)
				if !ok {
					return state, fmt.Errorf("repeater item %q must be an object", key)
				}
				row := cloneMapShallow(rowMap)
				row["_key"] = key
				state.Order = append(state.Order, key)
				state.Items[key] = row
			}
			return state, nil
		}
		return state, fmt.Errorf("invalid repeater object shape")
	}

	// Slice representation: [ { "_key": "k1", ... }, ... ]
	list, ok := asSlice(raw)
	if !ok {
		b, err := json.Marshal(raw)
		if err != nil {
			return state, err
		}
		var decoded any
		if err := json.Unmarshal(b, &decoded); err != nil {
			return state, err
		}
		if _, isMap := decoded.(map[string]any); isMap {
			return ParseRepeaterState(decoded)
		}
		list, ok = asSlice(decoded)
		if !ok {
			return state, fmt.Errorf("repeater value must be an array or keyed state")
		}
	}

	for idx, el := range list {
		rowMap, ok := el.(map[string]any)
		if !ok {
			return state, fmt.Errorf("repeater item #%d must be an object", idx+1)
		}
		row := cloneMapShallow(rowMap)
		key, _ := row["_key"].(string)
		key = strings.TrimSpace(key)
		if key == "" || state.Items[key] != nil {
			key = fmt.Sprintf("k%d", idx+1)
			for state.Items[key] != nil {
				key = newRepeaterKey(state.Items)
			}
		}
		row["_key"] = key
		state.Order = append(state.Order, key)
		state.Items[key] = row
	}
	return state, nil
}

// ApplyRepeaterOperation validates field permissions/limits and applies a single
// granular repeater operation ("add", "delete", "duplicate", "reorder").
// It returns the updated RepeaterState and the key of any newly created item.
func ApplyRepeaterOperation(f Field, current any, op RepeaterOperation) (RepeaterState, string, *RepeaterOperationError) {
	state, err := ParseRepeaterState(current)
	if err != nil {
		return state, "", &RepeaterOperationError{
			Code:    "invalid_repeater_operation",
			Field:   f.Name,
			Op:      op.Op,
			Message: err.Error(),
		}
	}

	switch op.Op {
	case "add":
		if !f.IsAddable() {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Adding items to %q is not allowed.", f.Name),
			}
		}
		if f.MaxItems > 0 && len(state.Order) >= f.MaxItems {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Field %q may contain at most %d items.", f.Name, f.MaxItems),
			}
		}
		newKey := newRepeaterKey(state.Items)
		row := defaultRepeaterRow(f.SubFields)
		for k, v := range op.Item {
			if k != "_key" {
				row[k] = v
			}
		}
		row["_key"] = newKey
		if op.After != "" {
			idx := slices.Index(state.Order, op.After)
			if idx < 0 {
				return state, "", &RepeaterOperationError{
					Code:    "invalid_repeater_operation",
					Field:   f.Name,
					Op:      op.Op,
					Message: fmt.Sprintf("Repeater item %q not found for insertion.", op.After),
				}
			}
			state.Order = slices.Insert(state.Order, idx+1, newKey)
		} else {
			state.Order = append(state.Order, newKey)
		}
		state.Items[newKey] = row
		return state, newKey, nil

	case "delete":
		if !f.IsDeletable() {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Deleting items from %q is not allowed.", f.Name),
			}
		}
		if f.MinItems > 0 && len(state.Order) <= f.MinItems {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Field %q must contain at least %d items.", f.Name, f.MinItems),
			}
		}
		idx := slices.Index(state.Order, op.Key)
		if idx < 0 {
			return state, "", &RepeaterOperationError{
				Code:    "invalid_repeater_operation",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Repeater item %q not found.", op.Key),
			}
		}
		state.Order = slices.Delete(state.Order, idx, idx+1)
		delete(state.Items, op.Key)
		return state, "", nil

	case "duplicate":
		if !f.IsDuplicable() {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Duplicating items in %q is not allowed.", f.Name),
			}
		}
		if f.MaxItems > 0 && len(state.Order) >= f.MaxItems {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Field %q may contain at most %d items.", f.Name, f.MaxItems),
			}
		}
		idx := slices.Index(state.Order, op.Key)
		if idx < 0 {
			return state, "", &RepeaterOperationError{
				Code:    "invalid_repeater_operation",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Repeater item %q not found.", op.Key),
			}
		}
		newKey := newRepeaterKey(state.Items)
		copyRow := cloneMapShallow(state.Items[op.Key])
		copyRow["_key"] = newKey
		state.Order = slices.Insert(state.Order, idx+1, newKey)
		state.Items[newKey] = copyRow
		return state, newKey, nil

	case "reorder":
		if !f.IsReorderable() {
			return state, "", &RepeaterOperationError{
				Code:    "repeater_operation_denied",
				Field:   f.Name,
				Op:      op.Op,
				Message: fmt.Sprintf("Reordering items in %q is not allowed.", f.Name),
			}
		}
		if len(op.Order) != len(state.Order) {
			return state, "", &RepeaterOperationError{
				Code:    "invalid_repeater_operation",
				Field:   f.Name,
				Op:      op.Op,
				Message: "Reorder list must contain every existing item key exactly once.",
			}
		}
		seen := make(map[string]bool, len(op.Order))
		for _, k := range op.Order {
			if seen[k] || state.Items[k] == nil {
				return state, "", &RepeaterOperationError{
					Code:    "invalid_repeater_operation",
					Field:   f.Name,
					Op:      op.Op,
					Message: fmt.Sprintf("Invalid reorder key %q.", k),
				}
			}
			seen[k] = true
		}
		state.Order = slices.Clone(op.Order)
		return state, "", nil

	default:
		return state, "", &RepeaterOperationError{
			Code:    "invalid_repeater_operation",
			Field:   f.Name,
			Op:      op.Op,
			Message: fmt.Sprintf("Unknown repeater operation %q.", op.Op),
		}
	}
}

func defaultRepeaterRow(subFields []Field) map[string]any {
	row := make(map[string]any, len(subFields)+1)
	for _, sf := range subFields {
		if sf.Default != nil {
			row[sf.Name] = sf.Default
		} else if sf.Type == "checkbox" || sf.Type == "toggle" {
			row[sf.Name] = false
		} else {
			row[sf.Name] = ""
		}
	}
	return row
}

func newRepeaterKey(existing map[string]map[string]any) string {
	var buf [3]byte
	for {
		_, _ = rand.Read(buf[:])
		k := "k" + hex.EncodeToString(buf[:])[:4]
		if existing == nil || existing[k] == nil {
			return k
		}
	}
}

func cloneMapShallow(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

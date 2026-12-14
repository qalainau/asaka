package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

// FieldValidationError carries per-field validation/binding errors that handlers
// serialize as HTTP 422 {"errors": {...}}.
type FieldValidationError struct {
	Errors map[string]string
}

func (e *FieldValidationError) Error() string {
	return "validation failed"
}

// FillUsing wraps a typed struct loader for Page.LoadState.
// Nil pointer fields are encoded as null so optional fields follow the null convention.
func FillUsing[T any](fn func(ctx context.Context) (T, error)) func(ctx context.Context) (map[string]any, error) {
	return func(ctx context.Context) (map[string]any, error) {
		val, err := fn(ctx)
		if err != nil {
			return nil, err
		}
		return StructToFormState(val)
	}
}

// SubmitUsing wraps a typed struct submit handler for Page.OnSubmit.
// Empty string inputs ("") are normalized to null before binding, so optional
// pointer fields (*string, *int64, *bool, etc.) receive nil.
func SubmitUsing[T any](fn func(ctx context.Context, input T) (string, error)) func(ctx context.Context, data map[string]any) (string, error) {
	return func(ctx context.Context, data map[string]any) (string, error) {
		input, err := BindFormStruct[T](data)
		if err != nil {
			return "", err
		}
		return fn(ctx, input)
	}
}

// PageFillUsing attaches a typed FillUsing loader to page and returns page.
func PageFillUsing[T any](page *Page, fn func(ctx context.Context) (T, error)) *Page {
	page.LoadState = FillUsing(fn)
	return page
}

// PageSubmitUsing attaches a typed SubmitUsing handler to page and returns page.
func PageSubmitUsing[T any](page *Page, fn func(ctx context.Context, input T) (string, error)) *Page {
	page.OnSubmit = SubmitUsing(fn)
	return page
}

// ActionFillUsing wraps a typed struct loader for Action.FillForm.
func ActionFillUsing[T any](fn func(ctx context.Context, record map[string]any) (T, error)) func(ctx context.Context, record map[string]any) (map[string]any, error) {
	return func(ctx context.Context, record map[string]any) (map[string]any, error) {
		val, err := fn(ctx, record)
		if err != nil {
			return nil, err
		}
		return StructToFormState(val)
	}
}

// ActionSubmitUsing wraps a typed struct submit handler for Action.WithRunForm.
// Empty string inputs ("") are normalized to null before binding into T.
func ActionSubmitUsing[T any](fn func(ctx context.Context, ids []int64, input T) (string, error)) func(ctx context.Context, ids []int64, data map[string]any) (string, error) {
	return func(ctx context.Context, ids []int64, data map[string]any) (string, error) {
		input, err := BindFormStruct[T](data)
		if err != nil {
			return "", err
		}
		return fn(ctx, ids, input)
	}
}

// NormalizeEmptyToNull recursively converts empty strings ("") in maps to nil (JSON null),
// implementing Asaka's null convention for optional form inputs.
func NormalizeEmptyToNull(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = normalizeValueEmptyToNull(v)
	}
	return out
}

func normalizeValueEmptyToNull(v any) any {
	switch x := v.(type) {
	case string:
		if x == "" {
			return nil
		}
		return x
	case map[string]any:
		return NormalizeEmptyToNull(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeValueEmptyToNull(item)
		}
		return out
	default:
		return v
	}
}

// StructToFormState converts a Go struct (or pointer to struct) into a form state map.
// Nil pointer fields are explicitly emitted as nil (JSON null).
func StructToFormState(v any) (map[string]any, error) {
	if v == nil {
		return map[string]any{}, nil
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return map[string]any{}, nil
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("asaka: FillUsing expects a struct, got %s", rv.Kind())
	}
	return encodeStructToMap(rv)
}

func encodeStructToMap(rv reflect.Value) (map[string]any, error) {
	rt := rv.Type()
	out := make(map[string]any, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		if sf.Anonymous {
			embedded := rv.Field(i)
			for embedded.Kind() == reflect.Pointer {
				if embedded.IsNil() {
					break
				}
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct {
				sub, err := encodeStructToMap(embedded)
				if err != nil {
					return nil, err
				}
				for k, v := range sub {
					out[k] = v
				}
				continue
			}
		}
		key, skip := formFieldKey(sf)
		if skip {
			continue
		}
		fv := rv.Field(i)
		val, err := encodeFormValue(fv)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	return out, nil
}

var jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
var jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

func encodeFormValue(rv reflect.Value) (any, error) {
	if !rv.IsValid() {
		return nil, nil
	}
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		rv = rv.Elem()
	}
	// Respect custom json.Marshaler types like time.Time.
	if rv.Type().Implements(jsonMarshalerType) || (rv.CanAddr() && rv.Addr().Type().Implements(jsonMarshalerType)) {
		raw, err := json.Marshal(rv.Interface())
		if err != nil {
			return nil, err
		}
		var out any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	switch rv.Kind() {
	case reflect.Struct:
		return encodeStructToMap(rv)
	case reflect.Slice:
		if rv.IsNil() {
			return nil, nil
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			item, err := encodeFormValue(rv.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = item
		}
		return out, nil
	case reflect.Map:
		if rv.IsNil() {
			return nil, nil
		}
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			item, err := encodeFormValue(iter.Value())
			if err != nil {
				return nil, err
			}
			out[fmt.Sprint(iter.Key().Interface())] = item
		}
		return out, nil
	default:
		return rv.Interface(), nil
	}
}

// BindFormStruct decodes a form data map into a typed Go struct T after applying
// Asaka's null convention (empty string "" -> nil).
func BindFormStruct[T any](data map[string]any) (T, error) {
	var zero T
	rt := reflect.TypeOf(zero)
	if rt == nil {
		return zero, fmt.Errorf("asaka: SubmitUsing requires a concrete struct type")
	}

	normalized := NormalizeEmptyToNull(data)
	isPtr := rt.Kind() == reflect.Pointer
	structType := rt
	if isPtr {
		structType = rt.Elem()
	}
	if structType.Kind() != reflect.Struct {
		return zero, fmt.Errorf("asaka: SubmitUsing expects a struct type, got %s", rt)
	}

	target := reflect.New(structType).Elem()
	errs := map[string]string{}
	bindMapToStruct(normalized, target, "", errs)
	if len(errs) > 0 {
		return zero, &FieldValidationError{Errors: errs}
	}

	if isPtr {
		return target.Addr().Interface().(T), nil
	}
	return target.Interface().(T), nil
}

func bindMapToStruct(data map[string]any, target reflect.Value, prefix string, errs map[string]string) {
	if data == nil {
		return
	}
	rt := target.Type()
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		if sf.Anonymous {
			fv := target.Field(i)
			if fv.Kind() == reflect.Pointer && fv.Type().Elem().Kind() == reflect.Struct {
				if fv.IsNil() {
					fv.Set(reflect.New(fv.Type().Elem()))
				}
				bindMapToStruct(data, fv.Elem(), prefix, errs)
				continue
			}
			if fv.Kind() == reflect.Struct {
				bindMapToStruct(data, fv, prefix, errs)
				continue
			}
		}
		key, skip := formFieldKey(sf)
		if skip {
			continue
		}
		raw, exists := data[key]
		if !exists {
			continue
		}
		fullKey := key
		if prefix != "" {
			fullKey = prefix + "." + key
		}
		if err := assignFormValue(target.Field(i), raw, fullKey, errs); err != nil {
			errs[fullKey] = err.Error()
		}
	}
}

func assignFormValue(dst reflect.Value, raw any, fullKey string, errs map[string]string) error {
	// Null convention: nil sets pointers to nil and leaves non-pointers at zero value.
	if raw == nil {
		dst.Set(reflect.Zero(dst.Type()))
		return nil
	}

	if dst.Kind() == reflect.Pointer {
		elem := reflect.New(dst.Type().Elem())
		if err := assignFormValue(elem.Elem(), raw, fullKey, errs); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	}

	// Custom json.Unmarshaler (e.g. time.Time).
	if dst.CanAddr() && dst.Addr().Type().Implements(jsonUnmarshalerType) {
		b, err := json.Marshal(raw)
		if err != nil {
			return fmt.Errorf("invalid value for %s", fullKey)
		}
		if err := json.Unmarshal(b, dst.Addr().Interface()); err != nil {
			return fmt.Errorf("invalid value for %s", fullKey)
		}
		return nil
	}

	switch dst.Kind() {
	case reflect.String:
		switch v := raw.(type) {
		case string:
			dst.SetString(v)
		default:
			dst.SetString(fmt.Sprint(v))
		}
		return nil

	case reflect.Bool:
		b, ok := parseBoolValue(raw)
		if !ok {
			return fmt.Errorf("must be a boolean")
		}
		dst.SetBool(b)
		return nil

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f, ok := exprToFloat(raw)
		if !ok || math.Trunc(f) != f {
			return fmt.Errorf("must be an integer")
		}
		n := int64(f)
		if dst.OverflowInt(n) {
			return fmt.Errorf("integer out of range")
		}
		dst.SetInt(n)
		return nil

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		f, ok := exprToFloat(raw)
		if !ok || f < 0 || math.Trunc(f) != f {
			return fmt.Errorf("must be a non-negative integer")
		}
		u := uint64(f)
		if dst.OverflowUint(u) {
			return fmt.Errorf("integer out of range")
		}
		dst.SetUint(u)
		return nil

	case reflect.Float32, reflect.Float64:
		f, ok := exprToFloat(raw)
		if !ok {
			return fmt.Errorf("must be a number")
		}
		if dst.OverflowFloat(f) {
			return fmt.Errorf("number out of range")
		}
		dst.SetFloat(f)
		return nil

	case reflect.Struct:
		m, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("must be an object")
		}
		bindMapToStruct(m, dst, fullKey, errs)
		return nil

	case reflect.Slice:
		list, ok := asSlice(raw)
		if !ok {
			return fmt.Errorf("must be a list")
		}
		slice := reflect.MakeSlice(dst.Type(), len(list), len(list))
		for i, item := range list {
			itemKey := fullKey + "." + strconv.Itoa(i)
			if err := assignFormValue(slice.Index(i), item, itemKey, errs); err != nil {
				errs[itemKey] = err.Error()
			}
		}
		dst.Set(slice)
		return nil

	default:
		b, err := json.Marshal(raw)
		if err != nil {
			return fmt.Errorf("invalid value for %s", fullKey)
		}
		if err := json.Unmarshal(b, dst.Addr().Interface()); err != nil {
			return fmt.Errorf("invalid value for %s", fullKey)
		}
		return nil
	}
}

func formFieldKey(sf reflect.StructField) (string, bool) {
	tag := sf.Tag.Get("json")
	if tag == "-" {
		return "", true
	}
	if tag != "" {
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			return name, false
		}
	}
	return toSnakeCase(sf.Name), false
}

func toSnakeCase(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(runes[i-1]) || (i+1 < len(runes) && unicode.IsLower(runes[i+1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

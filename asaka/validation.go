package asaka

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

func parseNumericValue(raw any) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
		if fl, err := v.Float64(); err == nil {
			return int64(fl), true
		}
		return 0, false
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		if fl, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(fl), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func readJSONBody(r *web.Request) (map[string]any, error) {
	var data map[string]any
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func parseBoolValue(raw any) (bool, bool) {
	switch v := raw.(type) {
	case nil:
		return false, true
	case bool:
		return v, true
	case float64:
		return v != 0, true
	case int64:
		return v != 0, true
	case int:
		return v != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes", "on":
			return true, true
		case "", "false", "0", "no", "off":
			return false, true
		default:
			return false, false
		}
	default:
		return false, false
	}
}

func isStringArrayField(f Field) bool {
	if f.Type == "checkbox_list" || f.Type == "tags" {
		return true
	}
	if f.Multiple && (f.Type == "select" || f.Type == "toggle_buttons" || f.Type == "file_upload") {
		return true
	}
	return false
}

// validateFieldValue parses and validates a single field value according to its schema rules.
func validateFieldValue(f Field, raw any) (any, string) {
	switch {
	case f.Type == "repeater":
		return validateRepeaterValue(f, raw)
	case f.Type == "builder":
		return validateBuilderValue(f, raw)
	case f.Type == "key_value":
		return validateKeyValue(f, raw)
	case isStringArrayField(f):
		return validateStringArrayValue(f, raw)
	case f.Type == "checkbox" || f.Type == "toggle":
		b, ok := parseBoolValue(raw)
		if !ok {
			return nil, fmt.Sprintf("%s must be a valid boolean.", f.Label)
		}
		if f.Required && !b {
			return nil, fmt.Sprintf("%s is required.", f.Label)
		}
		if f.Validator != nil {
			if msg := f.Validator(b); msg != "" {
				return nil, msg
			}
		}
		return b, ""
	}

	strVal := ""
	if raw != nil {
		strVal = strings.TrimSpace(fmt.Sprint(raw))
	}

	if f.Required && strVal == "" {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	var val any = strVal
	switch f.Type {
	case "number", "slider":
		if strVal == "" {
			val = int64(0)
		} else if n, ok := parseNumericValue(raw); ok {
			if f.Min != nil && n < *f.Min {
				return nil, fmt.Sprintf("%s must be at least %d.", f.Label, *f.Min)
			}
			if f.Max != nil && n > *f.Max {
				return nil, fmt.Sprintf("%s must be at most %d.", f.Label, *f.Max)
			}
			val = n
		} else {
			return nil, fmt.Sprintf("%s must be a valid number.", f.Label)
		}
	case "belongs_to":
		if strVal == "" {
			val = nil
		} else if n, ok := parseNumericValue(raw); ok {
			val = n
		} else {
			return nil, fmt.Sprintf("%s must be a valid selection.", f.Label)
		}
	case "custom":
		switch v := raw.(type) {
		case float64:
			if v == float64(int64(v)) {
				val = int64(v)
			} else {
				val = v
			}
		case int64:
			val = v
		case int:
			val = int64(v)
		case bool:
			val = v
		default:
			val = strVal
		}
	default:
		if strVal != "" {
			runeLen := int64(utf8.RuneCountInString(strVal))
			if f.Min != nil && runeLen < *f.Min {
				return nil, fmt.Sprintf("%s must be at least %d characters.", f.Label, *f.Min)
			}
			if f.Max != nil && runeLen > *f.Max {
				return nil, fmt.Sprintf("%s must be at most %d characters.", f.Label, *f.Max)
			}
		}
	}

	if f.Validator != nil {
		if msg := f.Validator(val); msg != "" {
			return nil, msg
		}
	}

	return val, ""
}

func validateStringArrayValue(f Field, raw any) (any, string) {
	var items []string
	switch v := raw.(type) {
	case nil:
		items = []string{}
	case []string:
		for _, s := range v {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				items = append(items, trimmed)
			}
		}
	case []any:
		for _, el := range v {
			if el == nil {
				continue
			}
			if trimmed := strings.TrimSpace(fmt.Sprint(el)); trimmed != "" {
				items = append(items, trimmed)
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			items = []string{}
		} else if strings.HasPrefix(trimmed, "[") {
			var decoded []any
			if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
				return nil, fmt.Sprintf("%s must be a valid JSON array.", f.Label)
			}
			for _, el := range decoded {
				if el == nil {
					continue
				}
				if s := strings.TrimSpace(fmt.Sprint(el)); s != "" {
					items = append(items, s)
				}
			}
		} else {
			for _, part := range strings.Split(trimmed, ",") {
				if s := strings.TrimSpace(part); s != "" {
					items = append(items, s)
				}
			}
		}
	default:
		return nil, fmt.Sprintf("%s must be a valid list.", f.Label)
	}

	if items == nil {
		items = []string{}
	}
	if f.Required && len(items) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	encoded, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func validateKeyValue(f Field, raw any) (any, string) {
	obj := make(map[string]string)
	switch v := raw.(type) {
	case nil:
	case map[string]string:
		for k, val := range v {
			if tk := strings.TrimSpace(k); tk != "" {
				obj[tk] = strings.TrimSpace(val)
			}
		}
	case map[string]any:
		for k, val := range v {
			if tk := strings.TrimSpace(k); tk != "" {
				if val == nil {
					obj[tk] = ""
				} else {
					obj[tk] = strings.TrimSpace(fmt.Sprint(val))
				}
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
				return nil, fmt.Sprintf("%s must be a valid JSON object.", f.Label)
			}
			for k, val := range decoded {
				if tk := strings.TrimSpace(k); tk != "" {
					if val == nil {
						obj[tk] = ""
					} else {
						obj[tk] = strings.TrimSpace(fmt.Sprint(val))
					}
				}
			}
		}
	default:
		return nil, fmt.Sprintf("%s must be a valid key-value object.", f.Label)
	}

	if f.Required && len(obj) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	encoded, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func validateBuilderValue(f Field, raw any) (any, string) {
	var items []any
	switch v := raw.(type) {
	case nil:
		items = []any{}
	case []any:
		items = v
	case []map[string]any:
		items = make([]any, len(v))
		for i, m := range v {
			items[i] = m
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			items = []any{}
		} else if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid JSON array.", f.Label)
		}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of blocks.", f.Label)
		}
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of blocks.", f.Label)
		}
	}

	if items == nil {
		items = []any{}
	}
	if f.Required && len(items) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	blockByType := make(map[string]BuilderBlock, len(f.Blocks))
	for _, blk := range f.Blocks {
		blockByType[blk.Type] = blk
	}

	normalized := make([]map[string]any, 0, len(items))
	for idx, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("%s block #%d must be an object.", f.Label, idx+1)
		}
		bType := strings.TrimSpace(fmt.Sprint(m["type"]))
		if bType == "" {
			return nil, fmt.Sprintf("%s block #%d is missing a block type.", f.Label, idx+1)
		}
		dataMap, _ := m["data"].(map[string]any)
		if dataMap == nil {
			dataMap = map[string]any{}
		}

		if blkDef, known := blockByType[bType]; known && len(blkDef.Fields) > 0 {
			cleanData := make(map[string]any, len(blkDef.Fields))
			for _, bf := range blkDef.Fields {
				bv, bErr := validateFieldValue(bf, dataMap[bf.Name])
				if bErr != "" {
					return nil, fmt.Sprintf("%s block #%d (%s): %s", f.Label, idx+1, blkDef.Label, bErr)
				}
				cleanData[bf.Name] = bv
			}
			normalized = append(normalized, map[string]any{
				"type": bType,
				"data": cleanData,
			})
		} else {
			normalized = append(normalized, map[string]any{
				"type": bType,
				"data": dataMap,
			})
		}
	}

	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func validateRepeaterValue(f Field, raw any) (any, string) {
	var items []any
	switch v := raw.(type) {
	case nil:
		items = []any{}
	case []any:
		items = v
	case []map[string]any:
		items = make([]any, len(v))
		for i, m := range v {
			items[i] = m
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			items = []any{}
		} else if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid JSON array.", f.Label)
		}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of items.", f.Label)
		}
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, fmt.Sprintf("%s must be a valid list of items.", f.Label)
		}
	}

	if items == nil {
		items = []any{}
	}

	if f.Required && len(items) == 0 {
		return nil, fmt.Sprintf("%s is required.", f.Label)
	}

	normalized := make([]map[string]any, 0, len(items))
	for idx, item := range items {
		rowMap, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("%s #%d must be an object.", f.Label, idx+1)
		}
		if len(f.SubFields) == 0 {
			normalized = append(normalized, rowMap)
			continue
		}
		cleanRow := make(map[string]any, len(f.SubFields))
		for _, sf := range f.SubFields {
			subVal, subErr := validateFieldValue(sf, rowMap[sf.Name])
			if subErr != "" {
				return nil, fmt.Sprintf("%s #%d: %s", f.Label, idx+1, subErr)
			}
			cleanRow[sf.Name] = subVal
		}
		normalized = append(normalized, cleanRow)
	}

	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Sprintf("%s failed to serialize.", f.Label)
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg
		}
	}

	return jsonStr, ""
}

func extractFieldValues(res *Resource, payload map[string]any) ([]string, []string, []any, map[string]string) {
	return extractFieldValuesForOp(res, payload, "")
}

func extractFieldValuesForOp(res *Resource, payload map[string]any, op string) ([]string, []string, []any, map[string]string) {
	fields := res.EffectiveFields()
	cols := make([]string, 0, len(fields))
	placeholders := make([]string, 0, len(fields))
	vals := make([]any, 0, len(fields))
	errs := make(map[string]string)

	for _, f := range fields {
		if f.SkipSave || (op != "" && f.HiddenOn == op) {
			continue
		}
		val, errMsg := validateFieldValue(f, payload[f.Name])
		if errMsg != "" {
			errs[f.Name] = errMsg
			continue
		}

		cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
		vals = append(vals, val)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
	}
	return cols, placeholders, vals, errs
}

// hasExcludedKey reports whether a unique check leaves a record out: an
// integer key above zero, or any other key that is set.
func hasExcludedKey(key any) bool {
	switch k := key.(type) {
	case nil:
		return false
	case int:
		return k > 0
	case int64:
		return k > 0
	}
	return true
}

func (p *Panel) buildCheckUniqueQuery(ctx context.Context, res *Resource, col string, val any, excludeID any) (string, []any) {
	whereParts := []string{fmt.Sprintf(`%s = $1`, quoteIdent(col))}
	args := []any{val}
	argIdx := 2
	if hasExcludedKey(excludeID) {
		whereParts = append(whereParts, fmt.Sprintf(`"id" != $%d`, argIdx))
		args = append(args, sqlKey(excludeID))
		argIdx++
	}
	if res.SoftDeletes {
		whereParts = append(whereParts, `"deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendTenantWhere(ctx, res, "", whereParts, args, argIdx)

	q := fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM %s WHERE %s)`, quoteIdent(res.Table), strings.Join(whereParts, " AND "))
	return q, args
}

func (p *Panel) checkUnique(ctx context.Context, conn *db.DB, res *Resource, col string, val any, excludeID any) (bool, error) {
	if val == nil || strings.TrimSpace(fmt.Sprint(val)) == "" {
		return false, nil
	}
	q, args := p.buildCheckUniqueQuery(ctx, res, col, val, excludeID)
	q, args = p.Dialect.RewriteSQLWithArgs(q, args...)
	var exists bool
	if err := conn.QueryRowContext(ctx, q, args...).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

func (p *Panel) checkUniqueFields(ctx context.Context, conn *db.DB, res *Resource, cols []string, vals []any, excludeID any) (map[string]string, error) {
	fields := res.EffectiveFields()
	fieldByQuotedCol := make(map[string]Field, len(fields))
	for _, f := range fields {
		if f.Unique {
			fieldByQuotedCol[fmt.Sprintf(`"%s"`, f.Name)] = f
		}
	}
	if len(fieldByQuotedCol) == 0 {
		return nil, nil
	}

	errs := make(map[string]string)
	for i, col := range cols {
		f, ok := fieldByQuotedCol[col]
		if !ok {
			continue
		}
		dup, err := p.checkUnique(ctx, conn, res, f.Name, vals[i], excludeID)
		if err != nil {
			return nil, err
		}
		if dup {
			errs[f.Name] = fmt.Sprintf("%s has already been taken.", f.Label)
		}
	}
	return errs, nil
}

func queryRowsAsMaps(ctx context.Context, conn *db.DB, query string, args ...any) ([]map[string]any, error) {
	sqlRows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer sqlRows.Close()

	colNames, err := sqlRows.Columns()
	if err != nil {
		return nil, err
	}

	out := make([]map[string]any, 0)
	for sqlRows.Next() {
		rawVals := make([]any, len(colNames))
		ptrs := make([]any, len(colNames))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		if err := sqlRows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(colNames))
		for i, name := range colNames {
			if strings.HasPrefix(name, policyAlias) {
				// A ModelPolicy builds its model from the values as scanned.
				m[name] = rawVals[i]
				continue
			}
			switch v := rawVals[i].(type) {
			case []byte:
				trimmed := bytes.TrimSpace(v)
				if len(trimmed) > 0 && trimmed[0] == '[' {
					var decoded []any
					if err := json.Unmarshal(trimmed, &decoded); err == nil {
						m[name] = decoded
						continue
					}
				}
				if len(trimmed) > 0 && trimmed[0] == '{' {
					var decoded map[string]any
					if err := json.Unmarshal(trimmed, &decoded); err == nil {
						m[name] = decoded
						continue
					}
				}
				m[name] = string(v)
			case time.Time:
				if v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 {
					m[name] = v.Format("2006-01-02")
				} else {
					m[name] = v.Format("2006-01-02 15:04:05")
				}
			default:
				m[name] = v
			}
		}
		out = append(out, m)
	}
	return out, sqlRows.Err()
}

package asaka

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

const maxJSONBodyBytes = 4 << 20 // 4 MiB ceiling for JSON request bodies

func readJSONBody(r *web.Request) (map[string]any, error) {
	var data map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes)).Decode(&data); err != nil {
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
			return nil, f.tx.T("valBoolean", "label", f.tx.L(f.Label))
		}
		if f.Required && !b {
			return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label))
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
		return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label))
	}

	var val any = strVal
	switch f.Type {
	case "number", "slider":
		if strVal == "" {
			val = int64(0)
		} else if n, ok := parseNumericValue(raw); ok {
			if f.Min != nil && n < *f.Min {
				return nil, f.tx.T("valMin", "label", f.tx.L(f.Label), "min", *f.Min)
			}
			if f.Max != nil && n > *f.Max {
				return nil, f.tx.T("valMax", "label", f.tx.L(f.Label), "max", *f.Max)
			}
			val = n
		} else {
			return nil, f.tx.T("valNumber", "label", f.tx.L(f.Label))
		}
	case "belongs_to":
		if strVal == "" {
			val = nil
		} else if n, ok := parseNumericValue(raw); ok {
			val = n
		} else {
			return nil, f.tx.T("valSelection", "label", f.tx.L(f.Label))
		}
	case "custom":
		// A request that leaves the field out takes its default, as the form would have sent it.
		if raw == nil && f.Default != nil {
			raw = f.Default
		}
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
				return nil, f.tx.T("valMinLength", "label", f.tx.L(f.Label), "min", *f.Min)
			}
			if f.Max != nil && runeLen > *f.Max {
				return nil, f.tx.T("valMaxLength", "label", f.tx.L(f.Label), "max", *f.Max)
			}
		}
	}

	if f.Type == "permission_matrix" {
		if msg := validateRolePermissionsIn(f.tx, val); msg != "" {
			return nil, msg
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
				return nil, f.tx.T("valJSONArray", "label", f.tx.L(f.Label))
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
		return nil, f.tx.T("valList", "label", f.tx.L(f.Label))
	}

	if items == nil {
		items = []string{}
	}
	if f.Required && len(items) == 0 {
		return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label))
	}

	encoded, err := json.Marshal(items)
	if err != nil {
		return nil, f.tx.T("valSerialize", "label", f.tx.L(f.Label))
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
				return nil, f.tx.T("valJSONObject", "label", f.tx.L(f.Label))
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
		return nil, f.tx.T("valKeyValue", "label", f.tx.L(f.Label))
	}

	if f.Required && len(obj) == 0 {
		return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label))
	}

	encoded, err := json.Marshal(obj)
	if err != nil {
		return nil, f.tx.T("valSerialize", "label", f.tx.L(f.Label))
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
			return nil, f.tx.T("valJSONArray", "label", f.tx.L(f.Label))
		}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, f.tx.T("valBlocks", "label", f.tx.L(f.Label))
		}
		if err := json.Unmarshal(b, &items); err != nil {
			return nil, f.tx.T("valBlocks", "label", f.tx.L(f.Label))
		}
	}

	if items == nil {
		items = []any{}
	}
	if f.Required && len(items) == 0 {
		return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label))
	}

	blockByType := make(map[string]BuilderBlock, len(f.Blocks))
	for _, blk := range f.Blocks {
		blockByType[blk.Type] = blk
	}

	normalized := make([]map[string]any, 0, len(items))
	for idx, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, f.tx.T("valBlockObject", "label", f.tx.L(f.Label), "n", idx+1)
		}
		bType := strings.TrimSpace(fmt.Sprint(m["type"]))
		if bType == "" {
			return nil, f.tx.T("valBlockType", "label", f.tx.L(f.Label), "n", idx+1)
		}
		dataMap, _ := m["data"].(map[string]any)
		if dataMap == nil {
			dataMap = map[string]any{}
		}

		if blkDef, known := blockByType[bType]; known && len(blkDef.Fields) > 0 {
			cleanData := make(map[string]any, len(blkDef.Fields))
			for _, bf := range blkDef.Fields {
				bf.tx = f.tx
				bv, bErr := validateFieldValue(bf, dataMap[bf.Name])
				if bErr != "" {
					return nil, f.tx.T("valBlockError", "label", f.tx.L(f.Label), "n", idx+1, "block", blkDef.Label, "error", bErr)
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
		return nil, f.tx.T("valSerialize", "label", f.tx.L(f.Label))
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
	val, msg, _ := validateRepeaterWithErrors(f, raw)
	return val, msg
}

func validateRepeaterWithErrors(f Field, raw any) (any, string, map[string]string) {
	// Support keyed { "order": [...], "items": { ... } } representation directly.
	var items []any
	keyedSource := false
	if m, ok := raw.(map[string]any); ok {
		if _, hasItems := m["items"]; hasItems {
			state, err := ParseRepeaterState(m)
			if err != nil {
				return nil, f.tx.T("valItems", "label", f.tx.L(f.Label)), nil
			}
			keyedSource = true
			slice := state.ToSlice()
			items = make([]any, len(slice))
			for i, row := range slice {
				items[i] = row
			}
		}
	}
	if !keyedSource {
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
			} else if strings.HasPrefix(trimmed, "{") {
				state, err := ParseRepeaterState(trimmed)
				if err != nil {
					return nil, f.tx.T("valJSONArray", "label", f.tx.L(f.Label)), nil
				}
				keyedSource = true
				slice := state.ToSlice()
				items = make([]any, len(slice))
				for i, row := range slice {
					items[i] = row
				}
			} else if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
				return nil, f.tx.T("valJSONArray", "label", f.tx.L(f.Label)), nil
			}
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, f.tx.T("valItems", "label", f.tx.L(f.Label)), nil
			}
			if err := json.Unmarshal(b, &items); err != nil {
				return nil, f.tx.T("valItems", "label", f.tx.L(f.Label)), nil
			}
		}
	}

	if items == nil {
		items = []any{}
	}

	if f.Required && len(items) == 0 {
		return nil, f.tx.T("valRequired", "label", f.tx.L(f.Label)), nil
	}
	if f.MinItems > 0 && len(items) < f.MinItems {
		return nil, fmt.Sprintf("%s must contain at least %d items.", f.tx.L(f.Label), f.MinItems), nil
	}
	if f.MaxItems > 0 && len(items) > f.MaxItems {
		return nil, fmt.Sprintf("%s may contain at most %d items.", f.tx.L(f.Label), f.MaxItems), nil
	}

	normalized := make([]map[string]any, 0, len(items))
	subErrs := map[string]string{}
	firstSummary := ""
	for idx, item := range items {
		rowMap, ok := item.(map[string]any)
		if !ok {
			return nil, f.tx.T("valItemObject", "label", f.tx.L(f.Label), "n", idx+1), nil
		}
		itemKey, hasKey := rowMap["_key"].(string)
		itemKey = strings.TrimSpace(itemKey)
		if itemKey == "" {
			itemKey = fmt.Sprintf("k%d", idx+1)
			hasKey = false
		}
		if len(f.SubFields) == 0 {
			normalized = append(normalized, rowMap)
			continue
		}
		cleanRow := make(map[string]any, len(f.SubFields)+1)
		if hasKey || keyedSource {
			cleanRow["_key"] = itemKey
		}
		for _, sf := range f.SubFields {
			sf.tx = f.tx
			subVal, subErr := validateFieldValue(sf, rowMap[sf.Name])
			if subErr != "" {
				subErrs[fmt.Sprintf("%s.%s.%s", f.Name, itemKey, sf.Name)] = subErr
				if firstSummary == "" {
					firstSummary = f.tx.T("valItemError", "label", f.tx.L(f.Label), "n", idx+1, "error", subErr)
				}
				continue
			}
			cleanRow[sf.Name] = subVal
		}
		normalized = append(normalized, cleanRow)
	}

	if len(subErrs) > 0 {
		return nil, firstSummary, subErrs
	}

	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, f.tx.T("valSerialize", "label", f.tx.L(f.Label)), nil
	}
	jsonStr := string(encoded)

	if f.Validator != nil {
		if msg := f.Validator(jsonStr); msg != "" {
			return nil, msg, nil
		}
	}

	return jsonStr, "", nil
}

func extractFieldValues(res *Resource, payload map[string]any) ([]string, []string, []any, map[string]string) {
	return extractFieldValuesForOp(res, payload, "")
}

func extractFieldValuesForOp(res *Resource, payload map[string]any, op string) ([]string, []string, []any, map[string]string) {
	return extractFieldValuesIn(translator{}, res, payload, op)
}

// extractFieldValuesIn is extractFieldValuesForOp with the messages written by t.
func extractFieldValuesIn(t translator, res *Resource, payload map[string]any, op string) ([]string, []string, []any, map[string]string) {
	fields := res.EffectiveFields()
	if len(res.FormSchema) > 0 {
		fields = schemaValidationFields(res.FormSchema, payload)
	}
	cols := make([]string, 0, len(fields))
	placeholders := make([]string, 0, len(fields))
	vals := make([]any, 0, len(fields))
	errs := make(map[string]string)

	for _, f := range fields {
		// Virtual fields persisted to dedicated tables (HasManySync, shared tags, media library).
		if res.hasManySyncField(f.Name) || f.SharedTagsPool != "" || f.Type == "media" {
			continue
		}
		if op == "edit" && res.Numbering != nil && res.Numbering.ReadOnly && f.Name == res.Numbering.Field {
			continue
		}
		// A field that the user may not edit keeps the value it has; a save does not
		// write it. A create has no value to keep, so it takes the field's default.
		raw := payload[f.Name]
		if f.NotEditable || f.ReadOnly || f.Disabled {
			if op != "create" || f.Default == nil || f.SkipSave {
				continue
			}
			raw = f.Default
		} else if f.SkipSave || (op != "" && f.HiddenOn == op) {
			continue
		}
		f.tx = t
		if f.Type == "repeater" {
			val, errMsg, subErrs := validateRepeaterWithErrors(f, raw)
			if errMsg != "" {
				errs[f.Name] = errMsg
				for k, v := range subErrs {
					errs[k] = v
				}
				continue
			}
			cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
			vals = append(vals, val)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
			continue
		}
		if f.Translatable {
			val, errMsg := validateTranslatableValue(f, raw, nil)
			if errMsg != "" {
				errs[f.Name] = errMsg
				continue
			}
			cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
			vals = append(vals, val)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(vals)))
			continue
		}
		val, errMsg := validateFieldValue(f, raw)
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
	// A tenant that cannot be told means every row: for a uniqueness check
	// that is the cautious answer, never 1 = 0.
	if col, val, mode := p.tenantState(ctx, res); mode == tenantOn {
		whereParts = append(whereParts, fmt.Sprintf(`%s = $%d`, quoteIdent(col), argIdx))
		args = append(args, val)
	}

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
	return p.checkUniqueFieldsCached(ctx, conn, res, cols, vals, excludeID, nil)
}

// checkUniqueFieldsCached is checkUniqueFields with the cache of one import.
func (p *Panel) checkUniqueFieldsCached(ctx context.Context, conn *db.DB, res *Resource, cols []string, vals []any, excludeID any, cache *fkCache) (map[string]string, error) {
	fields := res.EffectiveFields()
	errs, err := p.belongsToErrors(ctx, conn, fields, cols, vals, res.Table, excludeID, cache)
	if err != nil {
		return nil, err
	}
	if r, ok := ctx.(*web.Request); ok {
		cleaned := map[string]any{}
		for i, col := range cols {
			cleaned[strings.Trim(col, `"`)] = vals[i]
		}
		uploads, err := p.uploadFieldErrors(r, fields, cleaned)
		if err != nil {
			return nil, err
		}
		if errs == nil {
			errs = map[string]string{}
		}
		for name, message := range uploads {
			errs[name] = message
		}
	}
	fieldByQuotedCol := make(map[string]Field, len(fields))
	for _, f := range fields {
		if f.Unique {
			fieldByQuotedCol[fmt.Sprintf(`"%s"`, f.Name)] = f
		}
	}
	if len(fieldByQuotedCol) == 0 && len(errs) == 0 {
		return nil, nil
	}
	if errs == nil {
		errs = make(map[string]string)
	}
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
			errs[f.Name] = p.tr(ctx).T("valTaken", "label", p.tr(ctx).L(f.Label))
		}
	}
	return errs, nil
}

// belongsToErrors answers the belongs_to fields whose value is not a row that
// the user may read: one inside the tenant and the Scope of every Resource on the
// target table. A table that no Resource owns is taken as it is. A key that the
// save does not change (table and recordID name the record being updated) is
// not looked at: the record may point to a row that is gone from the user's
// view. The message is the one of a rule that a row has to exist.
func (p *Panel) belongsToErrors(ctx context.Context, conn *db.DB, fields []Field, cols []string, vals []any, table string, recordID any, cache *fkCache) (map[string]string, error) {
	var errs map[string]string
	for i, col := range cols {
		for _, f := range fields {
			if quoteIdent(f.Name) == col && !f.SkipSave && (f.Type == "repeater" || f.Type == "builder") {
				nested, err := nestedFieldErrors(p.tr(ctx), f, vals[i], func(children []Field, row map[string]any) (map[string]string, error) {
					return p.belongsToFieldErrors(ctx, children, row)
				})
				if err != nil {
					return nil, err
				}
				if nested != "" {
					if errs == nil {
						errs = map[string]string{}
					}
					errs[f.Name] = nested
				}
			}
			if f.RelationTable == "" || fmt.Sprintf(`"%s"`, f.Name) != col || vals[i] == nil || strings.TrimSpace(fmt.Sprint(vals[i])) == "" {
				continue
			}
			all := p.resourcesForTable(f.RelationTable, "")
			if len(all) == 0 {
				continue
			}
			if table != "" && hasExcludedKey(recordID) {
				var cur any
				if err := conn.QueryRowContext(ctx, p.Dialect.RewriteSQL(fmt.Sprintf(`SELECT %s FROM %s WHERE "id" = $1`, quoteIdent(f.Name), quoteIdent(table))), sqlKey(recordID)).Scan(&cur); err == nil && sameKey(cur, vals[i]) {
					continue
				}
			}
			cacheKey := f.RelationTable + "\x00" + fmt.Sprint(sqlKey(vals[i]))
			n, cached := int64(0), false
			if cache != nil {
				n, cached = cache.found[cacheKey]
			}
			if !cached {
				where := []string{`"id" = $1`}
				var args []any
				if cache != nil && cache.gated {
					g := cache.gates[f.RelationTable]
					args = append([]any{sqlKey(vals[i])}, g.Args...)
					if g.SQL != "" {
						where = append(where, rebaseSQLFor(p.Dialect, g.SQL, 2))
					}
				} else {
					where, args, _ = p.appendTargetScope(ctx, all, "", where, []any{sqlKey(vals[i])}, 2)
				}
				q, args := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s`, quoteIdent(f.RelationTable), strings.Join(where, " AND ")), args...)
				if err := conn.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
					return nil, err
				}
				if cache != nil {
					cache.found[cacheKey] = n
				}
			}
			if n == 0 {
				if errs == nil {
					errs = map[string]string{}
				}
				errs[f.Name] = p.tr(ctx).T("valSelected", "label", p.tr(ctx).L(f.Label))
			}
		}
	}
	return errs, nil
}

// belongsToFieldErrors is belongsToErrors for the cleaned values of a create
// of fields (a pivot row, an option form): there is no record yet.
func (p *Panel) belongsToFieldErrors(ctx context.Context, fields []Field, cleaned map[string]any) (map[string]string, error) {
	cols := make([]string, 0, len(fields))
	vals := make([]any, 0, len(fields))
	for _, f := range fields {
		if f.SkipSave {
			continue
		}
		cols = append(cols, fmt.Sprintf(`"%s"`, f.Name))
		vals = append(vals, cleaned[f.Name])
	}
	return p.belongsToErrors(ctx, db.From(ctx), fields, cols, vals, "", nil, nil)
}

func uploadAccepts(accept, name string) bool {
	if strings.TrimSpace(accept) == "" {
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	mime := allowedUploadExtensions[ext]
	for _, entry := range strings.Split(strings.ToLower(accept), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "*/*" || (entry != "" && entry == ext) || (mime != "" && (entry == mime || entry == strings.SplitN(mime, "/", 2)[0]+"/*")) {
			return true
		}
	}
	return false
}

func (p *Panel) uploadFieldErrors(r *web.Request, fields []Field, cleaned map[string]any) (map[string]string, error) {
	errs := map[string]string{}
	for _, f := range fields {
		value, present := cleaned[f.Name]
		if present && !f.SkipSave && (f.Type == "repeater" || f.Type == "builder") {
			message, err := nestedFieldErrors(p.tr(r), f, value, func(children []Field, row map[string]any) (map[string]string, error) {
				return p.uploadFieldErrors(r, children, row)
			})
			if err != nil {
				return nil, err
			}
			if message != "" {
				errs[f.Name] = message
			}
		}
		if !present || f.SkipSave || f.Type != "file_upload" {
			continue
		}
		var urls []string
		if f.Multiple {
			switch v := value.(type) {
			case string:
				_ = json.Unmarshal([]byte(v), &urls)
			case []string:
				urls = v
			case []any:
				for _, item := range v {
					if url, ok := item.(string); ok {
						urls = append(urls, url)
					}
				}
			}
		} else if url, ok := value.(string); ok {
			urls = []string{url}
		}
		for _, url := range urls {
			name, ok := strings.CutPrefix(url, p.uploadURLPrefix())
			if !ok {
				name, ok = strings.CutPrefix(url, "/uploads/asaka/")
			}
			if !ok || name == "" || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
				continue
			}
			if !uploadAccepts(f.Accept, name) {
				errs[f.Name] = p.tr(r).T("valUploadAccept", "label", p.tr(r).L(f.Label), "accept", f.Accept)
				break
			}
			if f.MaxSizeKB <= 0 {
				continue
			}
			var size int64
			var sizeErr error
			if p.uploadDisk != "" {
				disk, err := p.uploadDiskOf(r)
				if err != nil {
					return nil, err
				}
				size, sizeErr = disk.Size(r, p.uploadDiskKey(name))
			}
			if p.uploadDisk == "" || sizeErr != nil {
				info, err := os.Stat(filepath.Join(p.uploadLocalDir(), name))
				sizeErr = err
				if err == nil {
					size = info.Size()
				}
			}
			if sizeErr == nil && size > int64(f.MaxSizeKB)*1024 {
				errs[f.Name] = p.tr(r).T("valUploadSize", "label", p.tr(r).L(f.Label), "n", f.MaxSizeKB)
				break
			}
		}
	}
	return errs, nil
}

// fkCache keeps what belongsToErrors found for a (table, key) while one import
// runs, so a column of equal keys costs one query.
type fkCache struct {
	found map[string]int64
	// gates, when gated, are the conditions that the key of a table has to meet,
	// made by the request that started the import: a job has no user to ask.
	gated bool
	gates map[string]labelGate
}

func newFKCache() *fkCache { return &fkCache{found: map[string]int64{}} }

// newJobFKCache is the cache of an import that runs with no user.
func newJobFKCache(gates []labelGate) *fkCache {
	c := newFKCache()
	c.gated, c.gates = true, make(map[string]labelGate, len(gates))
	for _, g := range gates {
		c.gates[g.Table] = g
	}
	return c
}

// importGatesOf makes, for the user of ctx, the condition on the target table of every belongs_to field of res.
func (p *Panel) importGatesOf(ctx context.Context, res *Resource) []labelGate {
	var gates []labelGate
	seen := map[string]bool{}
	for _, f := range res.EffectiveFields() {
		if f.RelationTable == "" || seen[f.RelationTable] {
			continue
		}
		seen[f.RelationTable] = true
		if all := p.resourcesForTable(f.RelationTable, ""); len(all) > 0 {
			where, args, _ := p.appendTargetScope(ctx, all, "", nil, nil, 1)
			gates = append(gates, labelGate{Table: f.RelationTable, SQL: strings.Join(where, " AND "), Args: args})
		}
	}
	return gates
}

// sameKey says whether two key values are the same key, whatever the driver gave.
func sameKey(a, b any) bool {
	text := func(v any) string {
		if x, ok := v.([]byte); ok {
			return string(x)
		}
		return fmt.Sprint(v)
	}
	return a != nil && b != nil && text(a) == text(b)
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

	state, _ := ctx.Value(apiRequestKey{}).(*apiRequestState)
	api := state != nil
	numeric := map[string]bool{}
	if api {
		if types, err := sqlRows.ColumnTypes(); err == nil {
			for i, t := range types {
				switch strings.ToUpper(t.DatabaseTypeName()) {
				case "NUMERIC", "DECIMAL", "REAL", "FLOAT", "FLOAT4", "FLOAT8", "DOUBLE", "DOUBLE PRECISION":
					numeric[colNames[i]] = true
				}
			}
		}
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
			if name == groupRawAlias {
				if b, ok := rawVals[i].([]byte); ok {
					m[name] = string(b)
				} else {
					m[name] = rawVals[i]
				}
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
		if api {
			values := make(map[string]any, len(m))
			for name, v := range m {
				values[name] = v
			}
			for i, name := range colNames {
				if v, ok := rawVals[i].(time.Time); ok {
					values[name] = v
				}
			}
			version := ""
			if v, ok := values[apiVersionAlias]; ok {
				version = apiTimestamp(v)
			}
			delete(m, apiVersionAlias)
			delete(values, apiVersionAlias)
			state.rows[fmt.Sprintf("%p", m)] = apiRowValues{row: m, values: values, numeric: numeric, version: version}
		}
		out = append(out, m)
	}
	return out, sqlRows.Err()
}

func nestedFieldErrors(t translator, f Field, value any, check func([]Field, map[string]any) (map[string]string, error)) (string, error) {
	data, err := json.Marshal(value)
	if text, ok := value.(string); ok {
		data = []byte(text)
	}
	var rows []map[string]any
	if err != nil || json.Unmarshal(data, &rows) != nil {
		return "", nil
	}
	for i, row := range rows {
		children := f.SubFields
		blockLabel := ""
		if f.Type == "builder" {
			children = nil
			for _, block := range f.Blocks {
				if block.Type == row["type"] {
					children, blockLabel = block.Fields, block.Label
					break
				}
			}
			row, _ = row["data"].(map[string]any)
		}
		errs, err := check(children, row)
		if err != nil {
			return "", err
		}
		for _, child := range children {
			if message := errs[child.Name]; message != "" {
				if f.Type == "builder" {
					return t.T("valBlockError", "label", t.L(f.Label), "n", i+1, "block", blockLabel, "error", message), nil
				}
				return t.T("valItemError", "label", t.L(f.Label), "n", i+1, "error", message), nil
			}
		}
	}
	return "", nil
}

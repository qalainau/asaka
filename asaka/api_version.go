package asaka

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

const apiVersionAlias = "__asaka_api_version"

// Read the timestamp in the same SELECT as the displayed values. Keep it out
// of callback maps and output fields, even when updated_at is hidden.
func (p *Panel) apiSelectColumns(r *web.Request, res *Resource, cols []string) ([]string, error) {
	state := r.Value(apiRequestKey{}).(*apiRequestState)
	if state.timestamps == nil {
		state.timestamps = map[string]bool{}
	}
	has, known := state.timestamps[res.Table]
	if !known {
		q := p.Dialect.RewriteSQL(fmt.Sprintf(`SELECT * FROM "%s" WHERE 1=0`, res.Table))
		rows, err := db.From(r).QueryContext(r, q)
		if err != nil {
			return nil, err
		}
		names, err := rows.Columns()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if name == "updated_at" {
				has = true
			}
		}
		state.timestamps[res.Table] = has
	}
	if has {
		cols = append(cols, `base."updated_at" AS "`+apiVersionAlias+`"`)
	}
	return cols, nil
}

func apiTimestamp(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(time.RFC3339Nano)
	}
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return fmt.Sprint(v)
}

func apiVersion(r *web.Request, res *Resource, row, output map[string]any) string {
	timestamp := ""
	if state, _ := r.Value(apiRequestKey{}).(*apiRequestState); state != nil {
		if saved, ok := state.rows[fmt.Sprintf("%p", row)]; ok && saved.version != "" {
			timestamp = saved.version
		}
	}
	b, _ := json.Marshal(output)
	if timestamp != "" {
		b = append(append([]byte(timestamp), 0), b...)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

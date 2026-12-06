package asaka

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
)

// scopeSQL is the Scope of a Resource as the condition that a raw query adds:
//
//	<alias>."id" IN (SELECT "id" FROM (<the Scope's query>) AS __asaka_scope)
//
// The derived table keeps MySQL from refusing an UPDATE or DELETE that reads
// its own table (error 1093). Its placeholders are Asaka's $n, from argIdx on.
func (rs *readScope) condition(ctx context.Context, alias string, argIdx int) (string, []any, error) {
	if rs.deny {
		return "1 = 0", nil, nil
	}
	sql, args, err := rs.sql(ctx)
	if err != nil {
		return "", nil, err
	}
	id := `"id"`
	if alias != "" {
		id = alias + "." + id
	}
	return fmt.Sprintf(`%s IN (SELECT "id" FROM (%s) AS __asaka_scope)`, id, pgSQL(dialectOf(db.From(ctx)), sql, argIdx-1)), args, nil
}

// pgSQL turns the SQL of the framework's query builder into the PostgreSQL
// form that Asaka writes before it rewrites a query for the dialect, with the
// placeholders numbered from offset+1. The builder writes PostgreSQL's $n for
// PostgreSQL (where ? is an operator, so it is never touched) and ? for MySQL
// and SQLite (with backticks for MySQL). Strings, identifiers and comments are
// left alone; MySQL also takes a backslash as the escape of a quote.
func pgSQL(d Dialect, sql string, offset int) string {
	postgres := d.Normalized() == DialectPostgres
	backslash := d.Normalized() == DialectMySQL
	var b strings.Builder
	b.Grow(len(sql) + 8)
	n := 0
	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		switch {
		case ch == '\'' || ch == '"' || ch == '`':
			end := i + 1
			for ; end < len(sql); end++ {
				if backslash && sql[end] == '\\' && ch != '`' {
					end++
					continue
				}
				if sql[end] == ch {
					if end+1 < len(sql) && sql[end+1] == ch {
						end++ // a doubled quote is part of the string
						continue
					}
					break
				}
			}
			if end >= len(sql) {
				end = len(sql) - 1
			}
			lit := sql[i : end+1]
			if ch == '`' {
				lit = `"` + strings.ReplaceAll(lit[1:len(lit)-1], "``", "`") + `"`
			}
			b.WriteString(lit)
			i = end
		case ch == '-' && i+1 < len(sql) && sql[i+1] == '-' && !postgres:
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				end = len(sql) - i
			}
			b.WriteString(sql[i : i+end])
			i += end - 1
		case ch == '/' && i+1 < len(sql) && sql[i+1] == '*' && !postgres:
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				end = len(sql) - i - 2
			} else {
				end += 2
			}
			b.WriteString(sql[i : i+2+end])
			i += 2 + end - 1
		case ch == '?' && !postgres:
			n++
			fmt.Fprintf(&b, "$%d", offset+n)
		case ch == '$':
			j := i + 1
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				j++
			}
			if j == i+1 {
				b.WriteByte(ch)
				break
			}
			var num int
			fmt.Sscanf(sql[i+1:j], "%d", &num)
			fmt.Fprintf(&b, "$%d", offset+num)
			i = j - 1
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// readScopeOf is the Scope of res for the user of ctx, or nil when res has none.
func (p *Panel) readScopeOf(ctx context.Context, res *Resource) *readScope {
	if res == nil || res.Policy.model == nil || res.Policy.model.scope == nil {
		return nil
	}
	return res.Policy.model.scope(ctx)
}

// appendScopeWhere appends the Scope of res to whereParts/args like
// appendTenantWhere does for the tenant, and returns the updated argIdx. A
// Scope that cannot be turned into SQL reads no rows.
func (p *Panel) appendScopeWhere(ctx context.Context, res *Resource, tableAlias string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	rs := p.readScopeOf(ctx, res)
	if rs == nil {
		return whereParts, args, argIdx
	}
	return appendScopeCond(ctx, rs, res, tableAlias, whereParts, args, argIdx)
}

func appendScopeCond(ctx context.Context, rs *readScope, res *Resource, tableAlias string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	cond, scopeArgs, err := rs.condition(ctx, tableAlias, argIdx)
	if err != nil {
		slog.ErrorContext(ctx, "asaka: the Scope of a ModelPolicy could not be built as SQL, so the Resource shows no rows", "resource", res.Slug, "error", err)
		return append(whereParts, "1 = 0"), args, argIdx
	}
	return append(whereParts, cond), append(args, scopeArgs...), argIdx + len(scopeArgs)
}

// appendReadWhere is appendTenantWhere and appendScopeWhere: the rows of the
// tenant that the user may read.
func (p *Panel) appendReadWhere(ctx context.Context, res *Resource, tableAlias string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	whereParts, args, argIdx = p.appendTenantWhere(ctx, res, tableAlias, whereParts, args, argIdx)
	return p.appendScopeWhere(ctx, res, tableAlias, whereParts, args, argIdx)
}

// appendTargetWhere narrows a read of a table to what every Resource of the
// panel on that table lets the user read: the soft delete rule, the tenant and
// the Scope of each, ANDed (the cautious answer when several share a table).
func (p *Panel) appendTargetWhere(ctx context.Context, all []*Resource, tableAlias string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	trash := `"deleted_at" IS NULL`
	if tableAlias != "" {
		trash = tableAlias + `."deleted_at" IS NULL`
	}
	for _, res := range all {
		if res.SoftDeletes {
			whereParts = append(whereParts, trash)
			break
		}
	}
	return p.appendTargetScope(ctx, all, tableAlias, whereParts, args, argIdx)
}

// appendTargetScope is appendTargetWhere without the soft delete rule: the
// tenant and the Scope of each Resource on the table. The label of a row in the
// trash is still shown, as it was before the Scopes, and a record may keep a
// key that points to one.
func (p *Panel) appendTargetScope(ctx context.Context, all []*Resource, tableAlias string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	for _, res := range all {
		whereParts, args, argIdx = p.appendReadWhere(ctx, res, tableAlias, whereParts, args, argIdx)
	}
	return whereParts, args, argIdx
}

// appendOptionScope narrows the options read from table to the rows that the
// Resource of that table lets the user read: the first Resource of the panel
// on that table, ANDed. A table with no Resource is not narrowed.
func (p *Panel) appendOptionScope(ctx context.Context, table, tableAlias string, whereParts []string, args []any, argIdx int) ([]string, []any, int) {
	for _, res := range p.Resources {
		if res == nil || res.Table != table {
			continue
		}
		whereParts, args, argIdx = p.appendScopeWhere(ctx, res, tableAlias, whereParts, args, argIdx)
	}
	return whereParts, args, argIdx
}

// exportScope is the Scope of a Resource as an export job carries it: a job
// has no user, so the SQL and its arguments are made when the export is asked
// for. deny says that no row may be read.
type exportScope struct {
	dialect Dialect
	deny    bool
	sql     string
	args    []any
}

// exportScopeOf makes the exportScope of res for the user of r, or nil when
// res has no Scope.
func (p *Panel) exportScopeOf(r context.Context, res *Resource) (*exportScope, error) {
	rs := p.readScopeOf(r, res)
	if rs == nil {
		return nil, nil
	}
	if rs.deny {
		return &exportScope{deny: true}, nil
	}
	sql, args, err := rs.sql(r)
	if err != nil {
		return nil, fmt.Errorf("asaka: the Scope of resource %q could not be built as SQL: %w", res.Slug, err)
	}
	return &exportScope{sql: sql, args: args, dialect: p.Dialect}, nil
}

// condition is the condition that narrows an export query to the Scope, with
// its placeholders numbered from argIdx.
func (s *exportScope) condition(alias string, argIdx int) (string, []any) {
	if s.deny {
		return "1 = 0", nil
	}
	id := `"id"`
	if alias != "" {
		id = alias + "." + id
	}
	return fmt.Sprintf(`%s IN (SELECT "id" FROM (%s) AS __asaka_scope)`, id, pgSQL(s.dialect, s.sql, argIdx-1)), s.args
}

// taggedArg is one argument of a Scope's SQL in a queue payload. A queue
// decodes JSON numbers as float64 and loses the type of every value, so each
// travels as text with the name of its type.
type taggedArg struct {
	Type  string `json:"t"`
	Value string `json:"v,omitempty"`
}

// errScopeArgType is the error of a Scope whose arguments a queue cannot carry.
var errScopeArgType = errors.New("asaka: WithQueuedCSV cannot carry the arguments of this Scope")

func encodeScopeArgs(args []any) ([]taggedArg, error) {
	out := make([]taggedArg, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case nil:
			out[i] = taggedArg{Type: "nil"}
		case int:
			out[i] = taggedArg{"int", strconv.FormatInt(int64(v), 10)}
		case int8:
			out[i] = taggedArg{"int", strconv.FormatInt(int64(v), 10)}
		case int16:
			out[i] = taggedArg{"int", strconv.FormatInt(int64(v), 10)}
		case int32:
			out[i] = taggedArg{"int", strconv.FormatInt(int64(v), 10)}
		case int64:
			out[i] = taggedArg{"int", strconv.FormatInt(v, 10)}
		case uint:
			out[i] = taggedArg{"uint", strconv.FormatUint(uint64(v), 10)}
		case uint8:
			out[i] = taggedArg{"uint", strconv.FormatUint(uint64(v), 10)}
		case uint16:
			out[i] = taggedArg{"uint", strconv.FormatUint(uint64(v), 10)}
		case uint32:
			out[i] = taggedArg{"uint", strconv.FormatUint(uint64(v), 10)}
		case uint64:
			out[i] = taggedArg{"uint", strconv.FormatUint(v, 10)}
		case float32:
			out[i] = taggedArg{"float", strconv.FormatFloat(float64(v), 'g', -1, 32)}
		case float64:
			out[i] = taggedArg{"float", strconv.FormatFloat(v, 'g', -1, 64)}
		case string:
			out[i] = taggedArg{"string", v}
		case bool:
			out[i] = taggedArg{"bool", strconv.FormatBool(v)}
		case time.Time:
			out[i] = taggedArg{"time", v.Format(time.RFC3339Nano)}
		case []byte:
			out[i] = taggedArg{"bytes", base64.StdEncoding.EncodeToString(v)}
		default:
			return nil, fmt.Errorf("%w: argument %d is a %T", errScopeArgType, i+1, a)
		}
	}
	return out, nil
}

func decodeScopeArgs(tagged []taggedArg) ([]any, error) {
	out := make([]any, len(tagged))
	for i, t := range tagged {
		var err error
		switch t.Type {
		case "nil":
			out[i] = nil
		case "int":
			out[i], err = strconv.ParseInt(t.Value, 10, 64)
		case "uint":
			out[i], err = strconv.ParseUint(t.Value, 10, 64)
		case "float":
			out[i], err = strconv.ParseFloat(t.Value, 64)
		case "string":
			out[i] = t.Value
		case "bool":
			out[i], err = strconv.ParseBool(t.Value)
		case "time":
			out[i], err = time.Parse(time.RFC3339Nano, t.Value)
		case "bytes":
			out[i], err = base64.StdEncoding.DecodeString(t.Value)
		default:
			err = fmt.Errorf("unknown type %q", t.Type)
		}
		if err != nil {
			return nil, fmt.Errorf("asaka: the job has a Scope argument %d that cannot be read: %w", i+1, err)
		}
	}
	return out, nil
}

// gateAlias stands for the alias of the joined table in the SQL of a labelGate.
const gateAlias = "gate_t"

// labelGate is the condition under which the rows of the target table of a
// relation column may be read: the tenant and the Scope of every Resource on
// that table (a row in the trash keeps its label). It goes into the ON of the LEFT JOIN that fetches the
// label, so the label of a row the user may not read is NULL, to the search and
// the sort too. A job has no user, so it is made when the export is asked for.
// SQL is written for PostgreSQL with its placeholders numbered from 1.
type labelGate struct {
	Table string
	FKCol string
	SQL   string
	Args  []any
}

// labelGatesOf makes the gate of every relation column of res for the user of ctx.
func (p *Panel) labelGatesOf(ctx context.Context, res *Resource) []labelGate {
	joins, _ := res.relationJoins()
	var gates []labelGate
	for _, j := range joins {
		all := p.resourcesForTable(j.table, "")
		if len(all) == 0 {
			continue
		}
		where, args, _ := p.appendTargetScope(ctx, all, gateAlias, nil, nil, 1)
		if len(where) == 0 {
			continue
		}
		gates = append(gates, labelGate{Table: j.table, FKCol: j.fkCol, SQL: strings.Join(where, " AND "), Args: args})
	}
	return gates
}

// joinSQLFor is buildJoinSQL with the gates of the user of ctx.
func (p *Panel) joinSQLFor(ctx context.Context, res *Resource, joins []relationJoin) (string, []any) {
	return buildJoinSQL(p.Dialect, joins, p.labelGatesOf(ctx, res))
}

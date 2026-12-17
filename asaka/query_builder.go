package asaka

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const maxQueryBuilderRules = 20

// QueryConstraint defines a single filterable column for a QueryBuilderFilter.
type QueryConstraint struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // "text", "number", "date", "select", "boolean"
	Options []Option `json:"options,omitempty"`
}

func QueryBuilderFilter(name, label string, constraints ...QueryConstraint) Filter {
	return Filter{
		Name:        name,
		Label:       label,
		Type:        "query_builder",
		Constraints: constraints,
	}
}

func TextConstraint(name, label string) QueryConstraint {
	return QueryConstraint{Name: name, Label: label, Type: "text"}
}

func NumberConstraint(name, label string) QueryConstraint {
	return QueryConstraint{Name: name, Label: label, Type: "number"}
}

func DateConstraint(name, label string) QueryConstraint {
	return QueryConstraint{Name: name, Label: label, Type: "date"}
}

func SelectConstraint(name, label string, options []Option) QueryConstraint {
	return QueryConstraint{Name: name, Label: label, Type: "select", Options: options}
}

func BooleanConstraint(name, label string) QueryConstraint {
	return QueryConstraint{Name: name, Label: label, Type: "boolean"}
}

type queryBuilderPayload struct {
	Combinator string             `json:"combinator"`
	Rules      []queryBuilderRule `json:"rules"`
}

type queryBuilderRule struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// buildQueryBuilderClause parses a serialized QueryBuilderFilter payload and
// returns a parameterized predicate, its arguments, and the next
// placeholder index. Unknown fields, invalid operators, malformed JSON, and
// rules beyond maxQueryBuilderRules are safely ignored.
func buildQueryBuilderClause(f Filter, rawJSON string, argIdx int, d Dialect) (string, []any, int) {
	if strings.TrimSpace(rawJSON) == "" || len(f.Constraints) == 0 {
		return "", nil, argIdx
	}

	var payload queryBuilderPayload
	if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil {
		return "", nil, argIdx
	}
	if len(payload.Rules) == 0 {
		return "", nil, argIdx
	}

	allowed := make(map[string]QueryConstraint, len(f.Constraints))
	for _, c := range f.Constraints {
		allowed[c.Name] = c
	}

	rules := payload.Rules
	if len(rules) > maxQueryBuilderRules {
		rules = rules[:maxQueryBuilderRules]
	}

	var parts []string
	var args []any
	nextIdx := argIdx

	for _, rule := range rules {
		c, ok := allowed[rule.Field]
		if !ok {
			continue
		}

		col := "base." + quoteIdent(c.Name)
		val := strings.TrimSpace(rule.Value)

		switch c.Type {
		case "text":
			switch rule.Op {
			case "contains":
				if val == "" {
					continue
				}
				parts = append(parts, d.ILIKE(col, fmt.Sprintf("$%d", nextIdx)))
				args = append(args, "%"+escapeLike(val)+"%")
				nextIdx++
			case "not_contains":
				if val == "" {
					continue
				}
				match := d.ILIKE(col, fmt.Sprintf("$%d", nextIdx))
				if d.Normalized() == DialectPostgres {
					match = strings.Replace(match, " ILIKE ", " NOT ILIKE ", 1)
				} else {
					match = "NOT (" + match + ")"
				}
				parts = append(parts, match)
				args = append(args, "%"+escapeLike(val)+"%")
				nextIdx++
			case "=", "!=":
				if val == "" {
					continue
				}
				parts = append(parts, fmt.Sprintf(`%s %s $%d`, col, rule.Op, nextIdx))
				args = append(args, val)
				nextIdx++
			case "starts_with":
				if val == "" {
					continue
				}
				parts = append(parts, d.ILIKE(col, fmt.Sprintf("$%d", nextIdx)))
				args = append(args, escapeLike(val)+"%")
				nextIdx++
			case "ends_with":
				if val == "" {
					continue
				}
				parts = append(parts, d.ILIKE(col, fmt.Sprintf("$%d", nextIdx)))
				args = append(args, "%"+escapeLike(val))
				nextIdx++
			case "is_blank":
				parts = append(parts, fmt.Sprintf(`(%s IS NULL OR %s = '')`, col, col))
			case "is_not_blank":
				parts = append(parts, fmt.Sprintf(`(%s IS NOT NULL AND %s != '')`, col, col))
			}

		case "number":
			switch rule.Op {
			case "=", "!=", ">", ">=", "<", "<=":
				numVal, err := strconv.ParseFloat(val, 64)
				if err != nil {
					continue
				}
				parts = append(parts, fmt.Sprintf(`%s %s $%d`, col, rule.Op, nextIdx))
				args = append(args, numVal)
				nextIdx++
			}

		case "date":
			switch rule.Op {
			case "=", "!=", ">", ">=", "<", "<=":
				if val == "" {
					continue
				}
				parts = append(parts, fmt.Sprintf(`%s %s $%d`, col, rule.Op, nextIdx))
				args = append(args, val)
				nextIdx++
			}

		case "select":
			switch rule.Op {
			case "=", "!=":
				if val == "" {
					continue
				}
				parts = append(parts, fmt.Sprintf(`%s %s $%d`, col, rule.Op, nextIdx))
				args = append(args, val)
				nextIdx++
			}

		case "boolean":
			switch rule.Op {
			case "is_true":
				parts = append(parts, fmt.Sprintf(`%s = TRUE`, col))
			case "is_false":
				parts = append(parts, fmt.Sprintf(`%s = FALSE`, col))
			}
		}
	}

	if len(parts) == 0 {
		return "", nil, argIdx
	}

	joiner := " AND "
	if strings.ToLower(strings.TrimSpace(payload.Combinator)) == "or" {
		joiner = " OR "
	}

	return "(" + strings.Join(parts, joiner) + ")", args, nextIdx
}

package asaka

import (
	"fmt"
	"slices"
	"strings"
)

// Condition operators for VisibleWhen, RequiredWhen, and DisabledWhen.
const (
	OpEq     = "=="
	OpNotEq  = "!="
	OpIn     = "in"
	OpNotIn  = "not_in"
	OpGt     = ">"
	OpLt     = "<"
	OpGte    = ">="
	OpLte    = "<="
	OpTruthy = "truthy"
	OpFalsy  = "falsy"
)

// Resource.PageMode options (empty defaults to PageModeModal).
const (
	PageModeModal     = "modal"
	PageModePage      = "page"
	PageModeSlideOver = "slideover"
)

// Resource.TableLayout options (empty defaults to TableLayoutTable).
const (
	TableLayoutTable = "table"
	TableLayoutGrid  = "grid"
	TableLayoutSplit = "split"
)

// RelationTab.Type options (empty defaults to RelationHasMany).
const (
	RelationHasMany       = "has_many"
	RelationHasOne        = "has_one"
	RelationBelongsToMany = "belongs_to_many"
)

// Callout tones (empty defaults to CalloutInfo).
const (
	CalloutInfo    = "info"
	CalloutSuccess = "success"
	CalloutWarning = "warning"
	CalloutDanger  = "danger"
)

// IsConditionOp reports whether op is one of Asaka's 10 supported condition operators.
func IsConditionOp(op string) bool {
	switch op {
	case OpEq, OpNotEq, OpIn, OpNotIn, OpGt, OpLt, OpGte, OpLte, OpTruthy, OpFalsy:
		return true
	}
	return false
}

// IsPageMode reports whether mode is a valid Resource.PageMode value (including empty default).
func IsPageMode(mode string) bool {
	switch mode {
	case "", PageModeModal, PageModePage, PageModeSlideOver:
		return true
	}
	return false
}

// IsTableLayout reports whether layout is a valid Resource.TableLayout value (including empty default).
func IsTableLayout(layout string) bool {
	switch layout {
	case "", TableLayoutTable, TableLayoutGrid, TableLayoutSplit:
		return true
	}
	return false
}

// IsRelationType reports whether kind is a valid RelationTab.Type value (including empty default).
func IsRelationType(kind string) bool {
	switch kind {
	case "", RelationHasMany, RelationHasOne, RelationBelongsToMany:
		return true
	}
	return false
}

// definitionErrors validates enum strings and condition operators across every
// resource, relation tab, action, and custom page registered on p so typos
// fail fast at application startup.
func (p *Panel) definitionErrors() []error {
	if p == nil {
		return nil
	}
	var errs []error
	checkActions := func(scope string, actions []Action) {
		for _, a := range actions {
			errs = append(errs, schemaConditionErrors(fmt.Sprintf("%s action %q", scope, a.Name), a.Form)...)
		}
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		resLabel := fmt.Sprintf("resource %q", res.Slug)
		if !IsPageMode(res.PageMode) {
			errs = append(errs, fmt.Errorf("asaka: %s: unknown PageMode %q (want %q, %q, or %q)", resLabel, res.PageMode, PageModeModal, PageModePage, PageModeSlideOver))
		}
		if !IsTableLayout(res.TableLayout) {
			errs = append(errs, fmt.Errorf("asaka: %s: unknown TableLayout %q (want %q, %q, or %q)", resLabel, res.TableLayout, TableLayoutTable, TableLayoutGrid, TableLayoutSplit))
		}
		errs = append(errs, schemaConditionErrors(resLabel, res.FormSchema)...)
		errs = append(errs, infolistConditionErrors(resLabel, res.InfolistSchema)...)
		checkActions(resLabel, res.HeaderActions)
		checkActions(resLabel, res.RowActions)
		checkActions(resLabel, res.BulkActions)
		for _, rel := range res.Relations {
			relScope := fmt.Sprintf("%s relation %q", resLabel, rel.Slug)
			if !IsRelationType(rel.Type) {
				errs = append(errs, fmt.Errorf("asaka: %s: unknown Type %q (want %q, %q, or %q)", relScope, rel.Type, RelationHasMany, RelationHasOne, RelationBelongsToMany))
			}
			errs = append(errs, schemaConditionErrors(relScope, rel.FormSchema)...)
		}
	}
	for _, page := range p.Pages {
		if page == nil {
			continue
		}
		pageScope := fmt.Sprintf("page %q", page.Slug)
		errs = append(errs, schemaConditionErrors(pageScope, page.FormSchema)...)
		errs = append(errs, infolistConditionErrors(pageScope, page.InfolistSchema)...)
		checkActions(pageScope, page.HeaderActions)
	}
	errs = append(errs, p.translatableErrors()...)
	return errs
}

func conditionOpError(scope, target string, cond *Condition) error {
	if cond == nil || IsConditionOp(cond.Op) {
		return nil
	}
	hint := "want ==, !=, in, not_in, >, <, >=, <=, truthy, or falsy"
	if cond.Op == "=" {
		hint = `did you mean "==" (asaka.OpEq)?`
	} else if cond.Op == "<>" {
		hint = `did you mean "!=" (asaka.OpNotEq)?`
	}
	return fmt.Errorf("asaka: %s: unknown condition operator %q on %s (%s)", scope, cond.Op, target, hint)
}

func schemaConditionErrors(scope string, nodes []SchemaNode) []error {
	var errs []error
	var walk func(ns []SchemaNode)
	walk = func(ns []SchemaNode) {
		for _, n := range ns {
			target := n.Kind
			if n.Field != nil && n.Field.Name != "" {
				target = fmt.Sprintf("field %q", n.Field.Name)
			} else if n.Label != "" {
				target = fmt.Sprintf("%s %q", n.Kind, n.Label)
			}
			for _, c := range []*Condition{n.Visibility, n.RequiredCond, n.DisabledCond} {
				if err := conditionOpError(scope, target, c); err != nil {
					errs = append(errs, err)
				}
			}
			if n.Field != nil && len(n.Field.CreateOptionForm) > 0 {
				errs = append(errs, schemaConditionErrors(fmt.Sprintf("%s field %q CreateOptionForm", scope, n.Field.Name), n.Field.CreateOptionForm)...)
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(nodes)
	return errs
}

func infolistConditionErrors(scope string, nodes []InfolistNode) []error {
	var errs []error
	var walk func(ns []InfolistNode)
	walk = func(ns []InfolistNode) {
		for _, n := range ns {
			target := n.Kind
			if n.Entry != nil && n.Entry.Name != "" {
				target = fmt.Sprintf("entry %q", n.Entry.Name)
			} else if n.Label != "" {
				target = fmt.Sprintf("%s %q", n.Kind, n.Label)
			}
			if err := conditionOpError(scope, target, n.Visibility); err != nil {
				errs = append(errs, err)
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(nodes)
	return errs
}

// suggestClosestColumn returns a friendly suggestion message listing either a
// close edit-distance match or the model's known columns.
func suggestClosestColumn(bad string, known []string) string {
	if len(known) == 0 {
		return ""
	}
	best := ""
	bestDist := 3 // suggest only within edit distance <= 2
	for _, candidate := range known {
		if d := levenshtein(strings.ToLower(bad), strings.ToLower(candidate)); d < bestDist {
			bestDist = d
			best = candidate
		}
	}
	if best != "" {
		return fmt.Sprintf(" (did you mean %q?)", best)
	}
	sorted := slices.Clone(known)
	slices.Sort(sorted)
	return fmt.Sprintf(" (model columns: %s)", strings.Join(sorted, ", "))
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			curr[j] = min(del, min(ins, sub))
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

// WithStrictModelColumns configures whether asaka.Package startup rejects any
// Column, saved Field, Filter, ReorderColumn, DefaultSort, or TableGroup on a
// Model-bound Resource that is not a field of its Go Model struct.
// Note: Panel.Doctor and asakatest.VerifyApp always check Model columns
// regardless of this setting.
func (p *Panel) WithStrictModelColumns(strict bool) *Panel {
	p.strictModelColumns = strict
	return p
}

// ValidateModels checks without a database connection that every column, saved
// form field, filter, reorder column, default sort, and table group on each
// Model-bound Resource exists on its Go Model struct.
func (p *Panel) ValidateModels() []DoctorIssue {
	if p == nil {
		return nil
	}
	var issues []DoctorIssue
	for _, res := range p.Resources {
		issues = append(issues, res.modelColumnIssues()...)
	}
	return issues
}

// modelColumnsError returns startup errors when strictModelColumns is enabled.
func (p *Panel) modelColumnsError() []error {
	if p == nil || !p.strictModelColumns {
		return nil
	}
	issues := p.ValidateModels()
	errs := make([]error, 0, len(issues))
	for _, issue := range issues {
		errs = append(errs, fmt.Errorf("asaka: resource %q (%s): %s", issue.Resource, issue.Location, issue.Message))
	}
	return errs
}

func (res *Resource) modelColumnIssues() []DoctorIssue {
	if res == nil || res.Model == nil {
		return nil
	}
	m := res.Model
	known := m.columnNames()
	modelName := m.modelType().String()
	resName := res.Slug
	if resName == "" {
		resName = res.Table
	}
	var issues []DoctorIssue
	badCol := func(loc, kind, col string) {
		issues = append(issues, DoctorIssue{
			Severity: "error",
			Resource: resName,
			Location: loc,
			Message:  fmt.Sprintf("%s %q is not a column on Model %s%s", kind, col, modelName, suggestClosestColumn(col, known)),
		})
	}

	for _, c := range res.Columns {
		if c.Name != "" && !m.hasColumn(c.Name) {
			badCol("column:"+c.Name, "column", c.Name)
		}
	}
	for _, f := range res.EffectiveFields() {
		if f.SkipSave || f.Name == "" {
			continue
		}
		if !m.hasColumn(f.Name) {
			badCol("field:"+f.Name, "field", f.Name)
		}
	}
	for _, flt := range res.Filters {
		switch flt.Type {
		case "", "select", "date_range", "number_range", "ternary":
			if flt.Name != "" && !m.hasColumn(flt.Name) {
				badCol("filter:"+flt.Name, "filter", flt.Name)
			}
		case "query_builder":
			for _, qc := range flt.Constraints {
				if qc.Name != "" && !m.hasColumn(qc.Name) {
					badCol("filter:"+flt.Name+"."+qc.Name, "query builder constraint", qc.Name)
				}
			}
		}
	}
	if res.ReorderColumn != "" && !m.hasColumn(res.ReorderColumn) {
		badCol("reorder_column", "ReorderColumn", res.ReorderColumn)
	}
	if res.DefaultSort != "" && !m.hasColumn(res.DefaultSort) {
		badCol("default_sort", "DefaultSort", res.DefaultSort)
	}
	for _, g := range res.Groups {
		if g.Column != "" && !m.hasColumn(g.Column) {
			badCol("group:"+g.Column, "TableGroup", g.Column)
		}
	}
	return issues
}

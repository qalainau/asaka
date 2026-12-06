package asaka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// GlobalSearchMode says how Cmd+K finds the rows of one Resource.
type GlobalSearchMode int

const (
	// SearchColumns matches the Searchable columns of the Resource with ILIKE
	// (the default).
	SearchColumns GlobalSearchMode = iota
	// SearchEngine asks the application's search engine (the framework's
	// go.laravel.com/search) for the keys, then reads the rows with Asaka's own
	// SQL. It needs Model, and the Model listed in laravel.Options.Searchable.
	// For a user who may not see a field (VisibleFor) that the engine indexes
	// as text, Cmd+K does not ask the engine, because a search for the field's
	// words would tell whether a row holds them; it searches the visible
	// columns, as SearchColumns does.
	SearchEngine
)

const (
	// globalSearchKeys is how many keys Cmd+K asks the engine for, and
	// globalSearchShown how many rows of a Resource it shows. The engine's
	// keys are read again with Asaka's SQL, which drops the rows that the
	// table no longer has or that the tenant does not own, so the engine is
	// asked for more than what is shown.
	globalSearchKeys  = 20
	globalSearchShown = 5
	// globalSearchEngineTimeout is how long the engine may take for one
	// Resource. It has a deadline of its own so that an engine that hangs
	// leaves time for the columns fallback and the Resources after it.
	globalSearchEngineTimeout = 2 * time.Second
)

// errEngineKeysGone says that the engine found keys but the table has none of
// those rows (they are deleted, or another tenant's), so the engine's top keys
// may hide rows that match.
var errEngineKeysGone = errors.New("none of the keys of the search engine is a row that can be shown")

// engineFailureLogged remembers the Resources whose engine failure is logged,
// so that a failing engine writes one line per Resource, not one per keystroke.
var engineFailureLogged sync.Map

type engineFailureKey struct {
	panel *Panel
	slug  string
}

// logEngineFailure logs err once for the Resource of the panel; a failure that
// is only "no row is left" is not an error and is not logged.
func (p *Panel) logEngineFailure(ctx context.Context, res *Resource, err error) {
	if errors.Is(err, errEngineKeysGone) {
		return
	}
	if _, seen := engineFailureLogged.LoadOrStore(engineFailureKey{p, res.Slug}, true); seen {
		return
	}
	slog.ErrorContext(ctx, "asaka: the search engine failed for Cmd+K, so the Resource is searched with its columns (logged once per Resource)", "resource", res.Slug, "error", err)
}

// searchWithEngine returns the rows of res that the search engine found for q,
// in the engine's order, at most globalSearchShown. The engine finds the keys
// (inside the tenant, when the Resource is tenant-scoped); the rows are read
// with Asaka's own SQL by those keys, with the tenant and the soft delete
// filter applied again, so what the engine returns is never trusted.
func (p *Panel) searchWithEngine(ctx context.Context, r *web.Request, conn *db.DB, res *Resource, q, joinSQL string, joinArgs []any, selectCols []string) ([]map[string]any, error) {
	tCol, tVal, scoped := p.tenantScope(r, res)
	engineCtx, cancel := context.WithTimeout(ctx, globalSearchEngineTimeout)
	keys, err := res.Model.searchKeys(engineCtx, q, tCol, tVal, scoped, globalSearchKeys)
	cancel()
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return nil, nil
	}

	order := make(map[string]int, len(keys))
	marks := make([]string, len(keys))
	args := append([]any{}, joinArgs...)
	for i, key := range keys {
		order[fmt.Sprint(sqlKey(key))] = i
		marks[i] = fmt.Sprintf("$%d", len(joinArgs)+i+1)
		args = append(args, sqlKey(key))
	}
	whereParts := []string{`base."id" IN (` + strings.Join(marks, ", ") + ")"}
	if res.SoftDeletes {
		whereParts = append(whereParts, `base."deleted_at" IS NULL`)
	}
	whereParts, args, _ = p.appendReadWhere(r, res, "base", whereParts, args, len(args)+1)

	querySQL, args := p.Dialect.RewriteSQLWithArgs(fmt.Sprintf(
		`SELECT %s FROM "%s" AS base%s WHERE %s`,
		strings.Join(selectCols, ", "), res.Table, joinSQL, strings.Join(whereParts, " AND "),
	), args...)
	rows, err := queryRowsAsMaps(ctx, conn, querySQL, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		// The engine's top keys are all rows to hide (an index that still holds
		// deleted rows can fill them): the columns may still find rows.
		return nil, errEngineKeysGone
	}
	position := func(row map[string]any) int {
		if i, ok := order[fmt.Sprint(row["id"])]; ok {
			return i
		}
		return len(keys)
	}
	slices.SortStableFunc(rows, func(a, b map[string]any) int { return position(a) - position(b) })
	if len(rows) > globalSearchShown {
		rows = rows[:globalSearchShown]
	}
	return rows, nil
}

// modelSearchErrors lists every Resource that uses SearchEngine and cannot:
// it has no Model, or the panel scopes by a tenant column that the model's
// search tags do not let a search filter by (the engine would return the top
// keys of every tenant, and the tenant's own rows could be left out of them).
func (p *Panel) modelSearchErrors() []error {
	var errs []error
	for _, res := range p.Resources {
		if res == nil || res.GlobalSearch != SearchEngine {
			continue
		}
		if res.Model == nil {
			errs = append(errs, fmt.Errorf("asaka: resource %q: GlobalSearch: asaka.SearchEngine needs a Model (Model: asaka.Model[T]()), because the search engine of Laravel for Go searches models", res.Slug))
			continue
		}
		if p.TenantColumn != "" && !res.SkipTenant && res.Model.hasColumn(p.TenantColumn) && !res.Model.searchFilterable(p.TenantColumn) {
			errs = append(errs, fmt.Errorf("asaka: resource %q: GlobalSearch: asaka.SearchEngine searches inside the tenant, so the %q field of %s needs a search tag with filterable, such as `search:\"filterable\"`", res.Slug, p.TenantColumn, res.Model.modelType()))
		}
	}
	return errs
}

// checkModelSearch panics for a Resource that modelSearchErrors refuses. Mount
// calls it, because TenantColumn may be set after Register.
func (p *Panel) checkModelSearch() {
	if errs := p.modelSearchErrors(); len(errs) > 0 {
		panic(errs[0].Error())
	}
}

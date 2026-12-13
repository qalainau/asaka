package asaka

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// WithBackupEnabled enables the experimental backup endpoint
// (GET {prefix}/backup.sql.gz).
//
// The endpoint streams a gzipped, data-only INSERT dump of the tables of the
// registered resources. It does not include schema, sequences, indexes or any
// table that is not a registered resource, so it is not a replacement for
// pg_dump or mysqldump. When tenancy is configured the dump is scoped to the
// requesting tenant and resources marked SkipTenant are left out. When RBAC is
// enabled only users holding the RBAC super-admin role may download it.
func (p *Panel) WithBackupEnabled(enabled bool) *Panel {
	p.BackupEnabled = enabled
	return p
}

// rbacRolesLoader loads a user's RBAC roles. It is a variable so tests can run
// without the PostgreSQL-only RBAC tables.
var rbacRolesLoader = loadUserRBACRoles

type backupTable struct {
	table     string
	tenantCol string
	tenantVal any
	// scopeCond is the Scope of the Resource of the table, as a condition in
	// Asaka's $n form (after the tenant's $1), with its arguments.
	scopeCond string
	scopeArgs []any
	// hidden are the columns that VisibleFor hides from the user of the request.
	hidden map[string]bool
}

type backupPlan struct {
	tables   []backupTable
	excluded []string
}

// handleStreamingBackup streams a gzipped, data-only INSERT dump of the
// registered resource tables to the response, one row at a time, without temp
// files or external tools. It is experimental and not a replacement for
// pg_dump or mysqldump: schema, sequences, indexes and non-resource tables are
// not included.
//
// Authorization and tenant resolution happen before streaming starts so a
// refusal is a real 403. Under RBAC only the super-admin role may download.
// With tenancy configured the dump is limited to the resolved tenant and
// SkipTenant (shared) resources are excluded. All reads run in one read-only
// transaction for a consistent snapshot. Any failure aborts the stream without
// the gzip trailer and without the "backup complete" line, so a partial dump
// is detectable.
func (p *Panel) handleStreamingBackup(r *web.Request) *web.Response {
	if !p.BackupEnabled {
		return web.Abort(http.StatusNotFound)
	}
	plan, resp := p.planBackup(r)
	if resp != nil {
		return resp
	}

	filename := fmt.Sprintf("asaka-backup-%s.sql.gz", time.Now().UTC().Format("20060102-150405"))
	conn := db.From(r.Context())

	return web.Stream(func(w io.Writer) error {
		return p.writeBackup(r.Context(), conn, w, plan)
	}).
		WithHeader("Content-Type", "application/gzip").
		WithHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
}

// planBackup runs every check that can refuse the download and decides which
// tables are dumped. It returns a non-nil response when the request is refused.
func (p *Panel) planBackup(r *web.Request) (*backupPlan, *web.Response) {
	if !p.backupAuthorized(r) {
		return nil, web.Abort(http.StatusForbidden)
	}

	plan := &backupPlan{}
	seen := make(map[string]bool)
	for _, res := range p.Resources {
		if res.Table == "" || seen[res.Table] {
			continue
		}
		seen[res.Table] = true

		// Every Resource on the table has a say: all must let the user view it,
		// their Scopes are ANDed and the columns that any hides are left out.
		all := p.resourcesForTable(res.Table, "")
		allowed := true
		for _, o := range all {
			if !o.Policy.AllowsView(r) || o.Policy.CanViewRecord != nil {
				allowed = false
			}
		}
		if !allowed {
			plan.excluded = append(plan.excluded, res.Table)
			continue
		}

		t := backupTable{table: res.Table, hidden: map[string]bool{}}
		if p.TenantColumn != "" {
			if res.SkipTenant {
				plan.excluded = append(plan.excluded, res.Table)
				continue
			}
			// A user of every tenant (AllTenants) is not scoped; one whose tenant cannot be told gets nothing.
			col, val, mode := p.tenantState(r, res)
			if mode == tenantUnresolved {
				return nil, web.Abort(http.StatusForbidden)
			}
			if mode == tenantOn {
				t.tenantCol, t.tenantVal = col, val
			}
		}
		next := 1
		if t.tenantCol != "" {
			next = 2
		}
		var conds []string
		for _, o := range all {
			for name := range collectRules(r, o.Columns, o.EffectiveFields(), o.InfolistSchema).hidden {
				t.hidden[name] = true
			}
			if rs := p.readScopeOf(r, o); rs != nil {
				var whereParts []string
				whereParts, t.scopeArgs, next = appendScopeCond(r, rs, o, "", conds, t.scopeArgs, next)
				conds = whereParts
			}
		}
		t.scopeCond = strings.Join(conds, " AND ")
		plan.tables = append(plan.tables, t)
	}
	return plan, nil
}

func (p *Panel) backupAuthorized(r *web.Request) bool {
	cfg := p.RBAC
	if cfg == nil || !cfg.Enabled {
		return true
	}
	userID := resolveRBACUserID(p, cfg, r)
	if userID == "" {
		return false
	}
	ctx, cancel := p.queryCtx(r.Context())
	defer cancel()
	roles, _, err := rbacRolesLoader(ctx, db.From(r.Context()), userID)
	if err != nil {
		return false
	}
	return slices.Contains(roles, cfg.superAdminRole())
}

// writeBackup writes the dump of plan to w. On any error it returns without
// closing the gzip stream, so the output is a truncated, unreadable archive.
func (p *Panel) writeBackup(ctx context.Context, conn *db.DB, w io.Writer, plan *backupPlan) error {
	d := p.Dialect.Normalized()

	var opts *sql.TxOptions
	if d != DialectSQLite {
		opts = &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	}
	tx, err := conn.Pool().BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("asaka backup: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	gz := gzip.NewWriter(w)
	put := func(s string) error {
		_, err := io.WriteString(gz, s)
		return err
	}

	header := fmt.Sprintf("-- Asaka Streaming SQL Backup (%s)\n-- Panel: %s (%d tables)\n-- Data-only INSERT dump of resource tables: no schema, sequences or indexes.\n",
		time.Now().UTC().Format(time.RFC3339), p.Title, len(plan.tables))
	if len(plan.excluded) > 0 {
		header += "-- Excluded (shared, not tenant-scoped): " + strings.Join(plan.excluded, ", ") + "\n"
	}
	if err := put(header + "\n"); err != nil {
		return err
	}

	var totalRows int64
	for _, t := range plan.tables {
		n, err := dumpBackupTable(ctx, tx, d, put, t)
		if err != nil {
			return fmt.Errorf("asaka backup: table %q: %w", t.table, err)
		}
		totalRows += n
	}

	if err := put(fmt.Sprintf("-- Asaka backup complete: %d tables, %d rows\n", len(plan.tables), totalRows)); err != nil {
		return err
	}
	return gz.Close()
}

func dumpBackupTable(ctx context.Context, tx *sql.Tx, d Dialect, put func(string) error, t backupTable) (int64, error) {
	if err := put("-- Table: " + t.table + "\n"); err != nil {
		return 0, err
	}
	var args []any
	if t.tenantCol != "" {
		args = append(args, t.tenantVal)
	}
	query := backupSelectSQL(d, t.table, t.tenantCol)
	if t.scopeCond != "" {
		// Only the rows that the Scope lets the user read are dumped.
		args = append(args, t.scopeArgs...)
		pg := "SELECT * FROM " + quoteIdent(t.table) + " WHERE "
		if t.tenantCol != "" {
			pg += quoteIdent(t.tenantCol) + " = $1 AND "
		}
		query, args = d.RewriteSQLWithArgs(pg+t.scopeCond, args...)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return 0, err
	}
	binary := make([]bool, len(cols))
	var kept []int
	var quoted []string
	for i, c := range cols {
		binary[i] = isBinaryColumnType(types[i].DatabaseTypeName())
		if t.hidden[c] {
			continue
		}
		kept = append(kept, i)
		quoted = append(quoted, d.QuoteIdent(c))
	}
	prefix := fmt.Sprintf("INSERT INTO %s (%s) VALUES (", d.QuoteIdent(t.table), strings.Join(quoted, ", "))

	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	lit := make([]string, len(kept))

	var n int64
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return n, err
		}
		for j, i := range kept {
			lit[j] = formatSQLLiteral(d, vals[i], binary[i])
		}
		if err := put(prefix + strings.Join(lit, ", ") + ");\n"); err != nil {
			return n, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	return n, put("\n")
}

// backupSelectSQL builds the per-table read, tenant-scoped when tenantCol is set.
func backupSelectSQL(d Dialect, table, tenantCol string) string {
	q := "SELECT * FROM " + d.QuoteIdent(table)
	if tenantCol != "" {
		q += " WHERE " + d.QuoteIdent(tenantCol) + " = " + d.Placeholder(1)
	}
	return q
}

func isBinaryColumnType(name string) bool {
	n := strings.ToUpper(name)
	return n == "BYTEA" || strings.Contains(n, "BLOB") || strings.Contains(n, "BINARY")
}

func formatSQLLiteral(d Dialect, v any, binary bool) string {
	if v == nil {
		return "NULL"
	}
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprintf("%v", x)
	case bool:
		if d.IsSQLite() {
			if x {
				return "1"
			}
			return "0"
		}
		if x {
			return "TRUE"
		}
		return "FALSE"
	case []byte:
		if binary {
			if d.Normalized() == DialectPostgres {
				return `'\x` + hex.EncodeToString(x) + `'::bytea`
			}
			return "X'" + hex.EncodeToString(x) + "'"
		}
		return quoteSQLString(d, string(x))
	case time.Time:
		return "'" + x.UTC().Format(time.RFC3339) + "'"
	default:
		return quoteSQLString(d, fmt.Sprintf("%v", x))
	}
}

func quoteSQLString(d Dialect, s string) string {
	if d.IsMySQL() {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

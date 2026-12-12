package main

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"go/format"
	"os"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/sqlite"
)

type dbColumnInfo struct {
	Name       string
	DataType   string
	Nullable   bool
	HasDefault bool
}

type dbForeignKey struct {
	Column      string
	RefTable    string
	RefColumn   string
	RefLabelCol string
}

func resolveDSN(flagDSN string) string {
	if v := strings.TrimSpace(flagDSN); v != "" {
		return normalizeDSN(v)
	}
	if v := strings.TrimSpace(os.Getenv("DATABASE_URL")); v != "" {
		return normalizeDSN(v)
	}
	if v := readEnvKey(".env", "DATABASE_URL"); v != "" {
		return normalizeDSN(v)
	}
	conn := strings.ToLower(readEnvKey(".env", "DB_CONNECTION"))
	if conn == "sqlite" {
		dbPath := readEnvKey(".env", "DB_DATABASE")
		if dbPath == "" {
			dbPath = "storage/database.sqlite"
		}
		return "sqlite:" + dbPath
	}
	return ""
}

func normalizeDSN(dsn string) string {
	lower := strings.ToLower(dsn)
	for _, prefix := range []string{"postgres://", "postgresql://", "mysql://", "mariadb://", "sqlite:"} {
		if strings.HasPrefix(lower, prefix) {
			return dsn
		}
	}
	if strings.HasPrefix(lower, "file:") {
		return "sqlite:" + strings.TrimPrefix(dsn, "file:")
	}
	if strings.HasSuffix(lower, ".sqlite") || strings.HasSuffix(lower, ".sqlite3") || strings.HasSuffix(lower, ".db") {
		return "sqlite:" + dsn
	}
	return dsn
}

func readEnvKey(path, key string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		if k != key {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		return strings.TrimSpace(val)
	}
	return ""
}

func introspectDatabaseTable(ctx context.Context, dsn, table string) ([]dbColumnInfo, map[string]dbForeignKey, error) {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	switch {
	case strings.HasPrefix(lower, "sqlite:"):
		return introspectSQLiteTable(ctx, dsn, table)
	case strings.HasPrefix(lower, "mysql://"), strings.HasPrefix(lower, "mariadb://"):
		return introspectMySQLTable(ctx, dsn, table)
	default:
		return introspectPostgresTable(ctx, dsn, table)
	}
}

func introspectSQLiteTable(ctx context.Context, dsn, table string) ([]dbColumnInfo, map[string]dbForeignKey, error) {
	sqlDB, _, err := sqlite.Driver.Open(db.Config{URL: dsn})
	if err != nil {
		return nil, nil, fmt.Errorf("connect to SQLite: %w", err)
	}
	defer sqlDB.Close()

	cols, err := readSQLiteColumns(ctx, sqlDB, table)
	if err != nil {
		return nil, nil, err
	}
	if len(cols) == 0 {
		return nil, nil, fmt.Errorf("table %q not found in SQLite database", table)
	}

	qTable := `"` + strings.ReplaceAll(table, `"`, `""`) + `"`
	fkRows, err := sqlDB.QueryContext(ctx, "PRAGMA foreign_key_list("+qTable+")")
	if err != nil {
		return cols, nil, nil
	}
	defer fkRows.Close()

	fks := map[string]dbForeignKey{}
	for fkRows.Next() {
		var id, seq int
		var refTable, fromCol, toCol, onUpdate, onDelete, match string
		if err := fkRows.Scan(&id, &seq, &refTable, &fromCol, &toCol, &onUpdate, &onDelete, &match); err != nil {
			continue
		}
		refCols, _ := readSQLiteColumns(ctx, sqlDB, refTable)
		fks[fromCol] = dbForeignKey{
			Column:      fromCol,
			RefTable:    refTable,
			RefColumn:   toCol,
			RefLabelCol: pickLabelFromCols(refCols),
		}
	}
	return cols, fks, nil
}

func readSQLiteColumns(ctx context.Context, sqlDB *sql.DB, table string) ([]dbColumnInfo, error) {
	qTable := `"` + strings.ReplaceAll(table, `"`, `""`) + `"`
	rows, err := sqlDB.QueryContext(ctx, "PRAGMA table_info("+qTable+")")
	if err != nil {
		return nil, fmt.Errorf("query SQLite columns for %q: %w", table, err)
	}
	defer rows.Close()

	var cols []dbColumnInfo
	for rows.Next() {
		var cid, notNull, pk int
		var name, dataType string
		var dflt *string
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("scan SQLite column metadata: %w", err)
		}
		cols = append(cols, dbColumnInfo{
			Name:       name,
			DataType:   dataType,
			Nullable:   notNull == 0 && pk == 0,
			HasDefault: (dflt != nil && strings.TrimSpace(*dflt) != "") || pk > 0,
		})
	}
	return cols, rows.Err()
}

func introspectMySQLTable(ctx context.Context, dsn, table string) ([]dbColumnInfo, map[string]dbForeignKey, error) {
	sqlDB, _, err := mysql.Driver.Open(db.Config{URL: dsn})
	if err != nil {
		return nil, nil, fmt.Errorf("connect to MySQL: %w", err)
	}
	defer sqlDB.Close()

	cols, err := readMySQLColumns(ctx, sqlDB, table)
	if err != nil {
		return nil, nil, err
	}
	if len(cols) == 0 {
		return nil, nil, fmt.Errorf("table %q not found in current MySQL schema", table)
	}

	fkRows, err := sqlDB.QueryContext(ctx, `
		SELECT column_name, referenced_table_name, referenced_column_name
		FROM information_schema.key_column_usage
		WHERE table_schema = DATABASE()
		  AND table_name = ?
		  AND referenced_table_name IS NOT NULL
	`, table)
	if err != nil {
		return cols, nil, nil
	}
	defer fkRows.Close()

	fks := map[string]dbForeignKey{}
	for fkRows.Next() {
		var fk dbForeignKey
		if err := fkRows.Scan(&fk.Column, &fk.RefTable, &fk.RefColumn); err != nil {
			continue
		}
		refCols, _ := readMySQLColumns(ctx, sqlDB, fk.RefTable)
		fk.RefLabelCol = pickLabelFromCols(refCols)
		fks[fk.Column] = fk
	}
	return cols, fks, nil
}

func readMySQLColumns(ctx context.Context, sqlDB *sql.DB, table string) ([]dbColumnInfo, error) {
	rows, err := sqlDB.QueryContext(ctx, `
		SELECT column_name, column_type, is_nullable, column_default, extra
		FROM information_schema.columns
		WHERE table_schema = DATABASE()
		  AND table_name = ?
		ORDER BY ordinal_position
	`, table)
	if err != nil {
		return nil, fmt.Errorf("query MySQL columns for %q: %w", table, err)
	}
	defer rows.Close()

	var cols []dbColumnInfo
	for rows.Next() {
		var name, colType, isNullable, extra string
		var dflt *string
		if err := rows.Scan(&name, &colType, &isNullable, &dflt, &extra); err != nil {
			return nil, fmt.Errorf("scan MySQL column metadata: %w", err)
		}
		cols = append(cols, dbColumnInfo{
			Name:       name,
			DataType:   colType,
			Nullable:   strings.EqualFold(isNullable, "YES"),
			HasDefault: (dflt != nil && strings.TrimSpace(*dflt) != "") || strings.Contains(strings.ToLower(extra), "auto_increment"),
		})
	}
	return cols, rows.Err()
}

func introspectPostgresTable(ctx context.Context, dsn, table string) ([]dbColumnInfo, map[string]dbForeignKey, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	defer conn.Close(ctx)

	colRows, err := conn.Query(ctx, `
		SELECT column_name, data_type, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = $1
		ORDER BY ordinal_position
	`, table)
	if err != nil {
		return nil, nil, fmt.Errorf("query columns for %q: %w", table, err)
	}
	defer colRows.Close()

	var cols []dbColumnInfo
	for colRows.Next() {
		var name, dataType, isNullable string
		var colDefault *string
		if err := colRows.Scan(&name, &dataType, &isNullable, &colDefault); err != nil {
			return nil, nil, fmt.Errorf("scan column metadata: %w", err)
		}
		cols = append(cols, dbColumnInfo{
			Name:       name,
			DataType:   dataType,
			Nullable:   strings.EqualFold(isNullable, "YES"),
			HasDefault: colDefault != nil && strings.TrimSpace(*colDefault) != "",
		})
	}
	if err := colRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read column metadata: %w", err)
	}
	if len(cols) == 0 {
		return nil, nil, fmt.Errorf("table %q not found in current schema", table)
	}

	fkRows, err := conn.Query(ctx, `
		SELECT
			kcu.column_name,
			ccu.table_name AS ref_table,
			ccu.column_name AS ref_column
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON tc.constraint_name = kcu.constraint_name
		 AND tc.table_schema = kcu.table_schema
		JOIN information_schema.constraint_column_usage ccu
		  ON ccu.constraint_name = tc.constraint_name
		 AND ccu.table_schema = tc.table_schema
		WHERE tc.constraint_type = 'FOREIGN KEY'
		  AND tc.table_schema = current_schema()
		  AND tc.table_name = $1
	`, table)
	if err != nil {
		return nil, nil, fmt.Errorf("query foreign keys for %q: %w", table, err)
	}
	defer fkRows.Close()

	var rawFKs []dbForeignKey
	for fkRows.Next() {
		var fk dbForeignKey
		if err := fkRows.Scan(&fk.Column, &fk.RefTable, &fk.RefColumn); err != nil {
			return nil, nil, fmt.Errorf("scan foreign key metadata: %w", err)
		}
		rawFKs = append(rawFKs, fk)
	}
	if err := fkRows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read foreign key metadata: %w", err)
	}

	fks := make(map[string]dbForeignKey, len(rawFKs))
	labelCache := make(map[string]string, len(rawFKs))
	for _, fk := range rawFKs {
		labelCol, ok := labelCache[fk.RefTable]
		if !ok {
			labelCol = pickDisplayLabelColumn(ctx, conn, fk.RefTable)
			labelCache[fk.RefTable] = labelCol
		}
		fk.RefLabelCol = labelCol
		fks[fk.Column] = fk
	}

	return cols, fks, nil
}

func pickDisplayLabelColumn(ctx context.Context, conn *pgx.Conn, refTable string) string {
	rows, err := conn.Query(ctx, `
		SELECT column_name, data_type
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = $1
		ORDER BY ordinal_position
	`, refTable)
	if err != nil {
		return "id"
	}
	defer rows.Close()

	type refCol struct {
		name     string
		dataType string
	}
	var refCols []refCol
	byName := make(map[string]bool)
	for rows.Next() {
		var name, dt string
		if err := rows.Scan(&name, &dt); err != nil {
			continue
		}
		refCols = append(refCols, refCol{name: name, dataType: strings.ToLower(dt)})
		byName[strings.ToLower(name)] = true
	}

	for _, preferred := range []string{"name", "company_name", "title", "label", "email"} {
		if byName[preferred] {
			return preferred
		}
	}

	for _, c := range refCols {
		switch c.dataType {
		case "character varying", "text", "character", "varchar", "citext":
			return c.name
		}
	}

	return "id"
}

func humanizeColumn(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	if len(parts) == 0 {
		return name
	}
	for i, p := range parts {
		lower := strings.ToLower(p)
		switch lower {
		case "id", "url", "sku", "vat", "ip":
			parts[i] = strings.ToUpper(lower)
		default:
			if len(p) > 0 {
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
	}
	return strings.Join(parts, " ")
}

func sanitizePackageName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == '-' || r == ' ' || r == '.' {
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "_")
	if s == "" {
		return "admin"
	}
	if unicode.IsDigit(rune(s[0])) {
		return "pkg_" + s
	}
	return s
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func isBooleanDBType(lowerType string) bool {
	return lowerType == "boolean" || lowerType == "bool" || lowerType == "tinyint(1)"
}

func isNumericDBType(lowerType string) bool {
	if isBooleanDBType(lowerType) {
		return false
	}
	base := lowerType
	if idx := strings.IndexByte(base, '('); idx > 0 {
		base = strings.TrimSpace(base[:idx])
	}
	base = strings.TrimSpace(strings.TrimSuffix(base, "unsigned"))
	switch base {
	case "integer", "int", "bigint", "smallint", "tinyint", "mediumint",
		"numeric", "decimal", "real", "float", "double", "double precision":
		return true
	default:
		return false
	}
}

func renderResourceFromDBSchema(pkg, singular, plural, slug, table string, cols []dbColumnInfo, fks map[string]dbForeignKey) string {
	return renderResourceFromSchema(pkg, singular, plural, slug, table, "", "", cols, fks)
}

func renderResourceFromSchema(pkg, singular, plural, slug, table, modelImportPath, modelExpr string, cols []dbColumnInfo, fks map[string]dbForeignKey) string {
	pkg = sanitizePackageName(pkg)

	var (
		softDeletes bool
		colExprs    []string
		filterExprs []string
		fieldExprs  []string
		infoExprs   []string
		constraints []string
	)

	for _, col := range cols {
		lowerName := strings.ToLower(col.Name)
		if lowerName == "deleted_at" {
			softDeletes = true
			continue
		}
		if lowerName == "id" {
			continue
		}
		if lowerName == "created_at" {
			colExprs = append(colExprs, fmt.Sprintf(`asaka.DateColumn(%q, "Created At").MakeSortable()`, col.Name))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.DateEntry(%q, "Created At").Node()`, col.Name))
			continue
		}
		if lowerName == "updated_at" {
			continue
		}

		lowerType := strings.ToLower(strings.TrimSpace(col.DataType))
		req := ""
		if !col.Nullable && !col.HasDefault {
			req = ".MakeRequired()"
		}

		if fk, isFK := fks[col.Name]; isFK {
			label := humanizeColumn(strings.TrimSuffix(col.Name, "_id"))
			refLabel := fk.RefLabelCol
			if refLabel == "" {
				refLabel = "id"
			}
			colExprs = append(colExprs, fmt.Sprintf(`asaka.BelongsToColumn(%q, %q, %q, %q).MakeSortable().MakeSearchable()`, col.Name, label, fk.RefTable, refLabel))
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.BelongsToSelect(%q, %q, %q, %q).MakeSearchable()%s.Node()`, col.Name, label, fk.RefTable, refLabel, req))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.InfolistEntry{Name: %q, Label: %q, Type: "belongs_to", RelationTable: %q, RelationLabelCol: %q}.Node()`, col.Name, label, fk.RefTable, refLabel))
			continue
		}

		label := humanizeColumn(col.Name)

		switch {
		case isBooleanDBType(lowerType):
			colExprs = append(colExprs, fmt.Sprintf(`asaka.BooleanColumn(%q, %q).MakeSortable()`, col.Name, label))
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.ToggleInput(%q, %q)%s.Node()`, col.Name, label, req))
			filterExprs = append(filterExprs, fmt.Sprintf(`asaka.TernaryFilter(%q, %q, "Yes", "No")`, col.Name, label))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.BooleanEntry(%q, %q).Node()`, col.Name, label))
			constraints = append(constraints, fmt.Sprintf(`asaka.BooleanConstraint(%q, %q)`, col.Name, label))

		case lowerType == "date":
			colExprs = append(colExprs, fmt.Sprintf(`asaka.DateColumn(%q, %q).MakeSortable()`, col.Name, label))
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.DateInput(%q, %q)%s.Node()`, col.Name, label, req))
			filterExprs = append(filterExprs, fmt.Sprintf(`asaka.DateRangeFilter(%q, %q)`, col.Name, label))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.DateEntry(%q, %q).Node()`, col.Name, label))
			constraints = append(constraints, fmt.Sprintf(`asaka.DateConstraint(%q, %q)`, col.Name, label))

		case strings.HasPrefix(lowerType, "timestamp") || strings.HasPrefix(lowerType, "datetime"):
			colExprs = append(colExprs, fmt.Sprintf(`asaka.DateColumn(%q, %q).MakeSortable()`, col.Name, label))
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.DateTimeInput(%q, %q)%s.Node()`, col.Name, label, req))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.DateEntry(%q, %q).Node()`, col.Name, label))
			constraints = append(constraints, fmt.Sprintf(`asaka.DateConstraint(%q, %q)`, col.Name, label))

		case isNumericDBType(lowerType):
			if containsAny(lowerName, "amount", "price", "cost", "sales", "total") {
				colExprs = append(colExprs, fmt.Sprintf(`asaka.MoneyColumn(%q, %q).MakeSortable().SummarizeSum()`, col.Name, label))
				filterExprs = append(filterExprs, fmt.Sprintf(`asaka.NumberRangeFilter(%q, %q)`, col.Name, label))
				infoExprs = append(infoExprs, fmt.Sprintf(`asaka.MoneyEntry(%q, %q).Node()`, col.Name, label))
			} else {
				colExprs = append(colExprs, fmt.Sprintf(`asaka.TextColumn(%q, %q).MakeSortable()`, col.Name, label))
				infoExprs = append(infoExprs, fmt.Sprintf(`asaka.TextEntry(%q, %q).Node()`, col.Name, label))
			}
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.NumberInput(%q, %q)%s.Node()`, col.Name, label, req))
			constraints = append(constraints, fmt.Sprintf(`asaka.NumberConstraint(%q, %q)`, col.Name, label))

		case lowerType == "json" || lowerType == "jsonb":
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.CodeEditorInput(%q, %q)%s.Node()`, col.Name, label, req))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.CodeEntry(%q, %q).Node()`, col.Name, label))

		case lowerName == "password":
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.PasswordInput(%q, %q)%s.Node()`, col.Name, label, req))

		case strings.Contains(lowerName, "email"):
			colExprs = append(colExprs, fmt.Sprintf(`asaka.TextColumn(%q, %q).MakeSortable().MakeSearchable()`, col.Name, label))
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.EmailInput(%q, %q)%s.Node()`, col.Name, label, req))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.TextEntry(%q, %q).MakeCopyable().Node()`, col.Name, label))
			constraints = append(constraints, fmt.Sprintf(`asaka.TextConstraint(%q, %q)`, col.Name, label))

		case containsAny(lowerName, "notes", "description", "body", "content"):
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.TextareaInput(%q, %q)%s.Node()`, col.Name, label, req))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.TextEntry(%q, %q).MakeSpanFull().Node()`, col.Name, label))
			constraints = append(constraints, fmt.Sprintf(`asaka.TextConstraint(%q, %q)`, col.Name, label))

		default:
			colExprs = append(colExprs, fmt.Sprintf(`asaka.TextColumn(%q, %q).MakeSortable().MakeSearchable()`, col.Name, label))
			fieldExprs = append(fieldExprs, fmt.Sprintf(`asaka.TextInput(%q, %q)%s.Node()`, col.Name, label, req))
			infoExprs = append(infoExprs, fmt.Sprintf(`asaka.TextEntry(%q, %q).Node()`, col.Name, label))
			constraints = append(constraints, fmt.Sprintf(`asaka.TextConstraint(%q, %q)`, col.Name, label))
		}
	}

	if len(constraints) > 0 {
		var qb strings.Builder
		qb.WriteString("asaka.QueryBuilderFilter(\"qb\", \"Query Builder\",\n")
		for _, c := range constraints {
			qb.WriteString("\t\t\t\t" + c + ",\n")
		}
		qb.WriteString("\t\t\t)")
		filterExprs = append(filterExprs, qb.String())
	}

	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	if modelImportPath != "" && modelImportPath != pkg {
		b.WriteString("import (\n")
		b.WriteString("\t\"github.com/qalainau/asaka/asaka\"\n")
		fmt.Fprintf(&b, "\t%q\n", modelImportPath)
		b.WriteString(")\n\n")
	} else {
		b.WriteString("import \"github.com/qalainau/asaka/asaka\"\n\n")
	}
	fmt.Fprintf(&b, "func %sResource() *asaka.Resource {\n", plural)
	b.WriteString("\treturn &asaka.Resource{\n")
	fmt.Fprintf(&b, "\t\tSlug: %q,\n", slug)
	if modelExpr != "" {
		fmt.Fprintf(&b, "\t\tModel: asaka.Model[%s](),\n", modelExpr)
	} else {
		fmt.Fprintf(&b, "\t\tTable: %q,\n", table)
	}
	fmt.Fprintf(&b, "\t\tLabel: %q,\n", plural)
	fmt.Fprintf(&b, "\t\tSingularLabel: %q,\n", singular)
	b.WriteString("\t\tIcon: \"file-text\",\n")
	b.WriteString("\t\tGroup: \"Management\",\n")
	b.WriteString("\t\tDefaultSort: \"id\",\n")
	b.WriteString("\t\tDefaultDir: \"desc\",\n")
	b.WriteString("\t\tPerPage: 25,\n")
	b.WriteString("\t\tHasViewPage: true,\n")
	if softDeletes {
		b.WriteString("\t\tSoftDeletes: true,\n")
	}

	b.WriteString("\t\tColumns: []asaka.Column{\n")
	for _, expr := range colExprs {
		fmt.Fprintf(&b, "\t\t\t%s,\n", expr)
	}
	b.WriteString("\t\t},\n")

	b.WriteString("\t\tFilters: []asaka.Filter{\n")
	for _, expr := range filterExprs {
		fmt.Fprintf(&b, "\t\t\t%s,\n", expr)
	}
	b.WriteString("\t\t},\n")

	b.WriteString("\t\tFormSchema: asaka.Schema(\n")
	fmt.Fprintf(&b, "\t\t\tasaka.Section(%q,\n", singular+" Details")
	for _, expr := range fieldExprs {
		fmt.Fprintf(&b, "\t\t\t\t%s,\n", expr)
	}
	b.WriteString("\t\t\t).WithColumns(2),\n")
	b.WriteString("\t\t),\n")

	b.WriteString("\t\tInfolistSchema: asaka.Infolist(\n")
	fmt.Fprintf(&b, "\t\t\tasaka.InfoSection(%q,\n", singular+" Details")
	for _, expr := range infoExprs {
		fmt.Fprintf(&b, "\t\t\t\t%s,\n", expr)
	}
	b.WriteString("\t\t\t).WithColumns(2),\n")
	b.WriteString("\t\t),\n")

	b.WriteString("\t}\n")
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return b.String()
	}
	return string(formatted)
}

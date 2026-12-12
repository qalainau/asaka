package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"go.laravel.com/db"
)

type parsedGoModel struct {
	Name      string
	PkgName   string
	TableName string
	Columns   []dbColumnInfo
	FKs       map[string]dbForeignKey
}

// readGoModulePath reads the `module <path>` directive from goModPath.
func readGoModulePath(goModPath string) string {
	f, err := os.Open(goModPath)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			if idx := strings.Index(mod, "//"); idx >= 0 {
				mod = strings.TrimSpace(mod[:idx])
			}
			if idx := strings.IndexAny(mod, " \t"); idx > 0 {
				mod = mod[:idx]
			}
			return strings.Trim(mod, `"`)
		}
	}
	return ""
}

// resolveModelImportPath computes the Go import path for modelDir relative to
// the nearest go.mod starting at cwd (or modelDir).
func resolveModelImportPath(modelDir string) string {
	absModelDir, err := filepath.Abs(modelDir)
	if err != nil {
		return ""
	}
	dir := absModelDir
	for {
		goMod := filepath.Join(dir, "go.mod")
		if modPath := readGoModulePath(goMod); modPath != "" {
			rel, relErr := filepath.Rel(dir, absModelDir)
			if relErr != nil || rel == "." {
				return modPath
			}
			return modPath + "/" + filepath.ToSlash(rel)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

type rawModelStruct struct {
	name      string
	pkg       string
	st        *ast.StructType
	tableName string
}

// introspectGoModelDir parses all non-test Go files in modelDir, locates the
// target struct (matching singularName case-insensitively), extracts its DB
// columns/types/nullability/defaults, and resolves *_id foreign keys against
// sibling structs in the same directory.
func introspectGoModelDir(modelDir, singularName string) (*parsedGoModel, error) {
	entries, err := os.ReadDir(modelDir)
	if err != nil {
		return nil, fmt.Errorf("read models directory %q: %w", modelDir, err)
	}

	fset := token.NewFileSet()
	structs := map[string]*rawModelStruct{}
	customTables := map[string]string{}
	var pkgName string

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		fullPath := filepath.Join(modelDir, entry.Name())
		fileAST, parseErr := parser.ParseFile(fset, fullPath, nil, 0)
		if parseErr != nil {
			return nil, fmt.Errorf("parse %s: %w", fullPath, parseErr)
		}
		if pkgName == "" {
			pkgName = fileAST.Name.Name
		}

		for _, decl := range fileAST.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					structs[ts.Name.Name] = &rawModelStruct{
						name: ts.Name.Name,
						pkg:  fileAST.Name.Name,
						st:   st,
					}
				}
			case *ast.FuncDecl:
				// Detect `func (M) TableName() string { return "..." }`
				if d.Name.Name != "TableName" || d.Recv == nil || len(d.Recv.List) == 0 || d.Body == nil {
					continue
				}
				recvName := receiverTypeName(d.Recv.List[0].Type)
				if recvName == "" {
					continue
				}
				if lit := extractReturnedStringLiteral(d.Body); lit != "" {
					customTables[recvName] = lit
				}
			}
		}
	}

	for name, rs := range structs {
		if tbl, ok := customTables[name]; ok {
			rs.tableName = tbl
		} else {
			rs.tableName = db.TableName(name)
		}
	}

	var target *rawModelStruct
	if exact, ok := structs[singularName]; ok {
		target = exact
	} else {
		for _, rs := range structs {
			if strings.EqualFold(rs.name, singularName) {
				target = rs
				break
			}
		}
	}
	if target == nil {
		return nil, fmt.Errorf("struct %q not found in %s", singularName, modelDir)
	}

	// Build helper map from table_name / singular snake_case -> struct for FK matching.
	bySingularSnake := map[string]*rawModelStruct{}
	for _, rs := range structs {
		bySingularSnake[modelFieldToSnake(rs.name)] = rs
	}

	cols := extractStructColumns(target.st, structs)
	if len(cols) == 0 {
		return nil, fmt.Errorf("struct %s in %s has no exported database fields", target.name, modelDir)
	}

	fks := map[string]dbForeignKey{}
	for _, col := range cols {
		if !strings.HasSuffix(col.Name, "_id") || col.Name == "tenant_id" {
			continue
		}
		prefix := strings.TrimSuffix(col.Name, "_id")
		if relStruct, ok := bySingularSnake[prefix]; ok {
			relCols := extractStructColumns(relStruct.st, structs)
			fks[col.Name] = dbForeignKey{
				Column:      col.Name,
				RefTable:    relStruct.tableName,
				RefColumn:   "id",
				RefLabelCol: pickLabelFromCols(relCols),
			}
		}
	}

	return &parsedGoModel{
		Name:      target.name,
		PkgName:   target.pkg,
		TableName: target.tableName,
		Columns:   cols,
		FKs:       fks,
	}, nil
}

func receiverTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverTypeName(e.X)
	default:
		return ""
	}
}

func extractReturnedStringLiteral(body *ast.BlockStmt) string {
	for _, stmt := range body.List {
		ret, ok := stmt.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			continue
		}
		lit, ok := ret.Results[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		val, err := strconv.Unquote(lit.Value)
		if err == nil {
			return val
		}
	}
	return ""
}

func extractStructColumns(st *ast.StructType, known map[string]*rawModelStruct) []dbColumnInfo {
	var cols []dbColumnInfo
	if st == nil || st.Fields == nil {
		return cols
	}
	for _, field := range st.Fields.List {
		tag := parseStructTag(field.Tag)
		dbTag := tag.Get("db")
		if dbTag == "-" {
			continue
		}
		// Embedded struct handling (e.g. model.Model, Timestamps).
		if len(field.Names) == 0 {
			embName := embeddedTypeName(field.Type)
			if embName == "Model" {
				// go.laravel.com/model.Model carries relation metadata, not DB columns.
				continue
			}
			if emb, ok := known[embName]; ok && emb.st != st {
				cols = append(cols, extractStructColumns(emb.st, known)...)
			}
			continue
		}

		dataType, nullable := classifyGoTypeExpr(field.Type)
		colOverride, hasDefault := parseDBTag(dbTag)
		jsonHidden := tag.Get("json") == "-"

		for _, ident := range field.Names {
			if !ident.IsExported() {
				continue
			}
			colName := colOverride
			if colName == "" {
				colName = modelFieldToSnake(ident.Name)
			}
			// Skip internal auth hashes/tokens hidden via json:"-" (keep "password" only if needed, or skip token hashes).
			if jsonHidden && (strings.Contains(colName, "token") || strings.Contains(colName, "hash") || strings.Contains(colName, "secret")) {
				continue
			}
			if colName == "id" {
				hasDefault = true
			}
			cols = append(cols, dbColumnInfo{
				Name:       colName,
				DataType:   dataType,
				Nullable:   nullable,
				HasDefault: hasDefault,
			})
		}
	}
	return cols
}

func parseStructTag(lit *ast.BasicLit) reflect.StructTag {
	if lit == nil || lit.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return reflect.StructTag(s)
}

func parseDBTag(tag string) (colName string, hasDefault bool) {
	if tag == "" {
		return "", false
	}
	parts := strings.Split(tag, ",")
	colName = strings.TrimSpace(parts[0])
	for _, opt := range parts[1:] {
		switch strings.TrimSpace(opt) {
		case "default", "auto":
			hasDefault = true
		}
	}
	return colName, hasDefault
}

func embeddedTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return embeddedTypeName(e.X)
	case *ast.SelectorExpr:
		return e.Sel.Name
	default:
		return ""
	}
}

func classifyGoTypeExpr(expr ast.Expr) (dataType string, nullable bool) {
	switch e := expr.(type) {
	case *ast.StarExpr:
		dt, _ := classifyGoTypeExpr(e.X)
		return dt, true
	case *ast.ArrayType, *ast.MapType:
		return "jsonb", true
	case *ast.IndexExpr:
		// Generic types like db.JSON[T], sql.Null[T]
		base := exprQualifiedName(e.X)
		if strings.HasSuffix(base, "JSON") {
			return "jsonb", false
		}
		if strings.Contains(base, "Null") {
			dt, _ := classifyGoTypeExpr(e.Index)
			return dt, true
		}
		return "character varying", false
	case *ast.IndexListExpr:
		return "jsonb", true
	case *ast.SelectorExpr:
		full := exprQualifiedName(e)
		switch full {
		case "time.Time":
			return "timestamp with time zone", false
		case "date.Date":
			return "date", false
		case "numeric.Decimal", "decimal.Decimal":
			return "numeric", false
		case "json.RawMessage":
			return "jsonb", true
		case "sql.NullString":
			return "character varying", true
		case "sql.NullInt64", "sql.NullInt32", "sql.NullInt16":
			return "bigint", true
		case "sql.NullFloat64":
			return "double precision", true
		case "sql.NullBool":
			return "boolean", true
		case "sql.NullTime":
			return "timestamp with time zone", true
		case "uuid.UUID", "ulid.ULID":
			return "character varying", false
		}
		if strings.HasPrefix(e.Sel.Name, "Null") {
			return "character varying", true
		}
		return "character varying", false
	case *ast.Ident:
		switch e.Name {
		case "bool":
			return "boolean", false
		case "int", "int8", "int16", "int32", "int64",
			"uint", "uint8", "uint16", "uint32", "uint64":
			return "bigint", false
		case "float32", "float64":
			return "double precision", false
		case "string":
			return "character varying", false
		default:
			return "character varying", false
		}
	default:
		return "character varying", false
	}
}

func exprQualifiedName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		left := exprQualifiedName(e.X)
		if left == "" {
			return e.Sel.Name
		}
		return left + "." + e.Sel.Name
	default:
		return ""
	}
}

// modelFieldToSnake matches Laravel for Go's struct field -> snake_case column naming
// (properly handling acronyms like ID -> id, UserID -> user_id, URLCol -> url_col).
func modelFieldToSnake(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func pickLabelFromCols(cols []dbColumnInfo) string {
	byName := map[string]bool{}
	for _, c := range cols {
		byName[strings.ToLower(c.Name)] = true
	}
	for _, preferred := range []string{"name", "company_name", "title", "label", "email", "code"} {
		if byName[preferred] {
			return preferred
		}
	}
	for _, c := range cols {
		if c.Name != "id" && strings.Contains(c.DataType, "char") {
			return c.Name
		}
	}
	return "id"
}

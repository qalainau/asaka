package asaka

import (
	"context"
	"database/sql"
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/search"
)

// ModelBinding connects a Resource to a Laravel for Go model, so that writes
// made in the panel run the model's hooks and dispatch its events. Create one
// with Model and set it as Resource.Model.
//
// This file and model_policy.go (for the Scope of Abilities) are the only
// places in the package that import go.laravel.com/model.
type ModelBinding interface {
	table() string
	keyColumn() string
	integerKey() bool
	hasTimestamps() bool
	hasColumn(column string) bool
	columnNames() []string
	nullable(column string) bool
	modelType() reflect.Type
	parseKey(raw string) (any, bool)
	searchKeys(ctx context.Context, terms, tenantColumn string, tenantValue any, tenantScoped bool, limit int) ([]any, error)
	searchFilterable(column string) bool
	searchText(column string) bool
	create(ctx context.Context, values map[string]any, audit createAuditFunc) (key any, fieldErrs map[string]string, err error)
	update(ctx context.Context, key any, values map[string]any, scope recordScope, audit auditFunc, guard versionGuard) (fieldErrs map[string]string, err error)
	version(ctx context.Context, key any, scope recordScope) (string, error)
	snapshotRecord(ctx context.Context, key any, scope recordScope) (map[string]any, error)
	delete(ctx context.Context, key any, scope recordScope, soft bool, audit auditFunc) error
	bulkDelete(ctx context.Context, keys []any, scope recordScope, soft bool, audit bulkAuditFunc) (deleted int, err error)
	restore(ctx context.Context, key any, scope recordScope, audit auditFunc) error
	forceDelete(ctx context.Context, key any, scope recordScope, audit auditFunc) error
}

// recordScope narrows the rows a write may touch. The tenant column and value
// go into the same query that loads the row, so another tenant's key is a
// not-found, never a row to check afterwards.
type recordScope struct {
	tenantColumn string
	tenantValue  any
	// liveOnly skips soft-deleted rows.
	liveOnly bool
	// trashedOnly takes only soft-deleted rows.
	trashedOnly bool
	// deny reads no row: the panel scopes by tenant and cannot tell which.
	deny bool
	// versionSkip are the columns that the version of a record leaves out: the
	// ones hidden from the user.
	versionSkip map[string]bool
	// read is the Scope of the Resource's ModelPolicy for the request, as a
	// func(*model.Builder[T]) *model.Builder[T]; nil when there is none.
	read any
}

// fieldChange is one column that a write changed, with its value before and after.
type fieldChange struct {
	Column string
	Old    any
	New    any
}

// auditFunc runs inside the write's transaction after the model write.
type auditFunc func(ctx context.Context, changes []fieldChange) error

// createAuditFunc runs inside the create's transaction with the new key.
type createAuditFunc func(ctx context.Context, key any) error

// bulkAuditFunc runs inside the bulk write's transaction after the last row.
type bulkAuditFunc func(ctx context.Context, deleted int) error

// Model binds a Resource to the model T. The table, the key and the timestamp
// columns come from T, and every write the panel makes for the Resource goes
// through model.Create, model.Update and model.Delete.
func Model[T any]() ModelBinding {
	t := reflect.TypeFor[T]()
	key, err := model.KeyField(t)
	if err != nil {
		panic(fmt.Sprintf("asaka: Model[%s]: %v", t, err))
	}

	b := &binding[T]{
		tableName: db.TableName(t.Name()),
		keyIndex:  key.Index,
		keyType:   key.Type,
		columns:   map[string][]int{},
	}
	if named, ok := reflect.New(t).Interface().(interface{ TableName() string }); ok {
		b.tableName = named.TableName()
	}
	for _, f := range db.Fields(t) {
		b.columns[f.Column] = f.Index
		if slices.Equal(f.Index, key.Index) {
			b.keyCol = f.Column
		}
	}
	switch key.Type.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		b.integer = true
	}
	for _, col := range []string{"created_at", "updated_at"} {
		idx, ok := b.columns[col]
		if !ok || !isTimeType(t.FieldByIndex(idx).Type) {
			b.timestamps = false
			return b
		}
		b.timestamps = true
	}
	return b
}

func isTimeType(t reflect.Type) bool {
	return t == reflect.TypeFor[time.Time]() || t == reflect.TypeFor[*time.Time]()
}

type binding[T any] struct {
	tableName  string
	keyCol     string
	keyIndex   []int
	keyType    reflect.Type
	integer    bool
	timestamps bool
	columns    map[string][]int
}

func (b *binding[T]) table() string           { return b.tableName }
func (b *binding[T]) keyColumn() string       { return b.keyCol }
func (b *binding[T]) integerKey() bool        { return b.integer }
func (b *binding[T]) hasTimestamps() bool     { return b.timestamps }
func (b *binding[T]) hasColumn(c string) bool { _, ok := b.columns[c]; return ok }
func (b *binding[T]) columnNames() []string {
	out := make([]string, 0, len(b.columns))
	for col := range b.columns {
		out = append(out, col)
	}
	slices.Sort(out)
	return out
}

// nullable reports whether the field of the column can hold NULL. Only a plain
// scalar without a Scanner, and time.Time, cannot; anything else may (a pointer,
// an interface, a slice or map, a Null type, a type that implements sql.Scanner
// or embeds one, any other struct), and so does a type that is not known.
func (b *binding[T]) nullable(c string) bool {
	idx, ok := b.columns[c]
	if !ok {
		return false
	}
	return typeNullable(reflect.TypeFor[T]().FieldByIndex(idx).Type)
}

func typeNullable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
		return true
	}
	if strings.HasPrefix(t.Name(), "Null") || t.Implements(scannerType) || reflect.PointerTo(t).Implements(scannerType) {
		return true
	}
	if t == reflect.TypeFor[time.Time]() {
		return false
	}
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return false
	}
	return true
}
func (b *binding[T]) modelType() reflect.Type { return reflect.TypeFor[T]() }

// parseKey converts the {id} of a URL into the type of the model's key. An
// integer key becomes an int64; any other key is parsed into the key's own
// type, so that an invalid uuid is a not-found rather than a database error.
func (b *binding[T]) parseKey(raw string) (any, bool) {
	if b.integer {
		n, err := strconv.ParseInt(raw, 10, 64)
		return n, err == nil
	}
	if raw == "" {
		return nil, false
	}
	v := reflect.New(b.keyType)
	if u, ok := v.Interface().(encoding.TextUnmarshaler); ok {
		if u.UnmarshalText([]byte(raw)) != nil {
			return nil, false
		}
		return v.Elem().Interface(), true
	}
	if b.keyType.Kind() == reflect.String {
		v.Elem().SetString(raw)
		return v.Elem().Interface(), true
	}
	return nil, false
}

// searchKeys asks the application's search engine for the keys of the models
// that match terms, best match first, at most limit. A search of a tenant-scoped
// Resource filters by the tenant column in the engine as well, with the tenant
// in the type of the field that the search tags are on (the tenant of the
// tenancy mode is a string, and an engine compares typed values). A model that
// is not in Searchable is an error of the search; an application with no search
// at all panics, and the panic (with its stack) is returned as an error too.
func (b *binding[T]) searchKeys(ctx context.Context, terms, tenantColumn string, tenantValue any, tenantScoped bool, limit int) (keys []any, err error) {
	defer func() {
		if v := recover(); v != nil {
			keys, err = nil, fmt.Errorf("the search panicked: %v\n%s", v, debug.Stack())
		}
	}()
	q := search.Query[T](terms)
	if tenantScoped {
		value, err := b.searchValue(tenantColumn, tenantValue)
		if err != nil {
			return nil, err
		}
		q = q.WhereEq(tenantColumn, value)
	}
	return q.Limit(limit).Keys(ctx)
}

// searchTagged returns the struct whose search tags declare the index: the
// document that the model's SearchDocument method returns, or the model.
func (b *binding[T]) searchTagged() reflect.Type {
	t := reflect.TypeFor[T]()
	if method, ok := reflect.PointerTo(t).MethodByName("SearchDocument"); ok {
		if mt := method.Type; mt.NumIn() == 2 && mt.NumOut() == 2 && mt.Out(0).Kind() == reflect.Struct {
			return mt.Out(0)
		}
	}
	return t
}

// searchField returns the field of column in the struct with the search tags.
func (b *binding[T]) searchField(column string) (reflect.StructField, bool) {
	tagged := b.searchTagged()
	for _, f := range db.Fields(tagged) {
		if f.Column == column {
			return tagged.FieldByIndex(f.Index), true
		}
	}
	return reflect.StructField{}, false
}

// searchValue returns v as a value of the type of the field of column.
func (b *binding[T]) searchValue(column string, v any) (any, error) {
	sf, ok := b.searchField(column)
	if !ok {
		return v, nil
	}
	t := sf.Type
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	out := reflect.New(t).Elem()
	if err := fill(out, v); err != nil {
		return nil, fmt.Errorf("the tenant %v cannot be given to the search engine as a %s: %w", v, t, err)
	}
	return out.Interface(), nil
}

// searchFilterable reports whether the field of column, in the struct with the
// search tags (the model, or its SearchDocument), has a search tag with
// filterable, which a search needs to filter by it.
func (b *binding[T]) searchFilterable(column string) bool {
	sf, ok := b.searchField(column)
	if !ok {
		return false
	}
	for opt := range strings.SplitSeq(sf.Tag.Get("search"), ",") {
		if strings.TrimSpace(opt) == "filterable" {
			return true
		}
	}
	return false
}

// searchText reports whether the field of column, in the struct with the search
// tags, is indexed for its words: it has a search tag with something besides
// filterable and sortable (text, prefix, fulltext, a weight), and the tag is not "-".
func (b *binding[T]) searchText(column string) bool {
	sf, ok := b.searchField(column)
	if !ok {
		return false
	}
	tag := strings.TrimSpace(sf.Tag.Get("search"))
	if tag == "" || tag == "-" {
		return false
	}
	for opt := range strings.SplitSeq(tag, ",") {
		switch strings.TrimSpace(opt) {
		case "filterable", "sortable", "":
		default:
			return true
		}
	}
	return false
}

// sqlKey turns a key from parseKey into a value that a query can bind.
func sqlKey(key any) any {
	switch k := key.(type) {
	case nil, int64, string:
		return key
	case int:
		return int64(k)
	case fmt.Stringer:
		return k.String()
	}
	if v := reflect.ValueOf(key); v.Kind() == reflect.String {
		return v.String()
	}
	return key
}

func (b *binding[T]) query(scope recordScope) *model.Builder[T] {
	q := model.Query[T]()
	if scope.tenantColumn != "" {
		q = q.WhereEq(scope.tenantColumn, scope.tenantValue)
	}
	if narrow, ok := scope.read.(func(*model.Builder[T]) *model.Builder[T]); ok {
		q = q.Scope(narrow)
	}
	if scope.deny {
		q = q.WhereRaw("1 = 0")
	}
	if scope.liveOnly {
		q = q.WhereNull("deleted_at")
	}
	if scope.trashedOnly {
		q = q.WhereNotNull("deleted_at")
	}
	return q
}

func (b *binding[T]) find(ctx context.Context, key any, scope recordScope) (T, error) {
	return b.query(scope).Find(ctx, sqlKey(key))
}

func (b *binding[T]) keyOf(m *T) any {
	f := reflect.ValueOf(m).Elem().FieldByIndex(b.keyIndex)
	switch f.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return f.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(f.Uint())
	}
	return f.Interface()
}

func (b *binding[T]) create(ctx context.Context, values map[string]any, audit createAuditFunc) (any, map[string]string, error) {
	var m T
	root := reflect.ValueOf(&m).Elem()
	errs := map[string]string{}
	for col, raw := range values {
		idx, ok := b.columns[col]
		if !ok {
			errs[col] = "is not a column of the model"
			continue
		}
		field, err := fieldByIndexAlloc(root, idx)
		if err == nil {
			err = fill(field, raw)
		}
		if err != nil {
			errs[col] = err.Error()
		}
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}
	// A transaction makes the Created listeners run after the commit, so an
	// error of a listener is not reported for a row that is already stored.
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Create(ctx, &m); err != nil {
			return err
		}
		if audit == nil {
			return nil
		}
		return audit(ctx, b.keyOf(&m))
	})
	if err != nil {
		return nil, nil, err
	}
	return b.keyOf(&m), nil, nil
}

// fromRow builds a *T for a ModelPolicy from the values that the database
// returned, without a query. They are the raw values of the scan, under the
// aliases of cols (the model's sorted columns), not the display values of a
// list. A column that the row lacks is an error: a zero field would be read by
// a policy as a fact.
func (b *binding[T]) fromRow(ctx context.Context, row map[string]any, cols []string) (*T, error) {
	var m T
	root := reflect.ValueOf(&m).Elem()
	for i, col := range cols {
		raw, ok := row[policyColumnAlias(i)]
		if !ok {
			return nil, fmt.Errorf("the row has no column %q", col)
		}
		field, err := fieldByIndexAlloc(root, b.columns[col])
		if err == nil {
			err = fillRaw(ctx, field, raw)
		}
		if err != nil {
			return nil, fmt.Errorf("column %q: %w", col, err)
		}
	}
	return &m, nil
}

// fillRaw puts a value as the database driver returned it into field, as the
// framework's own queries do: a column that is a sql.Scanner (db.JSON, uuid,
// decimals) scans it, an encrypted one is decrypted with the application's
// encrypter, and a pointer is allocated for any value but NULL (so "" stays "").
func fillRaw(ctx context.Context, field reflect.Value, raw any) error {
	t := field.Type()
	if raw == nil {
		field.SetZero()
		return nil
	}
	if t.Kind() == reflect.Pointer {
		p := reflect.New(t.Elem())
		if err := fillRaw(ctx, p.Elem(), raw); err != nil {
			return err
		}
		field.Set(p)
		return nil
	}
	if reflect.PointerTo(t).Implements(encryptedType) {
		var payload string
		switch v := raw.(type) {
		case string:
			payload = v
		case []byte:
			payload = string(v)
		default:
			return fmt.Errorf("an encrypted column holds text, not %T", raw)
		}
		enc, err := crypt.From(ctx)
		if err != nil {
			return err
		}
		return field.Addr().Interface().(interface {
			Decrypt(*crypt.Encrypter, string) error
		}).Decrypt(enc, payload)
	}
	rv := reflect.ValueOf(raw)
	if rv.Type().AssignableTo(t) {
		field.Set(rv)
		return nil
	}
	if reflect.PointerTo(t).Implements(scannerType) {
		return field.Addr().Interface().(sql.Scanner).Scan(raw)
	}
	switch t.Kind() {
	case reflect.Bool:
		switch v := raw.(type) {
		case int64:
			field.SetBool(v != 0)
			return nil
		case int:
			field.SetBool(v != 0)
			return nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
			field.Set(rv.Convert(t))
			return nil
		}
	case reflect.String:
		if b, ok := raw.([]byte); ok {
			field.SetString(string(b))
			return nil
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			switch v := raw.(type) {
			case string:
				field.SetBytes([]byte(v))
				return nil
			}
		}
	}
	if b, ok := raw.([]byte); ok {
		raw = string(b)
	}
	return fill(field, raw)
}

// typedValues converts form values into values of the model's field types.
func (b *binding[T]) typedValues(values map[string]any) (db.Values, map[string]string) {
	out := make(db.Values, len(values))
	errs := map[string]string{}
	t := reflect.TypeFor[T]()
	for col, raw := range values {
		if col == b.keyCol {
			continue
		}
		idx, ok := b.columns[col]
		if !ok {
			errs[col] = "is not a column of the model"
			continue
		}
		v := reflect.New(t.FieldByIndex(idx).Type).Elem()
		if err := fill(v, raw); err != nil {
			errs[col] = err.Error()
			continue
		}
		out[col] = v.Interface()
	}
	return out, errs
}

// update writes values to the record. With a guard, the row is locked first
// and the guard sees its version before anything is written.
func (b *binding[T]) update(ctx context.Context, key any, values map[string]any, scope recordScope, audit auditFunc, guard versionGuard) (map[string]string, error) {
	vals, errs := b.typedValues(values)
	if len(errs) > 0 {
		return errs, nil
	}
	return nil, db.Transaction(ctx, func(ctx context.Context) error {
		if guard == nil {
			m, err := b.find(ctx, key, scope)
			if err != nil {
				return err
			}
			return b.write(ctx, &m, vals, audit)
		}
		m, err := b.findLocked(ctx, key, scope)
		if err != nil {
			return err
		}
		if err := guard(ctx, b.versionOf(ctx, &m, scope.versionSkip)); err != nil {
			return err
		}
		return b.write(ctx, &m, vals, audit)
	})
}

// findLocked is find with the row locked until the transaction ends (FOR
// UPDATE; a no-op on SQLite, whose transactions already hold the write lock).
func (b *binding[T]) findLocked(ctx context.Context, key any, scope recordScope) (T, error) {
	return b.query(scope).LockForUpdate().Find(ctx, sqlKey(key))
}

// versionOf is the version of a record: a hash of every column of the model.
func (b *binding[T]) versionOf(ctx context.Context, m *T, skip map[string]bool) string {
	return hashRow(ctx, b.snapshot(m), skip)
}

func (b *binding[T]) version(ctx context.Context, key any, scope recordScope) (string, error) {
	m, err := b.find(ctx, key, scope)
	if err != nil {
		return "", err
	}
	return b.versionOf(ctx, &m, scope.versionSkip), nil
}

// write runs model.Update and hands the columns that really changed to audit.
func (b *binding[T]) write(ctx context.Context, m *T, vals db.Values, audit auditFunc) error {
	before := b.snapshot(m)
	if err := model.Update(ctx, m, vals); err != nil {
		return err
	}
	if audit == nil {
		return nil
	}
	return audit(ctx, b.changes(before, b.snapshot(m)))
}

func (b *binding[T]) softDeleteValues(deleted bool) (db.Values, error) {
	var raw any
	if deleted {
		raw = time.Now()
	}
	vals, errs := b.typedValues(map[string]any{"deleted_at": raw})
	if len(errs) > 0 {
		return nil, fmt.Errorf("asaka: deleted_at: %s", errs["deleted_at"])
	}
	return vals, nil
}

func (b *binding[T]) delete(ctx context.Context, key any, scope recordScope, soft bool, audit auditFunc) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if soft {
			scope.liveOnly = true
		}
		m, err := b.find(ctx, key, scope)
		if err != nil {
			return err
		}
		if soft {
			if err := callDeleting(ctx, &m); err != nil {
				return err
			}
			vals, err := b.softDeleteValues(true)
			if err != nil {
				return err
			}
			return b.write(ctx, &m, vals, audit)
		}
		if err := model.Delete(ctx, &m); err != nil {
			return err
		}
		if audit == nil {
			return nil
		}
		return audit(ctx, nil)
	})
}

func (b *binding[T]) restore(ctx context.Context, key any, scope recordScope, audit auditFunc) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		m, err := b.find(ctx, key, scope)
		if err != nil {
			return err
		}
		vals, err := b.softDeleteValues(false)
		if err != nil {
			return err
		}
		return b.write(ctx, &m, vals, audit)
	})
}

// callDeleting runs the Deleting hook of m before a soft delete, which
// model.Delete would have run for a hard one. A soft delete is an update, so
// no Deleted event follows.
func callDeleting[T any](ctx context.Context, m *T) error {
	if h, ok := any(m).(model.DeletingHook); ok {
		return h.Deleting(ctx)
	}
	return nil
}

func (b *binding[T]) forceDelete(ctx context.Context, key any, scope recordScope, audit auditFunc) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		scope.trashedOnly = true
		m, err := b.find(ctx, key, scope)
		if err != nil {
			return err
		}
		if err := model.Delete(ctx, &m); err != nil {
			return err
		}
		if audit == nil {
			return nil
		}
		return audit(ctx, nil)
	})
}

func (b *binding[T]) bulkDelete(ctx context.Context, keys []any, scope recordScope, soft bool, audit bulkAuditFunc) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = sqlKey(k)
	}
	deleted := 0
	err := db.Transaction(ctx, func(ctx context.Context) error {
		deleted = 0
		if soft {
			scope.liveOnly = true
		}
		models, err := b.query(scope).WhereIn(b.keyCol, args).Get(ctx)
		if err != nil {
			return err
		}
		for i := range models {
			if soft {
				if err := callDeleting(ctx, &models[i]); err != nil {
					return err
				}
				vals, err := b.softDeleteValues(true)
				if err != nil {
					return err
				}
				err = model.Update(ctx, &models[i], vals)
				if err != nil {
					return err
				}
			} else if err := model.Delete(ctx, &models[i]); err != nil {
				return err
			}
			deleted++
		}
		if audit == nil {
			return nil
		}
		return audit(ctx, deleted)
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// snapshot copies the value of every column of m.
func (b *binding[T]) snapshot(m *T) map[string]any {
	root := reflect.ValueOf(m).Elem()
	out := make(map[string]any, len(b.columns))
	for col, idx := range b.columns {
		f, err := root.FieldByIndexErr(idx)
		if err != nil {
			continue
		}
		if f.Kind() == reflect.Pointer && !f.IsNil() {
			p := reflect.New(f.Type().Elem())
			p.Elem().Set(f.Elem())
			out[col] = p.Interface()
			continue
		}
		out[col] = f.Interface()
	}
	return out
}

// changes lists the columns whose value differs, without updated_at.
func (b *binding[T]) changes(before, after map[string]any) []fieldChange {
	var out []fieldChange
	for col, old := range before {
		if col == "updated_at" {
			continue
		}
		if now := after[col]; !sameValue(old, now) {
			out = append(out, fieldChange{Column: col, Old: old, New: now})
		}
	}
	slices.SortFunc(out, func(a, c fieldChange) int { return strings.Compare(a.Column, c.Column) })
	return out
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	case *time.Time:
		y, ok := b.(*time.Time)
		return ok && (x == nil && y == nil || x != nil && y != nil && x.Equal(*y))
	}
	return reflect.DeepEqual(a, b)
}

// fieldByIndexAlloc is FieldByIndex that allocates nil embedded struct pointers.
func fieldByIndexAlloc(v reflect.Value, index []int) (reflect.Value, error) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !v.CanSet() {
					return reflect.Value{}, fmt.Errorf("cannot set an embedded struct")
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, nil
}

var encryptedType = reflect.TypeFor[interface {
	Decrypt(*crypt.Encrypter, string) error
}]()

var (
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	scannerType         = reflect.TypeFor[sql.Scanner]()
	timeType            = reflect.TypeFor[time.Time]()
)

var timeLayouts = []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"}

// fill puts a validated form value into field. Asaka holds a form value as a
// string, an int64, a bool, nil or a JSON string, and the field can be any type
// a model uses: framework docs say not to validate a form into the model, so
// the conversion is done here, one column at a time.
func fill(field reflect.Value, val any) error {
	t := field.Type()
	if val == nil {
		field.SetZero()
		return nil
	}
	if t.Kind() == reflect.Pointer {
		if s, ok := val.(string); ok && s == "" {
			field.SetZero()
			return nil
		}
		p := reflect.New(t.Elem())
		if err := fill(p.Elem(), val); err != nil {
			return err
		}
		field.Set(p)
		return nil
	}
	if v := reflect.ValueOf(val); v.Type().AssignableTo(t) {
		field.Set(v)
		return nil
	}
	if reflect.PointerTo(t).Implements(encryptedType) {
		// A crypt.Encrypted[T] holds the plain value in Value; the write encrypts it.
		return fill(field.FieldByName("Value"), val)
	}
	if s, ok := val.(string); ok {
		return fillString(field, s)
	}
	if reflect.PointerTo(t).Implements(scannerType) {
		return field.Addr().Interface().(sql.Scanner).Scan(val)
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, field.Addr().Interface()); err != nil {
		return fmt.Errorf("%v isn't a valid %s", val, t)
	}
	return nil
}

func fillString(field reflect.Value, s string) error {
	t := field.Type()
	if t == timeType {
		s = strings.TrimSpace(s)
		if s == "" {
			field.SetZero()
			return nil
		}
		for _, layout := range timeLayouts {
			if tm, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
				field.Set(reflect.ValueOf(tm))
				return nil
			}
		}
		return fmt.Errorf("%q isn't a date or time", s)
	}
	if s == "" && t.Kind() != reflect.String {
		field.SetZero()
		return nil
	}
	ptr := reflect.PointerTo(t)
	if ptr.Implements(textUnmarshalerType) {
		return field.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(s))
	}
	if ptr.Implements(scannerType) {
		return field.Addr().Interface().(sql.Scanner).Scan(s)
	}
	switch t.Kind() {
	case reflect.String:
		field.SetString(s)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil || field.OverflowInt(n) {
			return fmt.Errorf("%q isn't a whole number", s)
		}
		field.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
		if err != nil || field.OverflowUint(n) {
			return fmt.Errorf("%q isn't a positive whole number", s)
		}
		field.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return fmt.Errorf("%q isn't a number", s)
		}
		field.SetFloat(f)
	case reflect.Bool:
		v, err := strconv.ParseBool(strings.TrimSpace(s))
		if err != nil {
			return fmt.Errorf("%q isn't true or false", s)
		}
		field.SetBool(v)
	case reflect.Slice, reflect.Map, reflect.Struct, reflect.Interface, reflect.Array:
		if err := json.Unmarshal([]byte(s), field.Addr().Interface()); err != nil {
			return fmt.Errorf("%q isn't valid JSON for %s", s, t)
		}
	default:
		return fmt.Errorf("%s can't be filled from a string", t)
	}
	return nil
}

// readScope is the Scope of a ModelPolicy for one request: what the panel adds
// to every query of the Resource's rows.
type readScope struct {
	// deny says that no row may be read (a visitor under Abilities, whose
	// Scope is not called).
	deny bool
	// query narrows a model query: a func(*model.Builder[T]) *model.Builder[T]
	// of the Resource's model, for recordScope.
	query any
	// sql is the Scope as a query of the keys, for the paths that run SQL.
	sql func(ctx context.Context) (string, []any, error)
}

// newReadScope turns the Scope of Abilities (guests false) or GuestAbilities
// (guests true) into the function that makes a readScope for a request. A Scope
// that returns nil or panics narrows to no rows, and is logged.
func newReadScope[T, U any](guests bool, scope func(context.Context, *U, *model.Builder[T]) *model.Builder[T]) func(context.Context) *readScope {
	if scope == nil {
		return nil
	}
	none := func(q *model.Builder[T]) *model.Builder[T] { return q.WhereRaw("1 = 0") }
	return func(ctx context.Context) *readScope {
		user := scopeUser[U](ctx)
		if user == nil && !guests {
			return &readScope{deny: true, query: none}
		}
		narrow := func(q *model.Builder[T]) *model.Builder[T] {
			if out, ok := runScope(ctx, user, scope, q); ok {
				return out
			}
			return none(q)
		}
		return &readScope{
			query: narrow,
			sql: func(ctx context.Context) (string, []any, error) {
				return model.Query[T]().Scope(narrow).Select("id").ToSQL(ctx)
			},
		}
	}
}

// scopeUser is the logged-in user of ctx, or nil for a visitor, a context that
// has no authentication and a user of another type (auth.User panics for the last two).
func scopeUser[U any](ctx context.Context) (user *U) {
	defer func() {
		if recover() != nil {
			user = nil
		}
	}()
	return auth.User[U](ctx)
}

func runScope[T, U any](ctx context.Context, user *U, scope func(context.Context, *U, *model.Builder[T]) *model.Builder[T], q *model.Builder[T]) (out *model.Builder[T], ok bool) {
	defer func() {
		if v := recover(); v != nil {
			slog.ErrorContext(ctx, "asaka: the Scope of a ModelPolicy panicked, so the Resource shows no rows", "model", reflect.TypeFor[T]().String(), "panic", fmt.Sprint(v))
			out, ok = nil, false
		}
	}()
	out = scope(ctx, user, q)
	if out == nil {
		slog.ErrorContext(ctx, "asaka: the Scope of a ModelPolicy returned nil, so the Resource shows no rows", "model", reflect.TypeFor[T]().String())
		return nil, false
	}
	return out, true
}

// snapshotRecord reads typed values for comparisons with an activity audit.
func (b *binding[T]) snapshotRecord(ctx context.Context, key any, scope recordScope) (map[string]any, error) {
	m, err := b.find(ctx, key, scope)
	if err != nil {
		return nil, err
	}
	return b.snapshot(&m), nil
}

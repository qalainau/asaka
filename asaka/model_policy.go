package asaka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// Abilities are the auth.Ability policies of your application for one model,
// the ones you already call with auth.Can in your handlers. Give them to
// ModelPolicy to use them as the Policy of a Resource:
//
//	Model: asaka.Model[models.Order](),
//	Policy: asaka.ModelPolicy(asaka.Abilities[models.Order, models.User]{
//		ViewAny: policies.ViewAnyOrder, // func() auth.Ability[models.User]
//		View:    policies.ViewOrder,    // func(*models.Order) auth.Ability[models.User]
//		Create:  policies.CreateOrder,
//		Update:  policies.UpdateOrder,
//		Delete:  policies.DeleteOrder,
//		Scope: func(_ context.Context, user *models.User, q *model.Builder[models.Order]) *model.Builder[models.Order] {
//			return q.Where("team_id", "=", user.TeamID)
//		},
//	}),
//
// T is the model of the Resource and U is the type of your user. A field that
// is nil allows the action, as a nil function of Policy does. Use
// GuestAbilities for abilities that return an auth.GuestAbility.
//
// Scope narrows which rows the user may read at all, the way a policy scope
// does in Laravel: write it with the same model.Builder methods (Where,
// WhereIn, ...) that you use in your handlers. The panel adds it to every
// query that reads or writes the Resource's rows: the list, its counts and
// summaries, the tabs and the navigation count, the bulk selection ("select
// all" too), Cmd+K, the CSV and PDF exports (a queued export carries it in its
// job), the View and Edit pages, the related lists and the parent check of a
// relation, the options of a select or belongs_to field that points at this
// Resource's table, the stale-data watch, the backup, and every update,
// delete, restore, force delete and reorder. A record outside the scope is
// not found (404) for the user, as a record of another tenant is.
//
// A visitor who is not logged in gets no rows from an Abilities Scope, which
// the panel does not call. Scope returning nil, or panicking, gives no rows too
// (the panel logs it). The panel does not apply Scope to what only adds rows
// (creating, importing, "create option") or to the check that a unique value is
// free: the database enforces that for every row, whoever may see it.
//
// A queued CSV export (WithQueuedCSV) carries the SQL of the Scope and its
// arguments in the job. The arguments have to be integers, floats, strings,
// bools, time.Time, []byte or nil; a Scope with any other value is not queued.
type Abilities[T, U any] struct {
	ViewAny func() auth.Ability[U]
	View    func(*T) auth.Ability[U]
	Create  func() auth.Ability[U]
	Update  func(*T) auth.Ability[U]
	Delete  func(*T) auth.Ability[U]
	Scope   func(ctx context.Context, user *U, q *model.Builder[T]) *model.Builder[T]
}

// GuestAbilities is Abilities for abilities that return an auth.GuestAbility,
// which also run for a visitor who is not logged in (with a nil user). Go has
// no field type that holds both kinds of function, so a Resource uses one of
// the two types. To put an Ability among GuestAbilities, wrap it so that it
// refuses a guest:
//
//	Update: func(o *models.Order) auth.GuestAbility[models.User] {
//		ability := policies.UpdateOrder(o)
//		return func(ctx context.Context, user *models.User) error {
//			if user == nil {
//				return auth.Allow(false)
//			}
//			return ability(ctx, user)
//		}
//	},
type GuestAbilities[T, U any] struct {
	ViewAny func() auth.GuestAbility[U]
	View    func(*T) auth.GuestAbility[U]
	Create  func() auth.GuestAbility[U]
	Update  func(*T) auth.GuestAbility[U]
	Delete  func(*T) auth.GuestAbility[U]
	// Scope is the read scope of Abilities (see there). The panel calls it for
	// a visitor who is not logged in too, with a nil user.
	Scope func(ctx context.Context, user *U, q *model.Builder[T]) *model.Builder[T]
}

// ModelAbilities is Abilities or GuestAbilities.
type ModelAbilities interface {
	modelPolicy() Policy
}

// ModelPolicy returns the Policy that runs your abilities:
//
//	ViewAny -> CanView, View -> CanViewRecord, Create -> CanCreate,
//	Update -> CanUpdateRecord, Delete -> CanDeleteRecord.
//
// A record ability gets a *T built once for the row from the values the
// database returned for every column of the model (the panel reads them all for
// the Resource and sends only the columns you show), without another query.
// The panel denies when it cannot build the *T, when the ability returns an
// error that is not a denial (the error is logged) and when it panics. An
// ability that returns auth.DenyAsNotFound() makes the record's pages answer
// 404 instead of 403. A visitor who is not
// logged in is denied an auth.Ability, so a panel with no authentication denies
// all. The Resource needs Model: asaka.Model[T](); Mount and asaka.Package
// refuse any other.
//
// Roles (WithRBAC) and an Action's Authorize still apply: all of them have to
// allow.
func ModelPolicy(a ModelAbilities) Policy {
	return a.modelPolicy()
}

// policyAlias starts the names under which the panel reads the columns of the
// model for a ModelPolicy: __ap0, __ap1, ... by position in the model's sorted
// columns. They are short (PostgreSQL cuts a name at 63 bytes) and a model
// column that starts with it is refused at startup. The keys policyBuilt and
// policyDeny live in the same row and go with the columns.
const (
	policyAlias = "__ap"
	policyBuilt = policyAlias + "Built"
	policyDeny  = policyAlias + "Deny"
	// policyDenyMsg is what an ability said with auth.Deny("..."); a bulk run shows it as the reason.
	policyDenyMsg = policyAlias + "DenyMsg"
)

// modelPolicyInfo says which model a ModelPolicy is for, so that the panel
// can check the Resource's Model and read all the columns of the model.
type modelPolicyInfo struct {
	typ     reflect.Type
	columns []string
	// scope builds the read scope of the Scope function for the user of ctx;
	// nil when the abilities have no Scope.
	scope func(ctx context.Context) *readScope
}

func policyColumnAlias(i int) string { return fmt.Sprintf("%s%d", policyAlias, i) }

func (a Abilities[T, U]) modelPolicy() Policy {
	return buildModelPolicy[T, U](a.ViewAny, a.View, a.Create, a.Update, a.Delete, newReadScope(false, a.Scope))
}

func (a GuestAbilities[T, U]) modelPolicy() Policy {
	return buildModelPolicy[T, U](a.ViewAny, a.View, a.Create, a.Update, a.Delete, newReadScope(true, a.Scope))
}

func buildModelPolicy[T, U any, A ~func(context.Context, *U) error](viewAny func() A, view func(*T) A, create func() A, update, del func(*T) A, scope func(context.Context) *readScope) Policy {
	b := Model[T]().(*binding[T])
	cols := make([]string, 0, len(b.columns))
	for col := range b.columns {
		cols = append(cols, col)
	}
	slices.Sort(cols)
	return Policy{
		CanView:         resourceCheck[U]("ViewAny", viewAny),
		CanCreate:       resourceCheck[U]("Create", create),
		CanViewRecord:   recordCheck[T, U](b, cols, "View", view),
		CanUpdateRecord: recordCheck[T, U](b, cols, "Update", update),
		CanDeleteRecord: recordCheck[T, U](b, cols, "Delete", del),
		model:           &modelPolicyInfo{typ: reflect.TypeFor[T](), columns: cols, scope: scope},
	}
}

func resourceCheck[U any, A ~func(context.Context, *U) error](name string, f func() A) func(*web.Request) bool {
	if f == nil {
		return nil
	}
	return func(r *web.Request) bool {
		allowed, _, _ := abilityAllows[U, A](r, name, f)
		return allowed
	}
}

func recordCheck[T, U any, A ~func(context.Context, *U) error](b *binding[T], cols []string, name string, f func(*T) A) func(*web.Request, map[string]any) bool {
	if f == nil {
		return nil
	}
	return func(r *web.Request, record map[string]any) bool {
		m, ok := record[policyBuilt].(*T)
		if !ok {
			var err error
			if m, err = b.fromRow(r, record, cols); err != nil {
				slog.ErrorContext(r, "asaka: ModelPolicy could not build the model from the row, so it denies", "ability", name, "model", reflect.TypeFor[T]().String(), "error", err)
				return false
			}
			record[policyBuilt] = m
		}
		allowed, status, msg := abilityAllows[U, A](r, name, func() A { return f(m) })
		if !allowed {
			record[policyDeny] = status
			record[policyDenyMsg] = msg
		}
		return allowed
	}
}

// abilityAllows runs the ability for the user of r. Anything but a plain "yes"
// is a "no": a denial (with its status), an error (logged), a panic (logged;
// the framework panics for a request that has no authentication) and a missing
// request.
func abilityAllows[U any, A ~func(context.Context, *U) error](r *web.Request, name string, ability func() A) (allowed bool, status int, message string) {
	if r == nil {
		return false, http.StatusForbidden, ""
	}
	defer func() {
		if v := recover(); v != nil {
			slog.ErrorContext(r, "asaka: a ModelPolicy ability panicked, so it denies", "ability", name, "panic", fmt.Sprint(v))
			allowed, status, message = false, http.StatusForbidden, ""
		}
	}()
	err := auth.Authorize[U, A](r, ability())
	if err == nil {
		return true, 0, ""
	}
	var denial *auth.Denial
	if errors.As(err, &denial) {
		// auth.Allow(false) and a denial with no text carry the framework's own
		// words, not the application's, so they are not a reason.
		msg := denial.Message
		if msg == "This action is unauthorized." || msg == http.StatusText(denial.Status) {
			msg = ""
		}
		return false, denial.Status, msg
	}
	slog.ErrorContext(r, "asaka: a ModelPolicy ability failed, so it denies", "ability", name, "error", err)
	return false, http.StatusForbidden, ""
}

// selectColumnsForPolicy is selectColumnsAliased plus, for a Resource with a
// ModelPolicy, every column of the model under its alias.
func (res *Resource) selectColumnsForPolicy(joins []relationJoin) []string {
	cols := res.selectColumnsAliased(joins)
	if res.Policy.model == nil {
		return cols
	}
	for i, col := range res.Policy.model.columns {
		cols = append(cols, fmt.Sprintf(`base."%s" AS "%s"`, col, policyColumnAlias(i)))
	}
	return cols
}

// stripPolicyColumns removes what only the policy needs from record.
func (res *Resource) stripPolicyColumns(record map[string]any) {
	if res.Policy.model == nil {
		return
	}
	for key := range record {
		if strings.HasPrefix(key, policyAlias) {
			delete(record, key)
		}
	}
}

// withoutPolicyColumns is record without them, as a copy when there are some.
func (res *Resource) withoutPolicyColumns(record map[string]any) map[string]any {
	if res.Policy.model == nil || record == nil {
		return record
	}
	clean := make(map[string]any, len(record))
	for key, v := range record {
		if !strings.HasPrefix(key, policyAlias) {
			clean[key] = v
		}
	}
	return clean
}

// denied is the response for a record that the policy refused: 403, or 404 for
// an ability that denied with auth.DenyAsNotFound.
func (res *Resource) denied(record map[string]any) *web.Response {
	if status, _ := record[policyDeny].(int); status == http.StatusNotFound {
		return web.Abort(http.StatusNotFound)
	}
	return web.Abort(http.StatusForbidden)
}

// modelPolicyError reports a ModelPolicy that does not match the Resource's
// Model, or nil.
func (res *Resource) modelPolicyError() error {
	mp := res.Policy.model
	if mp == nil {
		return nil
	}
	if res.Model == nil {
		return fmt.Errorf("asaka: resource %q: its Policy is a ModelPolicy of %s, but the resource has no Model; set Model: asaka.Model[%[2]s]()", res.Slug, mp.typ)
	}
	if got := res.Model.modelType(); got != mp.typ {
		return fmt.Errorf("asaka: resource %q: its Policy is a ModelPolicy of %s, but its Model is %s; use the same model in both", res.Slug, mp.typ, got)
	}
	for _, col := range mp.columns {
		if strings.HasPrefix(col, policyAlias) {
			return fmt.Errorf("asaka: resource %q: the column %q of %s starts with %q, which a ModelPolicy uses for its own aliases; rename the column", res.Slug, col, mp.typ, policyAlias)
		}
	}
	return nil
}

// checkModelPolicies panics for a ModelPolicy that modelPolicyErrors refuses.
// Mount calls it, because Policy may be set after Register.
func (p *Panel) checkModelPolicies() {
	if errs := p.modelPolicyErrors(); len(errs) > 0 {
		panic(errs[0].Error())
	}
}

func (p *Panel) modelPolicyErrors() []error {
	var errs []error
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		if err := res.modelPolicyError(); err != nil {
			errs = append(errs, err)
		} else if res.Policy.model != nil && p.Auth != nil && p.Auth.Enabled {
			errs = append(errs, fmt.Errorf("asaka: resource %q: a ModelPolicy needs the framework's auth (append auth.Session[YourUser]{} to the web middleware): auth.Can does not see the users of Asaka's own WithAuth, so panel %q would deny everything; use WithAuthGuard with auth.Session instead", res.Slug, p.Prefix))
		}
	}
	return errs
}

// Allows turns an auth.Ability of your application into the function that
// VisibleFor and EditableFor take: the request is allowed when the ability of
// the logged-in user allows it. Anything but a plain "yes" is a "no" (a denial,
// an error, a panic, a visitor who is not logged in):
//
//	asaka.MoneyColumn("cost", "Cost").VisibleFor(asaka.Allows(policies.SeeCosts)),
//
// where SeeCosts is a func() auth.Ability[models.User].
func Allows[U any](ability func() auth.Ability[U]) func(*web.Request) bool {
	return func(r *web.Request) bool {
		allowed, _, _ := abilityAllows[U, auth.Ability[U]](r, "VisibleFor", ability)
		return allowed
	}
}

// AllowsGuest is Allows for an auth.GuestAbility, which also runs for a visitor
// who is not logged in (with a nil user).
func AllowsGuest[U any](ability func() auth.GuestAbility[U]) func(*web.Request) bool {
	return func(r *web.Request) bool {
		allowed, _, _ := abilityAllows[U, auth.GuestAbility[U]](r, "VisibleFor", ability)
		return allowed
	}
}

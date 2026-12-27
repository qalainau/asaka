package asaka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/middleware"
	"go.laravel.com/rate"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// APIConfig exposes selected resources through the framework's stateless API group.
// Prefix is relative to /api and defaults to the panel prefix. Guard should be auth.Via.
type APIConfig struct {
	Guard     web.Middleware
	Prefix    string
	PerMinute int
}

func (p *Panel) WithAPI(cfg APIConfig) *Panel { p.api = &cfg; return p }
func (a Action) WithAPI() Action              { a.API = true; return a }
func (a Action) WithIdempotent() Action       { a.Idempotent = true; return a }

// ActionInput decodes validated form values for both UI and API actions.
func ActionInput[T any](a Action, run func(context.Context, []int64, T) (string, error)) Action {
	a.typedInput = true
	a.inputType = reflect.TypeFor[T]()
	return a.WithRunForm(func(ctx context.Context, ids []int64, data map[string]any) (string, error) {
		var input T
		b, err := json.Marshal(data)
		if err != nil {
			return "", err
		}
		if err = json.Unmarshal(b, &input); err != nil {
			return "", &actionInputError{err}
		}
		return run(ctx, ids, input)
	})
}

type actionInputError struct{ error }

func actionInputResponse(err error) *web.Response {
	var valErr *FieldValidationError
	if errors.As(err, &valErr) {
		return web.JSON(map[string]any{"errors": valErr.Errors}).WithStatus(422)
	}
	var inputErr *actionInputError
	if !errors.As(err, &inputErr) {
		return nil
	}
	field := "_form"
	var typeErr *json.UnmarshalTypeError
	if errors.As(inputErr.error, &typeErr) && typeErr.Field != "" {
		field = typeErr.Field
	}
	return web.JSON(map[string]any{"errors": map[string]string{field: "Invalid action input."}}).WithStatus(422)
}

type apiRequestKey struct{}

// Keep serialization values outside record maps so application callbacks receive
// exactly the UI row shape. Maps stay alive until the request completes.
type apiRowValues struct {
	row     map[string]any
	values  map[string]any
	numeric map[string]bool
	version string
}
type apiRequestState struct {
	dispatchErr error
	rows        map[string]apiRowValues
	timestamps  map[string]bool
}

func isAPI(r *web.Request) bool { v, _ := r.Value(apiRequestKey{}).(*apiRequestState); return v != nil }
func apiErrorResponse(status int) *web.Response {
	if status == 422 {
		return web.JSON(map[string]any{"message": http.StatusText(status), "errors": map[string]string{"_form": "Invalid action input."}}).WithStatus(status)
	}
	return web.JSON(map[string]any{"message": http.StatusText(status)}).WithStatus(status)
}
func (p *Panel) apiError() error {
	if err := p.assistantError(); err != nil {
		return err
	}
	if err := p.mcpError(); err != nil {
		return err
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for _, group := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, a := range group {
				if a.typedInput && len(a.Form) == 0 {
					return fmt.Errorf("asaka: ActionInput %q requires a Form", a.Name)
				}
			}
		}
	}
	if p.api == nil {
		return nil
	}
	if p.Auth != nil && p.Auth.Enabled {
		return fmt.Errorf("asaka: panel %q: WithAuth is not supported with WithAPI; use WithAccounts or WithAuthGuard and a stateless API guard", p.Prefix)
	}
	if p.api.Guard == nil {
		return fmt.Errorf("asaka: panel %q: WithAPI requires a stateless request guard (auth.Via)", p.Prefix)
	}
	if p.api.Prefix != "" && (!strings.HasPrefix(p.api.Prefix, "/") || strings.ContainsAny(p.api.Prefix, "{}?")) {
		return fmt.Errorf("asaka: API prefix must be an absolute path relative to /api")
	}
	for _, res := range p.Resources {
		if res == nil || !res.API {
			continue
		}
		names := map[string]Action{}
		for i, actions := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, a := range actions {
				if old, exists := names[a.Name]; exists && (old.API || a.API) {
					return fmt.Errorf("asaka: resource %q: API action name %q is ambiguous", res.Slug, a.Name)
				}
				names[a.Name] = a
				if a.API && (a.replicate || a.resume == nil && a.Run == nil && a.RunWithForm == nil && a.Each == nil || i == 0 && a.Run == nil && a.RunWithForm == nil) {
					return fmt.Errorf("asaka: resource %q: API action %q must be a synchronous executable action", res.Slug, a.Name)
				}
			}
		}
	}
	return nil
}

// Reject stateful requests before the request guard can accept a session user.
type apiGuardMiddleware struct{ p *Panel }

func (m apiGuardMiddleware) Handle(r *web.Request, next web.Next) *web.Response {
	if r.HasSession() {
		return web.JSON(map[string]any{"message": "Asaka API requires stateless requests; remove session middleware."}).WithStatus(403)
	}
	key := "asaka:api:guard:" + m.p.Prefix + ":" + r.IPNetwork()
	if err := apiGuardHardLimit(r, key, false); err != nil {
		return apiGuardRateResponse(r, err)
	}
	authenticated := false
	response := m.p.api.Guard.Handle(r, func(r *web.Request) *web.Response {
		if auth.ID(r) == "" {
			return apiErrorResponse(401)
		}
		authenticated = true
		return next(r)
	})
	if !authenticated {
		if response != nil && (response.Status >= 500 || response.Cause() != nil && web.StatusOf(response.Cause()) >= 500) {
			slog.ErrorContext(r, "asaka: API request guard failed", "panel", m.p.Prefix, "error", response.Cause())
			return apiErrorResponse(500)
		}
		if err := apiGuardHardLimit(r, key, true); err != nil {
			return apiGuardRateResponse(r, err)
		}
		if _, err := rate.Attempt(r, key, rate.PerMinute(apiGuardFailuresPerMinute)); err != nil {
			return apiGuardRateResponse(r, err)
		}
		return apiErrorResponse(401)
	}
	return response
}

// The hard ceiling counts every guard failure, including failures refused by
// the normal limiter. Its fixed window starts with the first failure; blocked
// requests neither run the guard nor extend that window.
const apiGuardFailuresPerMinute = 60

type apiGuardWindow struct {
	Failures int
	Until    time.Time
}

func apiGuardHardLimit(r *web.Request, key string, hit bool) error {
	key += ":hard"
	for tries := 0; tries < 100; tries++ {
		now := date.Now(r)
		window, found, err := cache.Get[apiGuardWindow](r, key)
		if err != nil {
			return err
		}
		var old any
		if found {
			old = window
		}
		if !window.Until.After(now) {
			window = apiGuardWindow{Until: now.Add(time.Minute)}
		}
		if !hit {
			if window.Failures >= 10*apiGuardFailuresPerMinute {
				return &rate.TooManyAttemptsError{Limit: 10 * apiGuardFailuresPerMinute, RetryAfter: window.Until.Sub(now)}
			}
			return nil
		}
		window.Failures++
		swapped, err := cache.CompareAndSwap(r, key, old, window, window.Until.Sub(now))
		if err != nil || swapped {
			return err
		}
	}
	return fmt.Errorf("asaka: API guard failure count kept changing")
}

func apiGuardRateResponse(r *web.Request, err error) *web.Response {
	var tooMany *rate.TooManyAttemptsError
	if errors.As(err, &tooMany) {
		return apiErrorResponse(429).WithHeader("Retry-After", tooMany.Header().Get("Retry-After"))
	}
	slog.ErrorContext(r, "asaka: API guard limiter failed", "error", err)
	return apiErrorResponse(500)
}

// apiPanelGate denies access if a UI gate depends on the absent session.
func (p *Panel) apiPanelGate(r *web.Request) (allowed bool) {
	defer func() {
		if v := recover(); v != nil {
			slog.ErrorContext(r, "asaka: API panel gate panicked", "panel", p.Prefix, "panic", v)
			allowed = false
		}
	}()
	return p.Guard == nil || p.Guard(r) == nil
}

type apiTenantMiddleware struct{ p *Panel }

func (m apiTenantMiddleware) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return apiErrorResponse(401)
	}
	r = r.WithContext(context.WithValue(r.Context(), apiRequestKey{}, &apiRequestState{rows: map[string]apiRowValues{}}))
	p := m.p
	if !p.apiPanelGate(r) {
		return apiErrorResponse(403)
	}
	if p.accounts != nil {
		// accounts.guard only uses session for redirects; force its JSON branch.
		gateRequest := r.WithHTTP(r.Request.Clone(r.Context()))
		gateRequest.Header.Set("Accept", "application/json")
		if p.accounts.guard(gateRequest, true) != nil {
			return apiErrorResponse(403)
		}
	}
	if p.Tenancy != nil {
		if p.Tenancy.ListTenants == nil {
			return apiErrorResponse(403)
		}
		list, err := p.Tenancy.ListTenants(r)
		if err != nil {
			return web.Fail(err)
		}
		id := r.Header.Get("X-Asaka-Tenant")
		if id == "" && len(list) > 0 {
			id = list[0].ID
		}
		found := false
		for _, t := range list {
			if t.ID == id && id != "" {
				found = true
				break
			}
		}
		if !found {
			return apiErrorResponse(403)
		}
		r = r.WithContext(context.WithValue(r.Context(), queuedTenantKey{}, queuedTenant{column: p.TenantColumn, value: id}))
		p.tenantChoice.Store(r, tenantChoice{id: id, ok: true, list: list})
		defer p.tenantChoice.Delete(r)
	}
	return next(r)
}

func (p *Panel) mountAPI(route *routing.Router) {
	prefix := p.api.Prefix
	if prefix == "" {
		prefix = p.Prefix
	}
	prefix = strings.TrimRight(prefix, "/")
	limit := p.api.PerMinute
	if limit <= 0 {
		limit = 60
	}
	route = route.Prefix(prefix).Middleware(apiGuardMiddleware{p}, apiTenantMiddleware{p}, middleware.ThrottlePerMinute(limit).WithBucket("asaka:api:"+prefix))
	route.Get("/", p.describeAPI)
	if p.hasQueuedAPIActions() {
		route.Get("/action-runs/{id}", p.apiRunHandler(false))
		route.Post("/action-runs/{id}/cancel", p.apiRunHandler(true))
	}
	if p.mcp != nil {
		p.mountMCP(route)
	}
	for _, res := range p.Resources {
		if res == nil || !res.API {
			continue
		}
		wrap := func(handle func(*web.Request, *Resource) *web.Response) func(*web.Request) *web.Response {
			return func(r *web.Request) *web.Response {
				out := apiResource(p.requestResource(r, res))
				if p.tenantUnknown(r, out) {
					return apiErrorResponse(403)
				}
				return handle(r, out)
			}
		}
		route.Get("/"+res.Slug, wrap(func(r *web.Request, res *Resource) *web.Response {
			c := *res
			if r.URL.Query().Get("pagination") == "cursor" || r.URL.Query().Has("cursor") {
				c.PaginationMode = PaginationCursor
			} else if r.URL.Query().Get("pagination") == "page" {
				c.PaginationMode = PaginationOffset
			}
			return p.handleIndex(r, &c)
		}))
		route.Get("/"+res.Slug+"/{id}", wrap(p.handleViewPage))
		route.Post("/"+res.Slug+"/actions/{action}", wrap(func(r *web.Request, res *Resource) *web.Response {
			a, header := findAction(res, r.PathValue("action"))
			if a == nil || !a.API {
				return apiErrorResponse(404)
			}
			if header && (!res.Policy.AllowsUpdate(r) || !res.Policy.AllowsView(r) || a.Visible != nil && !a.Visible(nil) || a.Disabled != nil && a.Disabled(nil)) {
				return apiErrorResponse(403)
			}
			return p.handleAction(r, res)
		}))
	}
}

func apiResource(res *Resource) *Resource {
	c := *res
	hidden := map[string]bool{}
	for name, v := range res.hiddenFields {
		hidden[name] = v
	}
	for _, f := range res.EffectiveFields() {
		if f.Type == "password" || f.Type == "hidden" || f.HiddenOn != "" {
			hidden[f.Name] = true
		}
	}
	for _, col := range res.Columns {
		if col.ToggledHiddenByDefault {
			hidden[col.Name] = true
		}
	}
	c.Columns = nil
	for _, col := range res.Columns {
		if !hidden[col.Name] {
			c.Columns = append(c.Columns, col)
		}
	}
	c.FormSchema = nil
	c.Fields = nil
	for _, f := range res.EffectiveFields() {
		if !hidden[f.Name] {
			c.Fields = append(c.Fields, f)
		}
	}
	c.Filters = filtersWithout(res.Filters, hidden)
	if hidden[c.DefaultSort] {
		c.DefaultSort = "id"
	}
	c.Groups = nil
	c.Stats = nil
	return &c
}
func apiRecord(r *web.Request, res *Resource, row map[string]any) map[string]any {
	out := map[string]any{}
	values := row
	var numeric map[string]bool
	if state, _ := r.Value(apiRequestKey{}).(*apiRequestState); state != nil {
		if saved, ok := state.rows[fmt.Sprintf("%p", row)]; ok {
			values = saved.values
			numeric = saved.numeric
		}
	}
	names := map[string]bool{"id": true}
	for _, col := range res.Columns {
		names[col.Name] = true
	}
	for _, f := range res.EffectiveFields() {
		names[f.Name] = true
	}
	for name := range names {
		if v, ok := values[name]; ok {
			if numeric[name] {
				v = apiNumber(v)
			}
			if t, ok := v.(time.Time); ok {
				v = t.Format(time.RFC3339Nano)
			}
			out[name] = v
		}
	}
	for _, f := range res.EffectiveFields() {
		if f.Type == "number" || f.Type == "slider" {
			out[f.Name] = apiNumber(out[f.Name])
		}
	}
	for _, col := range res.Columns {
		if col.Type == "money" {
			if v, ok := out[col.Name]; ok && v != nil {
				code := col.Currency
				if code == "" {
					code = "USD"
				}
				out[col.Name] = map[string]any{"amount": apiNumber(v), "currency": code}
			}
		}
	}
	out["_version"] = apiVersion(r, res, row, out)
	return out
}
func (p *Panel) describeAPI(r *web.Request) *web.Response {
	resources := []any{}
	for _, original := range p.Resources {
		if original == nil || !original.API {
			continue
		}
		res := apiResource(p.requestResource(r, original))
		if !res.Policy.AllowsView(r) {
			continue
		}
		fields := []any{}
		seen := map[string]bool{}
		add := func(name, typ string, search, sort bool) {
			if seen[name] {
				return
			}
			seen[name] = true
			filter := false
			for _, f := range res.EffectiveFilters() {
				if f.Name == name {
					filter = true
				}
			}
			fields = append(fields, map[string]any{"name": name, "type": typ, "searchable": search, "sortable": sort, "filterable": filter})
		}
		add("id", "integer", false, true)
		for _, c := range res.Columns {
			add(c.Name, c.Type, c.Searchable, c.Sortable)
		}
		for _, f := range res.EffectiveFields() {
			add(f.Name, f.Type, false, false)
		}
		actions := []any{}
		used := map[string]bool{}
		for i, group := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, a := range group {
				if !a.API || used[a.Name] {
					continue
				}
				used[a.Name] = true
				if i == 0 && (!res.Policy.AllowsUpdate(r) || a.Authorize != nil && !a.Authorize(r, nil) || a.Visible != nil && !a.Visible(nil) || a.Disabled != nil && a.Disabled(nil)) {
					continue
				}
				inputs := []any{}
				var fs []Field
				collectSchemaFields(a.Form, &fs)
				for _, f := range fs {
					if f.VisibleIf != nil && !f.VisibleIf(r) {
						continue
					}
					inputs = append(inputs, map[string]any{"name": f.Name, "type": f.Type, "required": f.Required})
				}
				actions = append(actions, map[string]any{"name": a.Name, "header": i == 0, "resume": a.resume != nil, "fields": inputs})
			}
		}
		resources = append(resources, map[string]any{"name": res.Slug, "fields": fields, "actions": actions})
	}
	return web.JSON(map[string]any{"resources": resources})
}

func apiNumber(v any) any {
	if s, ok := v.(string); ok {
		var n json.Number
		if json.Unmarshal([]byte(s), &n) == nil && n != "" {
			return n
		}
	}
	return v
}

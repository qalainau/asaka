package asaka

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// Cluster groups related Resources and Pages under a shared sub-navigation bar.
type Cluster struct {
	Slug        string `json:"slug"`
	Label       string `json:"label"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group,omitempty"`
	Sort        int    `json:"sort,omitempty"`
}

// Page defines a custom Filament-style admin page (e.g. Settings, Reports, Tools)
// that can render a FormSchema with OnSubmit, Widgets, Infolist, HeaderActions, or custom Inertia props.
type Page struct {
	Slug           string
	Title          string
	Description    string
	Icon           string
	Group          string
	Cluster        string
	NavigationSort int
	Component      string // Optional custom Inertia component; defaults to "Admin/CustomPage"
	SubmitLabel    string
	FormSchema     []SchemaNode
	InfolistSchema []InfolistNode
	HeaderActions  []Action
	Widgets        []Widget
	CanAccess      func(*web.Request) bool
	LoadState      func(ctx context.Context) (map[string]any, error)
	OnSubmit       func(ctx context.Context, data map[string]any) (string, error)
}

func (p *Panel) handleCustomPage(r *web.Request, page *Page) *web.Response {
	if page.CanAccess != nil && !page.CanAccess(r) {
		return web.Abort(http.StatusForbidden)
	}

	state := map[string]any{}
	if page.LoadState != nil {
		if loaded, err := page.LoadState(r); err == nil && loaded != nil {
			state = loaded
		}
	}

	component := page.Component
	if component == "" {
		component = "Admin/CustomPage"
	}
	submitLabel := page.SubmitLabel
	if submitLabel == "" {
		submitLabel = "Save changes"
	}

	props := p.sharedPageProps(r)
	props["page"] = map[string]any{
		"slug":            page.Slug,
		"title":           page.Title,
		"description":     page.Description,
		"icon":            page.Icon,
		"group":           page.Group,
		"cluster":         page.Cluster,
		"submit_label":    submitLabel,
		"form_schema":     page.FormSchema,
		"infolist_schema": page.InfolistSchema,
		"header_actions":  page.HeaderActions,
		"has_submit":      page.OnSubmit != nil,
	}
	props["state"] = state
	props["widgets"] = resolveWidgets(r, page.Widgets, nil)
	return inertia.Render(component, inertia.Props(props))
}

func (p *Panel) handleCustomPageSubmit(r *web.Request, page *Page) *web.Response {
	if page.CanAccess != nil && !page.CanAccess(r) {
		return web.Abort(http.StatusForbidden)
	}
	if page.OnSubmit == nil {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}

	var formFields []Field
	collectSchemaFields(page.FormSchema, &formFields)
	cleaned, fieldErrs := extractFieldsIn(p.tr(r), formFields, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errs, err := p.belongsToFieldErrors(r, formFields, cleaned); err != nil {
		return web.Fail(err)
	} else if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}

	msg, err := page.OnSubmit(r, cleaned)
	if err != nil {
		return web.Fail(err)
	}
	if strings.TrimSpace(msg) == "" {
		msg = p.tr(r).T("flashSaved", "title", p.tr(r).L(page.Title))
	}

	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/pages/%s", p.Prefix, page.Slug))
}

func (p *Panel) handleCustomPageAction(r *web.Request, page *Page) *web.Response {
	if page.CanAccess != nil && !page.CanAccess(r) {
		return web.Abort(http.StatusForbidden)
	}
	actName := r.PathValue("action")
	var action *Action
	for i := range page.HeaderActions {
		if page.HeaderActions[i].Name == actName {
			action = &page.HeaderActions[i]
			break
		}
	}
	if action == nil {
		return web.Abort(http.StatusNotFound)
	}

	payload, _ := readJSONBody(r)
	formData, _ := payload["data"].(map[string]any)
	if formData == nil {
		formData = map[string]any{}
	}
	if len(action.Form) > 0 {
		var formFields []Field
		collectSchemaFields(action.Form, &formFields)
		cleaned, errs := extractFieldsIn(p.tr(r), formFields, formData)
		if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errs, err := p.belongsToFieldErrors(r, formFields, cleaned); err != nil {
			return web.Fail(err)
		} else if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		formData = cleaned
	}

	var (
		msg string
		err error
	)
	if action.RunWithForm != nil {
		msg, err = action.RunWithForm(r, nil, formData)
	} else if action.Run != nil {
		msg, err = action.Run(r, nil)
	} else {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}
	if strings.TrimSpace(msg) == "" {
		msg = p.tr(r).T("flashExecuted", "label", p.tr(r).L(action.Label))
	}
	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/pages/%s", p.Prefix, page.Slug))
}

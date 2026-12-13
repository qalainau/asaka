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
	Slug              string
	Title             string
	Description       string
	Icon              string
	Group             string
	Cluster           string
	NavigationSort    int
	Component         string // Optional custom Inertia component; defaults to "Admin/CustomPage"
	SubmitLabel       string
	FormSchema        []SchemaNode
	InfolistSchema    []InfolistNode
	HeaderActions     []Action
	Widgets           []Widget
	CanAccess         func(*web.Request) bool
	LoadState         func(ctx context.Context) (map[string]any, error)
	OnSubmit          func(ctx context.Context, data map[string]any) (string, error)
	DisablePresence   bool
	DisableComments   bool
	DisableLiveFields bool
}

func (p *Panel) handleCustomPage(r *web.Request, page *Page) *web.Response {
	var originalFields []Field
	collectSchemaFields(page.FormSchema, &originalFields)
	rules := collectRules(r, nil, originalFields, page.InfolistSchema)
	page = page.forRequest(r)
	if page.CanAccess != nil && !page.CanAccess(r) {
		return web.Abort(http.StatusForbidden)
	}

	state := map[string]any{}
	if page.LoadState != nil {
		if loaded, err := page.LoadState(r); err == nil && loaded != nil {
			state = loaded
		}
	}

	filteredState := map[string]any{}
	for key, value := range state {
		if !rules.hidden[key] {
			filteredState[key] = value
		}
	}
	state = filteredState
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
		"slug":                page.Slug,
		"title":               page.Title,
		"description":         page.Description,
		"icon":                page.Icon,
		"group":               page.Group,
		"cluster":             page.Cluster,
		"submit_label":        submitLabel,
		"form_schema":         page.FormSchema,
		"infolist_schema":     page.InfolistSchema,
		"header_actions":      page.HeaderActions,
		"has_submit":          page.OnSubmit != nil,
		"disable_presence":    page.DisablePresence,
		"disable_comments":    page.DisableComments,
		"disable_live_fields": page.DisableLiveFields,
	}
	props["state"] = state
	props["widgets"] = resolveWidgets(r, page.Widgets, nil)
	return inertia.Render(component, inertia.Props(props))
}

func (p *Panel) handleCustomPageSubmit(r *web.Request, page *Page) *web.Response {
	page = page.forRequest(r)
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
	clientID := sanitizeClientID(stringValue(payload["_client"]))
	delete(payload, "_client")

	var formFields []Field
	formFields = schemaValidationFields(page.FormSchema, payload)
	if errs := notEditableChangesOf(formFields, payload, nil); len(errs) > 0 {
		stored := map[string]any{}
		if page.LoadState != nil {
			loaded, loadErr := page.LoadState(r)
			if loadErr != nil {
				return web.Fail(loadErr)
			}
			stored = loaded
		}
		if errs = notEditableChangesOf(formFields, payload, stored); len(errs) > 0 {
			return notEditableResponse(p.tr(r), errs)
		}
	}
	editable := formFields[:0:0]
	for _, f := range formFields {
		if !f.NotEditable {
			editable = append(editable, f)
		}
	}
	cleaned, fieldErrs := extractFieldsIn(p.tr(r), editable, payload)
	if len(fieldErrs) > 0 {
		return web.JSON(map[string]any{"errors": fieldErrs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errs, err := p.belongsToFieldErrors(r, formFields, cleaned); err != nil {
		return web.Fail(err)
	} else if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}
	if errs, err := p.uploadFieldErrors(r, formFields, cleaned); err != nil {
		return web.Fail(err)
	} else if len(errs) > 0 {
		return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}

	msg, err := page.OnSubmit(r, cleaned)
	if err != nil {
		return web.Fail(err)
	}
	p.syncCollabAfterPageSave(r, page, cleaned, clientID)
	if strings.TrimSpace(msg) == "" {
		msg = p.tr(r).T("flashSaved", "title", p.tr(r).L(page.Title))
	}

	Notify(msg).Success().Send(r)
	r.Session().Flash("flash", msg)
	return web.Redirect(fmt.Sprintf("%s/pages/%s", p.Prefix, page.Slug))
}

func (p *Panel) handleCustomPageAction(r *web.Request, page *Page) *web.Response {
	page = page.forRequest(r)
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

	if action.IsDisabled {
		return web.Abort(http.StatusForbidden)
	}

	payload, _ := readJSONBody(r)
	formData, _ := payload["data"].(map[string]any)
	if formData == nil {
		formData = map[string]any{}
	}
	if len(action.Form) > 0 {
		var formFields []Field
		formFields = schemaValidationFields(action.Form, formData)
		cleaned, errs := extractFieldsIn(p.tr(r), formFields, formData)
		if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errs, err := p.belongsToFieldErrors(r, formFields, cleaned); err != nil {
			return web.Fail(err)
		} else if len(errs) > 0 {
			return web.JSON(map[string]any{"errors": errs}).WithStatus(http.StatusUnprocessableEntity)
		}
		if errs, err := p.uploadFieldErrors(r, formFields, cleaned); err != nil {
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

// forRequest shares field and header-action filtering between pages and manifests.
func (page *Page) forRequest(r *web.Request) *Page {
	c := *page
	var fields []Field
	collectSchemaFields(page.FormSchema, &fields)
	rules := collectRules(r, nil, fields, page.InfolistSchema)
	c.FormSchema = filterSchemaNodes(page.FormSchema, rules.field)
	c.InfolistSchema = filterInfolistNodes(page.InfolistSchema, rules.hidden, r)
	c.HeaderActions = (&Resource{HeaderActions: page.HeaderActions}).toSchemaFor(r).HeaderActions
	return &c
}

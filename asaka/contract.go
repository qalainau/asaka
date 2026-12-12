package asaka

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// ContractConfig enables the form contract manifest endpoint ({prefix}/_contract/manifest.json)
// for local development and automated testing. Disabled by default and refused in production
// unless AllowInProduction is explicitly set.
type ContractConfig struct {
	Enabled             bool
	AllowInProduction   bool
	FormScenarios       bool // emit opt-in form scenarios; file choices upload without saving a record
	IncludeInteractions bool // emit lightweight form/overflow interaction steps in manifest
	Personas            []ContractPersona
}

// ContractPersona describes a test authentication identity exported in the form contract manifest.
type ContractPersona struct {
	Name    string            `json:"name"`
	Headers map[string]string `json:"headers,omitempty"`
	Cookies []ContractCookie  `json:"cookies,omitempty"`
}

// ContractCookie is a cookie pair attached to a ContractPersona.
type ContractCookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type contractManifest struct {
	Version      string            `json:"version"`
	Framework    string            `json:"framework"`
	Panel        string            `json:"panel"`
	Prefix       string            `json:"prefix"`
	Locales      []string          `json:"locales,omitempty"`
	RTLSupported bool              `json:"rtl_supported"`
	AssetsHash   string            `json:"assets_hash,omitempty"`
	Routes       []contractRoute   `json:"routes"`
	Personas     []ContractPersona `json:"personas,omitempty"`
}

type contractRoute struct {
	Actions         []contractEndpointAction  `json:"actions,omitempty"`
	SampleID        string                    `json:"sample_id,omitempty"`
	ViewsEndpoint   string                    `json:"views_endpoint,omitempty"`
	FieldValidation []contractFieldValidation `json:"field_validation,omitempty"`
	Form            *contractForm             `json:"form,omitempty"`
	AsakaForm       *contractAsakaForm        `json:"asaka_form,omitempty"`
	Name            string                    `json:"name"`
	Path            string                    `json:"path"`
	Kind            string                    `json:"kind"`
	Resource        string                    `json:"resource,omitempty"`
	ExpectComponent string                    `json:"expect_component,omitempty"`
	ExpectColumns   []string                  `json:"expect_columns,omitempty"`
	ExpectFields    []string                  `json:"expect_fields,omitempty"`
	ExpectStatus    int                       `json:"expect_status,omitempty"`
	Hash            string                    `json:"hash,omitempty"`
	Steps           []contractStep            `json:"steps,omitempty"`
}

type contractStep struct {
	File     *contractFile `json:"file,omitempty"`
	Action   string        `json:"action"`
	Selector string        `json:"selector,omitempty"`
	Value    string        `json:"value,omitempty"`
	Name     string        `json:"name,omitempty"`
}

// WithContract enables the form contract manifest endpoint on this panel.
func (p *Panel) WithContract(cfg ContractConfig) *Panel {
	c := cfg
	p.Contract = &c
	return p
}

func (p *Panel) contractEnabled() bool {
	if p.Contract == nil || !p.Contract.Enabled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production") && !p.Contract.AllowInProduction {
		return false
	}
	return true
}

func (p *Panel) mountContract(route *routing.Router) {
	guarded := p.withGuard(func(r *web.Request) *web.Response {
		return p.handleContractManifest(r)
	})
	route.Get(p.Prefix+"/_contract/manifest.json", func(r *web.Request) *web.Response {
		if !p.contractEnabled() {
			return web.Text("Not Found").WithStatus(http.StatusNotFound)
		}
		return guarded(r)
	})
}

func (p *Panel) handleContractManifest(r *web.Request) *web.Response {
	locales := p.AvailableLocales
	if len(locales) == 0 {
		locales = []string{"en", "ja", "ar"}
	}

	routes := make([]contractRoute, 0, 1+len(p.Resources)*4+len(p.Pages))
	routes = append(routes, contractRoute{
		Name:            "dashboard",
		Path:            p.Prefix,
		Kind:            "dashboard",
		ExpectComponent: "Admin/Dashboard",
	})

	requestResources := make(map[string]*Resource, len(p.Resources))
	for _, res := range p.Resources {
		reqRes := p.requestResource(r, res)
		requestResources[res.Slug] = reqRes
		cols := make([]string, 0, len(reqRes.Columns))
		for _, c := range reqRes.Columns {
			if c.Name != "" {
				cols = append(cols, c.Name)
			}
		}
		fields := make([]string, 0, len(reqRes.Fields))
		hasRequired := false
		for _, f := range reqRes.Fields {
			if f.Name != "" && f.Type != "hidden" {
				fields = append(fields, f.Name)
				if f.Required {
					hasRequired = true
				}
			}
		}

		base := fmt.Sprintf("%s/%s", p.Prefix, res.Slug)
		var createSteps []contractStep
		if p.Contract != nil && p.Contract.IncludeInteractions && hasRequired {
			createSteps = []contractStep{
				{Action: "assert_no_overflow"},
				{Action: "click", Selector: `button[type="submit"]`},
				{Action: "snap", Name: "validation"},
			}
		}
		resHash := hashContractValue(struct {
			Slug    string
			Columns []string
			Fields  []string
			Soft    bool
		}{res.Slug, cols, fields, res.SoftDeletes})

		routes = append(routes,
			contractRoute{
				Name:            res.Slug + "-index",
				Path:            base,
				Kind:            "resource_index",
				Resource:        res.Slug,
				ExpectComponent: "Admin/ResourceIndex",
				ExpectColumns:   cols,
				Hash:            resHash,
			},
		)
		create := contractRoute{
			Name:            res.Slug + "-create",
			Path:            base + "/create",
			Kind:            "resource_create",
			Resource:        res.Slug,
			ExpectComponent: "Admin/ResourceCreate",
			ExpectFields:    fields,
			Hash:            resHash,
			Steps:           createSteps,
		}
		// A role that may not create still gets the route, as the check that the page refuses it.
		if !reqRes.Policy.AllowsCreate(r) {
			create = contractRoute{Name: create.Name, Path: create.Path, Kind: create.Kind, Resource: res.Slug, ExpectStatus: http.StatusForbidden, Hash: resHash}
		}
		routes = append(routes, create)
		index := &routes[len(routes)-2]
		if p.savedViews.Enabled && reqRes.Policy.AllowsView(r) {
			index.ViewsEndpoint = base + "/views"
		}
		index.Actions, index.SampleID = p.contractEndpointActions(r, reqRes, base)

		if sampleID, ok := p.sampleRecordID(r, res); ok {
			routes = append(routes,
				contractRoute{
					Name:            res.Slug + "-view",
					Path:            fmt.Sprintf("%s/%s", base, sampleID),
					Kind:            "resource_view",
					Resource:        res.Slug,
					ExpectComponent: "Admin/ResourceView",
					Hash:            resHash,
				},
				contractRoute{
					Name:            res.Slug + "-edit",
					Path:            fmt.Sprintf("%s/%s/edit", base, sampleID),
					Kind:            "resource_edit",
					Resource:        res.Slug,
					ExpectComponent: "Admin/ResourceEdit",
					ExpectFields:    fields,
					Hash:            resHash,
				},
			)
		}
	}

	for _, page := range p.Pages {
		routes = append(routes, contractRoute{
			Name:            "page-" + page.Slug,
			Path:            fmt.Sprintf("%s/pages/%s", p.Prefix, page.Slug),
			Kind:            "page",
			ExpectComponent: "Admin/CustomPage",
		})
	}

	if p.systemPages != nil {
		if p.systemPages.Workflows {
			routes = append(routes, contractRoute{
				Name: "system-workflows",
				Path: p.Prefix + "/system/workflows",
				Kind: "system",
			})
		}
		if p.systemPages.FailedJobs {
			routes = append(routes, contractRoute{
				Name: "system-jobs",
				Path: p.Prefix + "/system/jobs",
				Kind: "system",
			})
		}
		if p.systemPages.Features {
			routes = append(routes, contractRoute{
				Name: "system-features",
				Path: p.Prefix + "/system/features",
				Kind: "system",
			})
		}
	}

	for i := range routes {
		route := &routes[i]
		switch route.Kind {
		case "resource_create", "resource_edit":
			if route.ExpectStatus != 0 {
				continue
			}
			for _, original := range p.Resources {
				if original.Slug != route.Resource {
					continue
				}
				res := requestResources[original.Slug]
				state := map[string]any{}
				var actions []Action
				if route.Kind == "resource_edit" {
					id := strings.TrimSuffix(strings.TrimPrefix(route.Path, p.Prefix+"/"+res.Slug+"/"), "/edit")
					record, err := p.fetchRecordByID(r, res, id, false)
					if err != nil || record == nil || !res.Policy.AllowsUpdateRecord(r, record) {
						continue
					}
					meta := res.evaluateRecordPageMeta(r, record, res.hasResumeAction() && p.recordTrashed(r, res, record))
					am, _ := meta["actions"].(map[string]map[string]any)
					for _, a := range res.RowActions {
						m := am[a.Name]
						if a.OnRecordPage && m["visible"] == true && m["disabled"] != true && m["url"] == nil {
							actions = append(actions, a)
						}
					}
					res.stripPolicyColumns(record)
					if res.Hooks.BeforeFill != nil {
						record = res.Hooks.BeforeFill(r, record)
					}
					state = record
					actions = append(res.toSchemaFor(r).HeaderActions, actions...)
				}
				route.addForm(p.tr(r), res.FormSchema, res.EffectiveFields(), state, requestFormActions(r, actions), contractFormRequest{p, r, res})
			}
		case "page":
			for _, original := range p.Pages {
				if route.Name != "page-"+original.Slug || len(original.FormSchema) == 0 {
					continue
				}
				if original.CanAccess != nil && !original.CanAccess(r) {
					continue
				}
				page := original.forRequest(r)
				state := map[string]any{}
				if page.LoadState != nil {
					loaded, err := page.LoadState(r)
					if err != nil {
						continue
					}
					if loaded != nil {
						state = loaded
					}
				}
				route.addForm(p.tr(r), page.FormSchema, nil, state, requestFormActions(r, page.HeaderActions), contractFormRequest{p, r, &Resource{FormSchema: page.FormSchema}})
			}
		}
	}
	if p.Contract.FormScenarios {
		baseRoutes := append([]contractRoute(nil), routes...)
		for _, route := range baseRoutes {
			routes = append(routes, route.formScenarios()...)
		}
	}

	m := contractManifest{
		Version:      "2",
		Framework:    "asaka",
		Panel:        p.Title,
		Prefix:       p.Prefix,
		Locales:      locales,
		RTLSupported: p.RTL,
		AssetsHash:   contractAssetsHash(),
		Routes:       routes,
	}
	if p.Contract != nil && len(p.Contract.Personas) > 0 {
		m.Personas = p.Contract.Personas
	}
	return web.JSON(m)
}

func (p *Panel) sampleRecordID(r *web.Request, res *Resource) (string, bool) {
	table := res.Table
	if table == "" {
		return "", false
	}
	conn := db.From(r.Context())
	if conn == nil || conn.Pool() == nil {
		return "", false
	}
	qctx, cancel := p.queryCtx(r.Context())
	defer cancel()

	// The sample is a record this request may read, so each persona gets an edit page it can open.
	where := []string{"1=1"}
	if res.SoftDeletes {
		where = append(where, `base."deleted_at" IS NULL`)
	}
	where, args, _ := p.appendReadWhere(r, res, "base", where, nil, 1)
	query := fmt.Sprintf(`SELECT base."id" FROM %s AS base WHERE %s ORDER BY base."id" LIMIT 1`, quoteIdent(table), strings.Join(where, " AND "))
	query, args = p.Dialect.RewriteSQLWithArgs(query, args...)

	// The request's connection, not the pool: inside a transaction (a test that rolls back) the pool would not see the rows.
	rows, err := queryRowsAsMaps(qctx, conn, query, args...)
	if err != nil || len(rows) == 0 || rows[0]["id"] == nil {
		return "", false
	}
	raw := rows[0]["id"]
	if b, ok := raw.([]byte); ok {
		raw = string(b)
	}
	s := fmt.Sprintf("%v", raw)
	if s == "" {
		return "", false
	}
	return s, true
}

func hashContractValue(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func contractAssetsHash() string {
	for _, p := range []string{"public/build/manifest.json", "dist/manifest.json"} {
		if b, err := os.ReadFile(p); err == nil {
			sum := sha256.Sum256(b)
			return hex.EncodeToString(sum[:6])
		}
	}
	return ""
}

type contractEndpointAction struct {
	Name     string             `json:"name"`
	Scope    string             `json:"scope"`
	Endpoint string             `json:"endpoint"`
	Offered  bool               `json:"offered"`
	Form     *contractAsakaForm `json:"form,omitempty"`
}

func (p *Panel) contractEndpointActions(r *web.Request, res *Resource, base string) ([]contractEndpointAction, string) {
	id, _ := p.sampleRecordID(r, res)
	var record map[string]any
	if id != "" {
		record, _ = p.fetchRecordByID(r, res, id, false)
	}
	var out []contractEndpointAction
	for _, group := range []struct {
		scope   string
		actions []Action
	}{{"row", res.RowActions}, {"header", res.HeaderActions}, {"bulk", res.BulkActions}} {
		for _, a := range group.actions {
			if a.URL != "" || a.URLFunc != nil || (a.Run == nil && a.RunWithForm == nil && a.Each == nil && a.resume == nil) {
				continue
			}
			shown := res.withoutPolicyColumns(record)
			offered := res.Policy.AllowsView(r) && res.Policy.AllowsUpdate(r)
			if group.scope == "header" {
				shown = nil
				offered = offered && (a.Visible == nil || a.Visible(nil)) && (a.Disabled == nil || !a.Disabled(nil))
			} else {
				offered = offered && record != nil && res.Policy.AllowsViewRecord(r, record) && res.Policy.AllowsUpdateRecord(r, record)
				if record != nil && a.Visible != nil {
					offered = offered && a.Visible(shown)
				}
				if record != nil && a.Disabled != nil {
					offered = offered && !a.Disabled(shown)
				}
				if a.resume != nil && record != nil {
					// A press with no run waiting is answered with a notice, not refused, so it is neither offered nor hidden.
					if waiting, err := a.resume.waiting(r, shown); err != nil || !waiting {
						continue
					}
				}
			}
			if a.Authorize != nil && (group.scope == "header" || record != nil) {
				offered = offered && a.Authorize(r, shown)
			}
			item := contractEndpointAction{Name: a.Name, Scope: group.scope, Endpoint: base + "/actions/" + a.Name, Offered: offered}
			if offered && len(a.Form) > 0 {
				action := requestFormActions(r, []Action{a})[0]
				route := contractRoute{Kind: "action:" + a.Name}
				route.addForm(p.tr(r), action.Form, nil, nil, nil, contractFormRequest{p, r, res})
				item.Form = route.AsakaForm
			}
			out = append(out, item)
		}
	}
	return out, id
}

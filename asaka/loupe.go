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

// LoupeConfig enables the Loupe visual testing manifest endpoint ({prefix}/_loupe/manifest.json)
// for local development and automated testing. Disabled by default and refused in production
// unless AllowInProduction is explicitly set.
type LoupeConfig struct {
	Enabled             bool
	AllowInProduction   bool
	FormScenarios       bool // emit opt-in, non-submitting form scenarios
	IncludeInteractions bool // emit lightweight form/overflow interaction steps in manifest
	Personas            []LoupePersona
}

// LoupePersona describes a test authentication identity exported in the Loupe manifest.
type LoupePersona struct {
	Name    string            `json:"name"`
	Headers map[string]string `json:"headers,omitempty"`
	Cookies []LoupeCookie     `json:"cookies,omitempty"`
}

// LoupeCookie is a cookie pair attached to a LoupePersona.
type LoupeCookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type loupeManifest struct {
	Version      string         `json:"version"`
	Framework    string         `json:"framework"`
	Panel        string         `json:"panel"`
	Prefix       string         `json:"prefix"`
	Locales      []string       `json:"locales,omitempty"`
	RTLSupported bool           `json:"rtl_supported"`
	AssetsHash   string         `json:"assets_hash,omitempty"`
	Routes       []loupeRoute   `json:"routes"`
	Personas     []LoupePersona `json:"personas,omitempty"`
}

type loupeRoute struct {
	FieldValidation []loupeFieldValidation `json:"field_validation,omitempty"`
	Form            *loupeForm             `json:"form,omitempty"`
	AsakaForm       *loupeAsakaForm        `json:"asaka_form,omitempty"`
	Name            string                 `json:"name"`
	Path            string                 `json:"path"`
	Kind            string                 `json:"kind"`
	Resource        string                 `json:"resource,omitempty"`
	ExpectComponent string                 `json:"expect_component,omitempty"`
	ExpectColumns   []string               `json:"expect_columns,omitempty"`
	ExpectFields    []string               `json:"expect_fields,omitempty"`
	ExpectStatus    int                    `json:"expect_status,omitempty"`
	Hash            string                 `json:"hash,omitempty"`
	Steps           []loupeStep            `json:"steps,omitempty"`
}

type loupeStep struct {
	Action   string `json:"action"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
	Name     string `json:"name,omitempty"`
}

// WithLoupe enables the Loupe visual testing manifest endpoint on this panel.
func (p *Panel) WithLoupe(cfg LoupeConfig) *Panel {
	c := cfg
	p.loupe = &c
	return p
}

func (p *Panel) loupeEnabled() bool {
	if p.loupe == nil || !p.loupe.Enabled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production") && !p.loupe.AllowInProduction {
		return false
	}
	return true
}

func (p *Panel) mountLoupe(route *routing.Router) {
	if !p.loupeEnabled() {
		return
	}
	route.Get(p.Prefix+"/_loupe/manifest.json", p.withGuard(func(r *web.Request) *web.Response {
		return p.handleLoupeManifest(r)
	}))
}

func (p *Panel) handleLoupeManifest(r *web.Request) *web.Response {
	locales := p.AvailableLocales
	if len(locales) == 0 {
		locales = []string{"en", "ja", "ar"}
	}

	routes := make([]loupeRoute, 0, 1+len(p.Resources)*4+len(p.Pages))
	routes = append(routes, loupeRoute{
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
		var createSteps []loupeStep
		if p.loupe != nil && p.loupe.IncludeInteractions && hasRequired {
			createSteps = []loupeStep{
				{Action: "assert_no_overflow"},
				{Action: "click", Selector: `button[type="submit"]`},
				{Action: "snap", Name: "validation"},
			}
		}
		resHash := hashLoupeValue(struct {
			Slug    string
			Columns []string
			Fields  []string
			Soft    bool
		}{res.Slug, cols, fields, res.SoftDeletes})

		routes = append(routes,
			loupeRoute{
				Name:            res.Slug + "-index",
				Path:            base,
				Kind:            "resource_index",
				Resource:        res.Slug,
				ExpectComponent: "Admin/ResourceIndex",
				ExpectColumns:   cols,
				Hash:            resHash,
			},
		)
		create := loupeRoute{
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
			create = loupeRoute{Name: create.Name, Path: create.Path, Kind: create.Kind, Resource: res.Slug, ExpectStatus: http.StatusForbidden, Hash: resHash}
		}
		routes = append(routes, create)

		if sampleID, ok := p.sampleRecordID(r, res); ok {
			routes = append(routes,
				loupeRoute{
					Name:            res.Slug + "-view",
					Path:            fmt.Sprintf("%s/%s", base, sampleID),
					Kind:            "resource_view",
					Resource:        res.Slug,
					ExpectComponent: "Admin/ResourceView",
					Hash:            resHash,
				},
				loupeRoute{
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
		routes = append(routes, loupeRoute{
			Name:            "page-" + page.Slug,
			Path:            fmt.Sprintf("%s/pages/%s", p.Prefix, page.Slug),
			Kind:            "page",
			ExpectComponent: "Admin/CustomPage",
		})
	}

	if p.systemPages != nil {
		if p.systemPages.Workflows {
			routes = append(routes, loupeRoute{
				Name: "system-workflows",
				Path: p.Prefix + "/system/workflows",
				Kind: "system",
			})
		}
		if p.systemPages.FailedJobs {
			routes = append(routes, loupeRoute{
				Name: "system-jobs",
				Path: p.Prefix + "/system/jobs",
				Kind: "system",
			})
		}
		if p.systemPages.Features {
			routes = append(routes, loupeRoute{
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
				route.addForm(p.tr(r), res.FormSchema, res.EffectiveFields(), state, requestFormActions(r, actions))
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
				route.addForm(p.tr(r), page.FormSchema, nil, state, requestFormActions(r, page.HeaderActions))
			}
		}
	}
	if p.loupe.FormScenarios {
		baseRoutes := append([]loupeRoute(nil), routes...)
		for _, route := range baseRoutes {
			routes = append(routes, route.formScenarios()...)
		}
	}

	m := loupeManifest{
		Version:      "1",
		Framework:    "asaka",
		Panel:        p.Title,
		Prefix:       p.Prefix,
		Locales:      locales,
		RTLSupported: p.RTL,
		AssetsHash:   loupeAssetsHash(),
		Routes:       routes,
	}
	if p.loupe != nil && len(p.loupe.Personas) > 0 {
		m.Personas = p.loupe.Personas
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

	var raw any
	if err := conn.Pool().QueryRowContext(qctx, query, args...).Scan(&raw); err != nil || raw == nil {
		return "", false
	}
	if b, ok := raw.([]byte); ok {
		raw = string(b)
	}
	s := fmt.Sprintf("%v", raw)
	if s == "" {
		return "", false
	}
	return s, true
}

func hashLoupeValue(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

func loupeAssetsHash() string {
	for _, p := range []string{"public/build/manifest.json", "dist/manifest.json"} {
		if b, err := os.ReadFile(p); err == nil {
			sum := sha256.Sum256(b)
			return hex.EncodeToString(sum[:6])
		}
	}
	return ""
}

package asaka

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// MCPConfig exposes API resources as stateless Streamable HTTP tools, resources, and prompts.
type MCPConfig struct {
	Name            string
	Instructions    string
	CatalogMode     bool
	CatalogMinTools int
	MaxCatalogCalls int
	Prompts         []MCPPrompt
}

// MCPPrompt defines a reusable MCP prompt template for business rules or workflows.
type MCPPrompt struct {
	Name        string
	Title       string
	Description string
	Arguments   []MCPPromptArgument
	Content     string
	Build       func(r *web.Request, args map[string]string) (string, error)
}

// MCPPromptArgument defines a named argument accepted by an MCPPrompt.
type MCPPromptArgument struct {
	Name        string
	Description string
	Required    bool
}

func (p *Panel) WithMCP(cfg MCPConfig) *Panel { p.mcp = &cfg; return p }

// RegisterMCP registers the panel's request-scoped MCP tools, resources, templates,
// and prompts onto an existing mcp.Server so applications can compose Asaka with custom MCP tools.
func (p *Panel) RegisterMCP(r *web.Request, server *mcp.Server) {
	if p == nil || r == nil || server == nil {
		return
	}
	(&mcpRequest{p: p, r: r}).register(server)
}

var mcpToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (p *Panel) mcpError(configs ...*config.Config) error {
	if p.mcp == nil {
		return nil
	}
	if p.api == nil {
		return fmt.Errorf("asaka: WithMCP requires WithAPI")
	}
	if err := p.mcpPromptError(); err != nil {
		return err
	}
	return p.toolError(configs...)
}

func (p *Panel) toolError(configs ...*config.Config) error {
	// Register has the final cache configuration; structural validation also
	// runs without it from apiError and Mount.
	for _, cfg := range configs {
		if !p.mcpNeedsConfirmation() {
			continue
		}
		stores := []string{cfg.Cache.Store}
		if cfg.Cache.Store == "failover" {
			stores = cfg.Cache.FailoverStores
		}
		for _, store := range stores {
			if store == "discard" {
				return fmt.Errorf("asaka: MCP confirmation requires an atomic cache store; CACHE_STORE discard cannot retain single-use tokens")
			}
		}
	}
	names := map[string]bool{
		"search_tools":  true,
		"execute_tools": true,
	}
	if p.hasQueuedAPIActions() {
		names["action_runs_get"], names["action_runs_cancel"] = true, true
	}
	for _, res := range p.Resources {
		if res == nil || !res.API {
			continue
		}
		for operation, schema := range map[string]map[string]any{"list": mcpListSchema(apiResource(res)), "get": mcpGetSchema()} {
			if _, err := resolveMCPSchema(schema); err != nil {
				return fmt.Errorf("asaka: MCP %s_%s schema: %w", res.Slug, operation, err)
			}
		}
		if err := res.resumeActionError(); err != nil {
			return err
		}
		toolNames := []string{res.Slug + "_list", res.Slug + "_get"}
		actionNames := map[string]Action{}
		for i, group := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, a := range group {
				if old, ok := actionNames[a.Name]; ok && (old.API || a.API) {
					return fmt.Errorf("asaka: resource %q: API action name %q is ambiguous", res.Slug, a.Name)
				}
				actionNames[a.Name] = a
				if a.API {
					toolNames = append(toolNames, res.Slug+"_"+a.Name)
					found, _ := findAction(res, a.Name)
					if found == nil || a.replicate || a.resume == nil && a.Run == nil && a.RunWithForm == nil && a.Each == nil || i == 0 && a.Run == nil && a.RunWithForm == nil {
						return fmt.Errorf("asaka: MCP action %s requires a synchronous handler", a.Name)
					}
					var fields []Field
					collectSchemaFields(a.Form, &fields)
					inputs := make([]mcpFormField, 0, len(fields))
					for _, f := range fields {
						inputs = append(inputs, mcpFormField{Name: f.Name, Type: f.Type, Required: f.Required})
					}
					schema, err := mcpActionSchema(&a, inputs, i == 0)
					if err == nil {
						_, err = resolveMCPSchema(schema)
					}
					if err != nil {
						return fmt.Errorf("asaka: MCP action %s schema: %w", a.Name, err)
					}
				}
			}
		}
		for _, name := range toolNames {
			if !mcpToolName.MatchString(name) || names[name] {
				return fmt.Errorf("asaka: invalid or duplicate MCP tool name %q", name)
			}
			names[name] = true
		}
	}
	return nil
}

type mcpRequestKey struct{}
type mcpRequestMiddleware struct{}

func (mcpRequestMiddleware) Handle(r *web.Request, next web.Next) *web.Response {
	return next(r.WithContext(context.WithValue(r.Context(), mcpRequestKey{}, r)))
}
func (p *Panel) mountMCP(route *routing.Router) {
	sdk := mcp.NewStreamableHTTPHandler(func(hr *http.Request) *mcp.Server {
		return (&mcpRequest{p: p, r: hr.Context().Value(mcpRequestKey{}).(*web.Request)}).server()
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
		// Bearer-only authentication and session refusal make DNS rebinding harmless behind loopback proxies.
		DisableLocalhostProtection: true})
	route.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		r := hr.Context().Value(mcpRequestKey{}).(*web.Request)
		defer p.tenantChoice.Delete(r)
		if hr.Method == http.MethodPost && hr.Body != nil {
			hr.Body = http.MaxBytesReader(w, hr.Body, 1<<20)
			reader := bufio.NewReader(hr.Body)
			hr.Body = struct {
				io.Reader
				io.Closer
			}{reader, hr.Body}
			for {
				b, err := reader.Peek(1)
				if err != nil {
					var tooLarge *http.MaxBytesError
					if errors.As(err, &tooLarge) {
						http.Error(w, "MCP request body exceeds 1 MiB.", http.StatusRequestEntityTooLarge)
						return
					}
					break
				}
				if bytes.ContainsRune([]byte(" \t\r\n"), rune(b[0])) {
					_, _ = reader.ReadByte()
					continue
				}
				if b[0] == '[' {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32600, "message": "JSON-RPC batches are not supported."}})
					return
				}
				break
			}
		}
		sdk.ServeHTTP(w, hr)
	})).Middleware(mcpRequestMiddleware{})
}

type mcpRequest struct {
	p       *Panel
	r       *web.Request
	tools   map[string]assistantBinding
	catalog []mcpCatalogEntry
}

type mcpCatalogEntry struct {
	tool       *mcp.Tool
	handler    mcp.ToolHandler
	resource   string
	searchText string
}

func (m *mcpRequest) addCatalogTool(tool *mcp.Tool, handler mcp.ToolHandler, res *Resource, extraSearch ...string) {
	parts := []string{tool.Name, tool.Title, tool.Description}
	slug := ""
	if res != nil {
		slug = res.Slug
		parts = append(parts, res.Slug, res.Label, res.SingularLabel, res.Group)
		for _, col := range res.Columns {
			parts = append(parts, col.Name, col.Label)
		}
		for _, f := range res.EffectiveFilters() {
			parts = append(parts, f.Name, f.Label)
		}
	}
	parts = append(parts, extraSearch...)
	m.catalog = append(m.catalog, mcpCatalogEntry{
		tool:       tool,
		handler:    handler,
		resource:   slug,
		searchText: strings.ToLower(strings.Join(parts, " ")),
	})
}

func (m *mcpRequest) useCatalog() bool {
	if m.p.mcp == nil {
		return false
	}
	if m.p.mcp.CatalogMode {
		return true
	}
	return m.p.mcp.CatalogMinTools > 0 && len(m.catalog) >= m.p.mcp.CatalogMinTools
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}
func scalarSchema(typ string) map[string]any {
	t := "string"
	switch typ {
	case "integer":
		t = "integer"
	case "number", "slider", "money":
		t = "number"
	case "checkbox", "toggle", "boolean":
		t = "boolean"
	case "repeater", "tags", "checkbox_list":
		t = "array"
	}
	out := map[string]any{"type": t}
	if t == "array" {
		out["items"] = map[string]any{}
	}
	return out
}
func (m *mcpRequest) server() *mcp.Server {
	cfg := MCPConfig{}
	if m.p.mcp != nil {
		cfg = *m.p.mcp
	}
	name := cfg.Name
	if name == "" {
		name = m.p.Title
	}
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "0.62.0"}, &mcp.ServerOptions{Instructions: cfg.Instructions})
	m.register(server)
	return server
}

func (m *mcpRequest) register(server *mcp.Server) {
	var discovery struct {
		Resources []struct {
			Name   string `json:"name"`
			Fields []struct {
				Name, Type           string
				Sortable, Filterable bool
			} `json:"fields"`
			Actions []struct {
				Name   string
				Header bool
				Fields []mcpFormField
			} `json:"actions"`
		} `json:"resources"`
	}
	_ = json.Unmarshal(m.p.describeAPI(m.r).Body, &discovery)
	for _, desc := range discovery.Resources {
		var res *Resource
		for _, candidate := range m.p.Resources {
			if candidate != nil && candidate.Slug == desc.Name {
				res = candidate
				break
			}
		}
		visible := apiResource(m.p.requestResource(m.r, res))
		m.add(res, "list", nil, mcpListSchema(visible), true)
		m.add(res, "get", nil, mcpGetSchema(), true)
		for _, ad := range desc.Actions {
			action, _ := findAction(res, ad.Name)
			if action == nil {
				continue
			} // Startup validates every published action.
			schema, err := mcpActionSchema(action, ad.Fields, ad.Header)
			if err != nil {
				panic(fmt.Sprintf("asaka: MCP action %s schema: %v", action.Name, err))
			}
			m.add(res, ad.Name, action, schema, false)
		}
		if res != nil && res.Approval != nil {
			m.addApprovalTools(res)
		}
	}
	m.addActionRunTools()
	if m.useCatalog() {
		m.registerCatalogTools(server)
	} else {
		for _, entry := range m.catalog {
			server.AddTool(entry.tool, entry.handler)
		}
	}
	m.registerResources(server)
	m.registerPrompts(server)
}

func (p *Panel) mcpNeedsConfirmation() bool {
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for _, group := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, action := range group {
				if res.API && action.API && action.RequiresConfirmation {
					return true
				}
			}
		}
	}
	return false
}

func mcpGetSchema() map[string]any {
	return objectSchema(map[string]any{"id": map[string]any{"type": []string{"integer", "string"}}}, "id")
}

func mcpListSchema(visible *Resource) map[string]any {
	listProps := map[string]any{"search": scalarSchema("string"), "page": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000000}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "per_page": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "cursor": scalarSchema("string"), "pagination": map[string]any{"type": "string", "enum": []string{"page", "cursor"}}, "dir": map[string]any{"type": "string", "enum": []string{"asc", "desc"}}}
	sorts := []string{"id"}
	seen := map[string]bool{"id": true}
	for _, col := range visible.Columns {
		if !seen[col.Name] && col.Sortable {
			sorts = append(sorts, col.Name)
		}
		seen[col.Name] = true
	}
	listProps["sort"] = map[string]any{"type": "string", "enum": sorts}
	for _, filter := range visible.EffectiveFilters() {
		// These are exactly the filter parameters consumed by buildListFilter.
		switch filter.Type {
		case "date_range":
			listProps["filter_"+filter.Name+"_from"] = scalarSchema("string")
			listProps["filter_"+filter.Name+"_to"] = scalarSchema("string")
		case "number_range":
			listProps["filter_"+filter.Name+"_min"] = map[string]any{"type": []string{"number", "string"}}
			listProps["filter_"+filter.Name+"_max"] = map[string]any{"type": []string{"number", "string"}}
		default:
			listProps["filter_"+filter.Name] = scalarSchema("string")
		}
	}
	if len(visible.Tabs) > 0 {
		tabs := []string{}
		for _, tab := range visible.Tabs {
			tabs = append(tabs, tab.Key)
		}
		listProps["tab"] = map[string]any{"type": "string", "enum": tabs}
	}

	return objectSchema(listProps)
}

type mcpFormField struct {
	Name, Type string
	Required   bool
}

func mcpActionSchema(action *Action, fields []mcpFormField, header bool) (map[string]any, error) {
	props := map[string]any{}
	required := []string{}
	for _, f := range fields {
		props[f.Name] = scalarSchema(f.Type)
		if f.Required {
			required = append(required, f.Name)
		}
	}
	dataSchema := objectSchema(props, required...)
	var definitions any
	if action.inputType != nil {
		typed, err := jsonschema.ForType(action.inputType, nil)
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(typed)
		var ts map[string]any
		_ = json.Unmarshal(b, &ts)
		if tp, ok := ts["properties"].(map[string]any); ok {
			for k := range props {
				if v, ok := tp[k]; ok {
					props[k] = v
				}
			}
		}
		if defs, ok := ts["$defs"]; ok {
			definitions = defs
		}
	}
	input := map[string]any{"data": dataSchema, "confirmation": scalarSchema("string"), "dry_run": scalarSchema("boolean")}
	req := []string{}
	if len(required) > 0 {
		req = append(req, "data")
	}
	if !header {
		input["ids"] = map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": []string{"integer", "string"}}}
		if action.resume != nil {
			input["ids"].(map[string]any)["maxItems"] = 1
		}
		input["versions"] = map[string]any{"type": "object", "additionalProperties": scalarSchema("string")}
		req = append(req, "ids", "versions")
	}
	schema := objectSchema(input, req...)
	if definitions != nil {
		schema["$defs"] = reachableMCPDefinitions(schema, definitions)
	}
	return schema, nil
}

// Only publish definitions referenced by the visible form properties, including transitive references.
func reachableMCPDefinitions(schema map[string]any, definitions any) map[string]any {
	defs, _ := definitions.(map[string]any)
	used := map[string]any{}
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok && strings.HasPrefix(ref, "#/$defs/") {
				name := strings.Split(strings.TrimPrefix(ref, "#/$defs/"), "/")[0]
				name = strings.ReplaceAll(strings.ReplaceAll(name, "~1", "/"), "~0", "~")
				if _, seen := used[name]; !seen {
					if def, exists := defs[name]; exists {
						used[name] = def
						visit(def)
					}
				}
			}
			for _, child := range v {
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		}
	}
	visit(schema)
	return used
}

func resolveMCPSchema(schema map[string]any) (*jsonschema.Resolved, error) {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	var js jsonschema.Schema
	if err := json.Unmarshal(raw, &js); err != nil {
		return nil, err
	}
	return js.Resolve(nil)
}

func mcpListOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"meta": map[string]any{"type": "object"},
		},
	}
}

func mcpGetOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"data": map[string]any{"type": "object"},
		},
	}
}

func mcpActionOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"status":       map[string]any{"type": "string"},
			"message":      map[string]any{"type": "string"},
			"entries":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"rows":         map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"confirmation": map[string]any{"type": "string"},
			"expires_at":   map[string]any{"type": "integer"},
			"run_id":       map[string]any{"type": "string"},
		},
	}
}

func mcpToolTitle(res *Resource, operation string, action *Action) string {
	switch {
	case action != nil:
		label := action.Label
		if label == "" {
			label = action.Name
		}
		if res != nil && res.SingularLabel != "" {
			return fmt.Sprintf("%s (%s)", label, res.SingularLabel)
		}
		return label
	case operation == "list":
		if res != nil && res.Label != "" {
			return "List " + res.Label
		}
		return "List"
	default:
		if res != nil && res.SingularLabel != "" {
			return "Get " + res.SingularLabel
		}
		return "Get"
	}
}

func (m *mcpRequest) add(res *Resource, operation string, action *Action, schema map[string]any, read bool) {
	openWorld := false
	title := mcpToolTitle(res, operation, action)
	annotations := &mcp.ToolAnnotations{
		Title:         title,
		ReadOnlyHint:  read,
		OpenWorldHint: &openWorld,
	}
	if action != nil {
		destructive := action.RequiresConfirmation
		annotations.DestructiveHint = &destructive
		annotations.IdempotentHint = action.Idempotent
	}
	resolved, err := resolveMCPSchema(schema)
	if err != nil {
		panic(fmt.Sprintf("asaka: MCP %s_%s schema: %v", res.Slug, operation, err))
	} // Schemas are also resolved at startup.

	handler := func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]any{}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return mcpFailure("Invalid tool arguments."), nil
		}
		if action != nil {
			_, header := findAction(res, action.Name)
			if !header && args["versions"] == nil {
				return mcpFailure("Read every record first and provide its version before running the action."), nil
			}
		}
		if err := resolved.Validate(args); err != nil {
			return mcpFailure("Invalid tool arguments: " + err.Error()), nil
		}
		r := m.r.WithContext(context.WithValue(ctx, apiRequestKey{}, &apiRequestState{rows: map[string]apiRowValues{}}))
		// SDK contexts preserve application services; authentication also lives in
		// the original request context, which is inherited by the stateless transport.
		hr := r.Request.Clone(r.Context())
		r = r.WithHTTP(hr)
		defer m.p.tenantChoice.Delete(r)
		out := apiResource(m.p.requestResource(r, res))
		if m.p.tenantUnknown(r, out) {
			return mcpFailure("Forbidden"), nil
		}
		var response *web.Response
		switch {
		case action == nil && operation == "list":
			// Preserve numeric spelling for query parameters; schema validation uses JSON scalar types.
			decoder := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
			decoder.UseNumber()
			_ = decoder.Decode(&args)
			q := r.URL.Query()
			for k, v := range args {
				q.Set(k, fmt.Sprint(v))
			}
			r.URL.RawQuery = q.Encode()
			c := *out
			if q.Get("pagination") == "cursor" || q.Has("cursor") {
				c.PaginationMode = PaginationCursor
			} else if q.Get("pagination") == "page" {
				c.PaginationMode = PaginationOffset
			}
			response = m.p.handleIndex(r, &c)
		case action == nil:
			var rawArgs map[string]json.RawMessage
			_ = json.Unmarshal(req.Params.Arguments, &rawArgs)
			r.SetPathValue("id", rawBulkID(rawArgs["id"]))
			response = m.p.handleViewPage(r, out)
		default:
			_, header := findAction(out, action.Name)
			b := req.Params.Arguments
			var body bulkBody
			if json.Unmarshal(b, &body) != nil {
				return mcpFailure("Invalid action input."), nil
			}
			if !header {
				for _, id := range body.IDs {
					if body.Versions[rawBulkID(id)] == "" {
						return mcpFailure("Read every record first and provide its version before running the action."), nil
					}
				}
			}
			if header && (!out.Policy.AllowsUpdate(r) || !out.Policy.AllowsView(r) || (action.Visible != nil && !action.Visible(nil)) || (action.Disabled != nil && action.Disabled(nil))) {
				return mcpFailure("Forbidden"), nil
			}
			if action.RequiresConfirmation && !body.DryRun {
				result, err := m.confirm(r, out, action, body, args, header)
				if err != nil {
					return mcpFailure(err.Error()), nil
				}
				if result != nil {
					return result, nil
				}
			}
			r = r.WithContext(WithAuditMeta(r, AuditMeta{
				Channel:      AuditChannelMCP,
				SourceDetail: res.Slug + "_" + action.Name,
			}))
			r.Body = io.NopCloser(bytes.NewReader(b))
			r.SetPathValue("action", action.Name)
			response = m.p.handleAction(r, out)
		}
		return mcpResponse(response), nil
	}
	name := res.Slug + "_" + operation
	description := toolDescription(res, operation, action)
	outputSchema := mcpActionOutputSchema()
	if action == nil && operation == "list" {
		outputSchema = mcpListOutputSchema()
	} else if action == nil {
		outputSchema = mcpGetOutputSchema()
	}
	if m.tools == nil {
		m.tools = map[string]assistantBinding{}
	}
	m.tools[name] = assistantBinding{tool: AssistantTool{Name: name, Description: description, InputSchema: schema}, res: res, action: action, operation: operation, call: handler}
	extra := []string{operation}
	if action != nil {
		extra = append(extra, action.Name, action.Label)
	}
	m.addCatalogTool(&mcp.Tool{
		Name:         name,
		Title:        title,
		Description:  description,
		InputSchema:  schema,
		OutputSchema: outputSchema,
		Annotations:  annotations,
	}, handler, res, extra...)
}
func mcpFailure(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
func mcpResponse(response *web.Response) *mcp.CallToolResult {
	if response.Cause() != nil {
		return mcpFailure(http.StatusText(web.StatusOf(response.Cause())))
	}
	var output map[string]any
	_ = json.Unmarshal(response.Body, &output)
	if run, ok := output["run"].(map[string]any); ok && response.Status == http.StatusAccepted {
		return &mcp.CallToolResult{StructuredContent: map[string]any{"status": "queued", "run_id": run["id"], "total": run["total"], "entries": output["entries"]}, Content: []mcp.Content{&mcp.TextContent{Text: "Queued; it will finish in the background. Check progress with action_runs_get."}}}
	}
	message := "OK"
	if v, ok := output["message"].(string); ok && v != "" {
		message = strings.Join(strings.Fields(v), " ")
	}
	failed := response.Status >= 400
	if failed && message == "OK" {
		if errs, ok := output["errors"]; ok {
			b, _ := json.Marshal(errs)
			message = string(b)
		} else {
			message = http.StatusText(response.Status)
		}
	}
	for _, field := range []string{"rejected", "failed", "skipped"} {
		if n, ok := output[field].(float64); ok && n > 0 {
			failed = true
		}
	}
	if failed && message == "OK" {
		if entries, ok := output["entries"].([]any); ok {
			for _, v := range entries {
				entry, _ := v.(map[string]any)
				if reason, ok := entry["reason"].(string); ok && reason != "" {
					message = strings.Join(strings.Fields(reason), " ")
					break
				}
			}
		}
	}
	return &mcp.CallToolResult{IsError: failed, StructuredContent: json.RawMessage(response.Body), Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}

func (m *mcpRequest) confirm(r *web.Request, res *Resource, a *Action, b bulkBody, args map[string]any, header bool) (*mcp.CallToolResult, error) {
	const reread = "Confirmation is invalid or expired. Read the records again and reconsider."
	if !res.Policy.AllowsView(r) || !res.Policy.AllowsUpdate(r) {
		return nil, fmt.Errorf("Forbidden")
	}
	token, _ := args["confirmation"].(string)
	expiry := date.Now(r).Add(10 * time.Minute).Unix()
	if token != "" {
		parts := strings.Split(token, ".")
		if len(parts) != 2 {
			return nil, fmt.Errorf(reread)
		}
		var err error
		expiry, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || date.Now(r).Unix() >= expiry || expiry > date.Now(r).Add(10*time.Minute).Unix() {
			return nil, fmt.Errorf(reread)
		}
	}
	tenant, _ := m.p.SelectedTenantID(r)
	payload := map[string]any{"panel": m.p.Prefix, "resource": res.Slug, "action": a.Name, "ids": b.IDs, "versions": b.Versions, "data": b.Data, "user": m.p.assistantIdentity(r), "tenant": tenant, "expiry": expiry}
	key := config.From(r).App.Key
	if strings.HasPrefix(key, "base64:") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(key, "base64:"))
		if err != nil {
			return nil, fmt.Errorf("Invalid application key.")
		}
		key = string(raw)
	}
	if key == "" {
		return nil, fmt.Errorf("An application key is required for confirmation.")
	}
	data, _ := json.Marshal(payload)
	purpose := hmac.New(sha256.New, []byte(key))
	_, _ = purpose.Write([]byte("asaka:mcp-confirm"))
	mac := hmac.New(sha256.New, purpose.Sum(nil))
	_, _ = mac.Write(data)
	expected := strconv.FormatInt(expiry, 10) + "." + hex.EncodeToString(mac.Sum(nil))
	alreadyUsed := func() *mcp.CallToolResult {
		return mcpResponse(web.JSON(map[string]any{"status": "already_used", "message": "This was already run or the confirmation was used. Check the record."}).WithStatus(409))
	}
	usedKey := "asaka:mcp-confirm:used:" + hex.EncodeToString(mac.Sum(nil))
	if token != "" {
		if !hmac.Equal([]byte(token), []byte(expected)) {
			return nil, fmt.Errorf(reread)
		}
		used, err := cache.Has(r, usedKey)
		if err != nil {
			return nil, fmt.Errorf("Unable to consume confirmation.")
		}
		if used {
			return alreadyUsed(), nil
		}
	}
	rows := []map[string]any{}
	if !header {
		entries, resp := m.p.bulkEntries(r, res, a, b)
		if resp != nil {
			return mcpResponse(resp), nil
		}
		run, response := m.p.prepareBulkAction(r, res, a, entries, b)
		if response != nil {
			return mcpResponse(response), nil
		}
		for _, e := range run.entries {
			if !e.pending() {
				return mcpResponse(run.finish("")), nil
			}
			if a.resume != nil {
				waiting, err := a.resume.waiting(r, e.rec)
				if err != nil {
					return nil, err
				}
				if !waiting {
					return mcpResponse(web.JSON(map[string]any{"status": "not_waiting", "message": m.p.tr(r).T("flashNotAwaiting")}).WithStatus(409)), nil
				}
			}
			rows = append(rows, map[string]any{"id": e.id(), "label": res.bulkLabel(e), "version": apiRecord(r, res, e.rec)["_version"]})
		}
	} else if a.Authorize != nil && !a.Authorize(r, nil) {
		return nil, fmt.Errorf("Forbidden")
	}
	if token != "" {
		added, err := cache.Add(r, usedKey, true, time.Unix(expiry, 0).Sub(date.Now(r)))
		if err != nil {
			return nil, fmt.Errorf("Unable to consume confirmation.")
		}
		if !added {
			return alreadyUsed(), nil
		}
		// Fail closed for overridden/custom stores that claim every Add wins.
		duplicate, err := cache.Add(r, usedKey, true, time.Unix(expiry, 0).Sub(date.Now(r)))
		if err != nil || duplicate {
			return nil, fmt.Errorf("MCP confirmation requires an atomic cache store that retains single-use tokens.")
		}
		return nil, nil
	}
	return &mcp.CallToolResult{StructuredContent: map[string]any{"rows": rows, "data": b.Data, "confirmation": expected, "expires_at": expiry}, Content: []mcp.Content{&mcp.TextContent{Text: "Review these records and input, then repeat with the confirmation token."}}}, nil
}

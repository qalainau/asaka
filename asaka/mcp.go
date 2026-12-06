package asaka

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// MCPConfig exposes API resources as stateless Streamable HTTP tools.
type MCPConfig struct{ Name, Instructions string }

func (p *Panel) WithMCP(cfg MCPConfig) *Panel { p.mcp = &cfg; return p }

var mcpToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (p *Panel) mcpError() error {
	if p.mcp == nil {
		return nil
	}
	if p.api == nil {
		return fmt.Errorf("asaka: WithMCP requires WithAPI")
	}
	names := map[string]bool{}
	for _, res := range p.Resources {
		if res == nil || !res.API {
			continue
		}
		toolNames := []string{res.Slug + "_list", res.Slug + "_get"}
		for _, group := range [][]Action{res.HeaderActions, res.RowActions, res.BulkActions} {
			for _, a := range group {
				if a.API {
					toolNames = append(toolNames, res.Slug+"_"+a.Name)
					if a.inputType != nil {
						if _, err := jsonschema.ForType(a.inputType, nil); err != nil {
							return fmt.Errorf("asaka: MCP action %s schema: %w", a.Name, err)
						}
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
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	route.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		r := hr.Context().Value(mcpRequestKey{}).(*web.Request)
		defer p.tenantChoice.Delete(r)
		sdk.ServeHTTP(w, hr)
	})).Middleware(mcpRequestMiddleware{})
}

type mcpRequest struct {
	p *Panel
	r *web.Request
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
	name := m.p.mcp.Name
	if name == "" {
		name = m.p.Title
	}
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "0.31.0"}, &mcp.ServerOptions{Instructions: m.p.mcp.Instructions})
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
				Fields []struct {
					Name, Type string
					Required   bool
				}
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
		listProps := map[string]any{"search": scalarSchema("string"), "page": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000000}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "per_page": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "cursor": scalarSchema("string"), "pagination": map[string]any{"type": "string", "enum": []string{"page", "cursor"}}, "dir": map[string]any{"type": "string", "enum": []string{"asc", "desc"}}}
		sorts := []string{}
		for _, f := range desc.Fields {
			if f.Sortable {
				sorts = append(sorts, f.Name)
			}
		}
		listProps["sort"] = map[string]any{"type": "string", "enum": sorts}
		visible := apiResource(m.p.requestResource(m.r, res))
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
		m.add(server, res, "list", nil, objectSchema(listProps), true)
		m.add(server, res, "get", nil, objectSchema(map[string]any{"id": map[string]any{"type": []string{"integer", "string"}}}, "id"), true)
		for _, ad := range desc.Actions {
			action, _ := findAction(res, ad.Name)
			props := map[string]any{}
			required := []string{}
			for _, f := range ad.Fields {
				props[f.Name] = scalarSchema(f.Type)
				if f.Required {
					required = append(required, f.Name)
				}
			}
			dataSchema := objectSchema(props, required...)
			var definitions any
			if action.inputType != nil {
				typed, _ := jsonschema.ForType(action.inputType, nil)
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
			input := map[string]any{"data": dataSchema, "confirmation": scalarSchema("string")}
			req := []string{}
			if len(required) > 0 {
				req = append(req, "data")
			}
			if !ad.Header {
				input["ids"] = map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": []string{"integer", "string"}}}
				input["versions"] = map[string]any{"type": "object", "additionalProperties": scalarSchema("string")}
				req = append(req, "ids", "versions")
			}
			schema := objectSchema(input, req...)
			if definitions != nil {
				schema["$defs"] = definitions
			}
			m.add(server, res, ad.Name, action, schema, false)
		}
	}
	return server
}

func (m *mcpRequest) add(s *mcp.Server, res *Resource, operation string, action *Action, schema map[string]any, read bool) {
	annotations := &mcp.ToolAnnotations{ReadOnlyHint: read}
	if action != nil {
		destructive := action.RequiresConfirmation
		annotations.DestructiveHint = &destructive
	}
	raw, _ := json.Marshal(schema)
	var js jsonschema.Schema
	err := json.Unmarshal(raw, &js)
	var resolved *jsonschema.Resolved
	if err == nil {
		resolved, err = js.Resolve(nil)
	}
	if err != nil {
		panic(fmt.Errorf("asaka: MCP schema %s_%s: %w", res.Slug, operation, err))
	}
	s.AddTool(&mcp.Tool{Name: res.Slug + "_" + operation, InputSchema: schema, Annotations: annotations}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
		r := m.r.WithContext(ctx)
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
			if action.RequiresConfirmation {
				result, err := m.confirm(r, out, action, body, args, header)
				if err != nil {
					return mcpFailure(err.Error()), nil
				}
				if result != nil {
					return result, nil
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
			r.SetPathValue("action", action.Name)
			response = m.p.handleAction(r, out)
		}
		return mcpResponse(response), nil
	})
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
			rows = append(rows, map[string]any{"id": e.id(), "label": res.bulkLabel(e), "version": apiRecord(r, res, e.rec)["_version"]})
		}
	} else if a.Authorize != nil && !a.Authorize(r, nil) {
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
	payload := map[string]any{"panel": m.p.Prefix, "resource": res.Slug, "action": a.Name, "ids": b.IDs, "versions": b.Versions, "data": b.Data, "user": auth.ID(r), "tenant": tenant, "expiry": expiry}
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
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(data)
	expected := strconv.FormatInt(expiry, 10) + "." + hex.EncodeToString(mac.Sum(nil))
	if token != "" {
		if !hmac.Equal([]byte(token), []byte(expected)) {
			return nil, fmt.Errorf(reread)
		}
		return nil, nil
	}
	return &mcp.CallToolResult{StructuredContent: map[string]any{"rows": rows, "data": b.Data, "confirmation": expected, "expires_at": expiry}, Content: []mcp.Content{&mcp.TextContent{Text: "Review these records and input, then repeat with the confirmation token."}}}, nil
}

package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (p *Panel) mcpPromptError() error {
	seen := map[string]bool{}
	check := func(prompt MCPPrompt) error {
		if !mcpToolName.MatchString(prompt.Name) {
			return fmt.Errorf("asaka: invalid MCP prompt name %q", prompt.Name)
		}
		if seen[prompt.Name] {
			return fmt.Errorf("asaka: duplicate MCP prompt name %q", prompt.Name)
		}
		if strings.TrimSpace(prompt.Content) == "" && prompt.Build == nil {
			return fmt.Errorf("asaka: MCP prompt %q requires Content or Build", prompt.Name)
		}
		seen[prompt.Name] = true
		return nil
	}
	if p.mcp != nil {
		for _, prompt := range p.mcp.Prompts {
			if err := check(prompt); err != nil {
				return err
			}
		}
	}
	for _, res := range p.Resources {
		if res == nil {
			continue
		}
		for _, prompt := range res.MCPPrompts {
			if err := check(prompt); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *mcpRequest) registerResources(server *mcp.Server) {
	panelTitle := m.p.Title
	if panelTitle == "" {
		panelTitle = "Panel"
	}

	server.AddResource(&mcp.Resource{
		URI:         "asaka://panel/schema",
		Name:        "panel_schema",
		Title:       panelTitle + " Schema",
		Description: "Permission-scoped schema of all API resources, fields, filters, and actions in this panel.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		r := m.r.WithContext(context.WithValue(ctx, apiRequestKey{}, &apiRequestState{}))
		r = r.WithHTTP(r.Request.Clone(r.Context()))
		defer m.p.tenantChoice.Delete(r)
		resp := m.p.describeAPI(r)
		if resp.Cause() != nil || resp.Status >= 400 {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(resp.Body),
			}},
		}, nil
	})

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "asaka://schema/{slug}",
		Name:        "resource_schema",
		Title:       "Resource Schema",
		Description: "Permission-scoped schema for a single API resource identified by its slug.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		slug := strings.TrimPrefix(req.Params.URI, "asaka://schema/")
		if slug == "" || strings.Contains(slug, "/") {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		r := m.r.WithContext(context.WithValue(ctx, apiRequestKey{}, &apiRequestState{}))
		r = r.WithHTTP(r.Request.Clone(r.Context()))
		defer m.p.tenantChoice.Delete(r)
		var discovery struct {
			Resources []json.RawMessage `json:"resources"`
		}
		if err := json.Unmarshal(m.p.describeAPI(r).Body, &discovery); err != nil {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		for _, raw := range discovery.Resources {
			var head struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &head) == nil && head.Name == slug {
				return &mcp.ReadResourceResult{
					Contents: []*mcp.ResourceContents{{
						URI:      req.Params.URI,
						MIMEType: "application/json",
						Text:     string(raw),
					}},
				}, nil
			}
		}
		return nil, mcp.ResourceNotFoundError(req.Params.URI)
	})

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "asaka://resources/{slug}/{id}",
		Name:        "resource_record",
		Title:       "Resource Record",
		Description: "Read a single API resource record (including _version and _actions) by resource slug and record ID.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		rest := strings.TrimPrefix(req.Params.URI, "asaka://resources/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		slug, id := parts[0], parts[1]
		var res *Resource
		for _, candidate := range m.p.Resources {
			if candidate != nil && candidate.API && candidate.Slug == slug {
				res = candidate
				break
			}
		}
		if res == nil {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		r := m.r.WithContext(context.WithValue(ctx, apiRequestKey{}, &apiRequestState{rows: map[string]apiRowValues{}}))
		r = r.WithHTTP(r.Request.Clone(r.Context()))
		defer m.p.tenantChoice.Delete(r)
		out := apiResource(m.p.requestResource(r, res))
		if m.p.tenantUnknown(r, out) || !out.Policy.AllowsView(r) {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		r.SetPathValue("id", id)
		resp := m.p.handleViewPage(r, out)
		if resp.Cause() != nil || resp.Status >= http.StatusBadRequest {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "application/json",
				Text:     string(resp.Body),
			}},
		}, nil
	})
}

func (m *mcpRequest) registerPrompts(server *mcp.Server) {
	registerOne := func(prompt MCPPrompt) {
		args := make([]*mcp.PromptArgument, 0, len(prompt.Arguments))
		for _, arg := range prompt.Arguments {
			args = append(args, &mcp.PromptArgument{
				Name:        arg.Name,
				Description: arg.Description,
				Required:    arg.Required,
			})
		}
		p := prompt
		server.AddPrompt(&mcp.Prompt{
			Name:        p.Name,
			Title:       p.Title,
			Description: p.Description,
			Arguments:   args,
		}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			provided := req.Params.Arguments
			if provided == nil {
				provided = map[string]string{}
			}
			for _, arg := range p.Arguments {
				if arg.Required && strings.TrimSpace(provided[arg.Name]) == "" {
					return nil, fmt.Errorf("missing required prompt argument %q", arg.Name)
				}
			}
			var text string
			var err error
			if p.Build != nil {
				r := m.r.WithContext(ctx)
				r = r.WithHTTP(r.Request.Clone(r.Context()))
				defer m.p.tenantChoice.Delete(r)
				text, err = p.Build(r, provided)
				if err != nil {
					return nil, err
				}
			} else {
				text = p.Content
				for k, v := range provided {
					text = strings.ReplaceAll(text, "{{"+k+"}}", v)
				}
			}
			return &mcp.GetPromptResult{
				Description: p.Description,
				Messages: []*mcp.PromptMessage{{
					Role:    "user",
					Content: &mcp.TextContent{Text: text},
				}},
			}, nil
		})
	}

	if m.p.mcp != nil {
		for _, prompt := range m.p.mcp.Prompts {
			registerOne(prompt)
		}
	}
	for _, res := range m.p.Resources {
		if res == nil || !res.API || len(res.MCPPrompts) == 0 {
			continue
		}
		out := apiResource(m.p.requestResource(m.r, res))
		if m.p.tenantUnknown(m.r, out) || !out.Policy.AllowsView(m.r) {
			continue
		}
		for _, prompt := range res.MCPPrompts {
			registerOne(prompt)
		}
	}
}

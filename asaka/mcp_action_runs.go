package asaka

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (m *mcpRequest) addActionRunTools() {
	if !m.p.hasQueuedAPIActions() {
		return
	}
	outputSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"run": map[string]any{"type": "object"},
		},
	}
	for _, cancel := range []bool{false, true} {
		name, title, description := "action_runs_get", "Get Action Run", "Read the status of your queued action run."
		if cancel {
			name, title, description = "action_runs_cancel", "Cancel Action Run", "Request cancellation of your queued action run."
		}
		schema := objectSchema(map[string]any{"id": map[string]any{"type": "string", "pattern": "^[a-f0-9]{32}$"}}, "id")
		resolved, err := resolveMCPSchema(schema)
		if err != nil {
			panic(err)
		}
		handler := func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := map[string]any{}
			if json.Unmarshal(req.Params.Arguments, &args) != nil || resolved.Validate(args) != nil {
				return mcpFailure("Invalid tool arguments."), nil
			}
			r := m.r.WithContext(context.WithValue(ctx, apiRequestKey{}, &apiRequestState{}))
			// Clone the HTTP request before assigning path values (tools can run concurrently).
			r = r.WithHTTP(r.Request.Clone(r.Context()))
			r.SetPathValue("id", args["id"].(string))
			defer m.p.tenantChoice.Delete(r)
			if cancel {
				return mcpResponse(m.p.handleActionRunCancel(r)), nil
			}
			return mcpResponse(m.p.handleActionRunGet(r)), nil
		}
		if m.tools == nil {
			m.tools = map[string]assistantBinding{}
		}
		m.tools[name] = assistantBinding{tool: AssistantTool{Name: name, Description: description, InputSchema: schema}, operation: name, call: handler}
		destructive := false
		openWorld := false
		annotations := &mcp.ToolAnnotations{
			Title:           title,
			ReadOnlyHint:    !cancel,
			DestructiveHint: &destructive,
			IdempotentHint:  cancel,
			OpenWorldHint:   &openWorld,
		}
		m.addCatalogTool(&mcp.Tool{
			Name:         name,
			Title:        title,
			Description:  description,
			InputSchema:  schema,
			OutputSchema: outputSchema,
			Annotations:  annotations,
		}, handler, nil, "action_runs", "queue")
	}
}

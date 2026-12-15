package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultMaxCatalogCalls = 10

func (m *mcpRequest) registerCatalogTools(server *mcp.Server) {
	maxCalls := defaultMaxCatalogCalls
	if m.p.mcp != nil && m.p.mcp.MaxCatalogCalls > 0 {
		maxCalls = m.p.mcp.MaxCatalogCalls
	}
	byName := make(map[string]mcpCatalogEntry, len(m.catalog))
	for _, entry := range m.catalog {
		byName[entry.tool.Name] = entry
	}

	openWorld := false

	searchSchema := objectSchema(map[string]any{
		"query":    scalarSchema("string"),
		"resource": scalarSchema("string"),
		"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
	})
	searchResolved, err := resolveMCPSchema(searchSchema)
	if err != nil {
		panic(err)
	}
	searchOutput := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tools": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"total": map[string]any{"type": "integer"},
		},
	}
	searchHandler := func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]any{}
		if len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return mcpFailure("Invalid tool arguments."), nil
			}
		}
		if err := searchResolved.Validate(args); err != nil {
			return mcpFailure("Invalid tool arguments: " + err.Error()), nil
		}
		query, _ := args["query"].(string)
		resourceFilter := strings.ToLower(strings.TrimSpace(fmt.Sprint(args["resource"])))
		if args["resource"] == nil {
			resourceFilter = ""
		}
		limit := 20
		if rawLimit, ok := args["limit"].(float64); ok && int(rawLimit) > 0 {
			limit = int(rawLimit)
		}

		tokens := strings.Fields(strings.ToLower(query))
		type scoredEntry struct {
			entry mcpCatalogEntry
			score int
			order int
		}
		matches := make([]scoredEntry, 0, len(m.catalog))
		for idx, entry := range m.catalog {
			if resourceFilter != "" && strings.ToLower(entry.resource) != resourceFilter {
				continue
			}
			score := 1
			if len(tokens) > 0 {
				matched := true
				score = 0
				nameLower := strings.ToLower(entry.tool.Name)
				titleLower := strings.ToLower(entry.tool.Title)
				resLower := strings.ToLower(entry.resource)
				for _, tok := range tokens {
					if !strings.Contains(entry.searchText, tok) {
						matched = false
						break
					}
					switch {
					case strings.Contains(nameLower, tok):
						score += 4
					case resLower != "" && strings.Contains(resLower, tok):
						score += 3
					case strings.Contains(titleLower, tok):
						score += 2
					default:
						score += 1
					}
				}
				if !matched {
					continue
				}
			}
			matches = append(matches, scoredEntry{entry: entry, score: score, order: idx})
		}
		sort.Slice(matches, func(i, j int) bool {
			if matches[i].score != matches[j].score {
				return matches[i].score > matches[j].score
			}
			return matches[i].order < matches[j].order
		})
		total := len(matches)
		if len(matches) > limit {
			matches = matches[:limit]
		}
		items := make([]map[string]any, 0, len(matches))
		for _, match := range matches {
			t := match.entry.tool
			item := map[string]any{
				"name":         t.Name,
				"title":        t.Title,
				"description":  t.Description,
				"resource":     match.entry.resource,
				"input_schema": t.InputSchema,
			}
			if t.OutputSchema != nil {
				item["output_schema"] = t.OutputSchema
			}
			if t.Annotations != nil {
				item["annotations"] = t.Annotations
			}
			items = append(items, item)
		}
		return &mcp.CallToolResult{
			StructuredContent: map[string]any{"tools": items, "total": total},
			Content:           []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Found %d matching tools (showing %d).", total, len(items))}},
		}, nil
	}
	server.AddTool(&mcp.Tool{
		Name:         "search_tools",
		Title:        "Search Tools",
		Description:  "Search available panel tools by keyword or resource slug to discover tool names and schemas before calling execute_tools.",
		InputSchema:  searchSchema,
		OutputSchema: searchOutput,
		Annotations: &mcp.ToolAnnotations{
			Title:         "Search Tools",
			ReadOnlyHint:  true,
			OpenWorldHint: &openWorld,
		},
	}, searchHandler)

	executeSchema := objectSchema(map[string]any{
		"calls": map[string]any{
			"type":     "array",
			"minItems": 1,
			"maxItems": maxCalls,
			"items": objectSchema(map[string]any{
				"name":      scalarSchema("string"),
				"arguments": map[string]any{"type": "object"},
			}, "name"),
		},
	}, "calls")
	executeResolved, err := resolveMCPSchema(executeSchema)
	if err != nil {
		panic(err)
	}
	executeOutput := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"results": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
		},
	}
	executeHandler := func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := map[string]any{}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return mcpFailure("Invalid tool arguments."), nil
		}
		if err := executeResolved.Validate(args); err != nil {
			return mcpFailure("Invalid tool arguments: " + err.Error()), nil
		}
		var body struct {
			Calls []struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"calls"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &body); err != nil {
			return mcpFailure("Invalid tool arguments."), nil
		}

		results := make([]map[string]any, 0, len(body.Calls))
		failedCount := 0
		for _, call := range body.Calls {
			entry, ok := byName[call.Name]
			if !ok {
				failedCount++
				results = append(results, map[string]any{
					"name":     call.Name,
					"is_error": true,
					"text":     fmt.Sprintf("Unknown or unauthorized tool %q.", call.Name),
				})
				continue
			}
			rawArgs := call.Arguments
			if len(rawArgs) == 0 || string(rawArgs) == "null" {
				rawArgs = json.RawMessage(`{}`)
			}
			subReq := &mcp.CallToolRequest{
				Params: &mcp.CallToolParamsRaw{
					Name:      call.Name,
					Arguments: rawArgs,
				},
			}
			res, err := entry.handler(ctx, subReq)
			if err != nil {
				failedCount++
				results = append(results, map[string]any{
					"name":     call.Name,
					"is_error": true,
					"text":     err.Error(),
				})
				continue
			}
			text := ""
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok && tc.Text != "" {
					if text != "" {
						text += "\n"
					}
					text += tc.Text
				}
			}
			item := map[string]any{
				"name":     call.Name,
				"is_error": res.IsError,
				"text":     text,
			}
			if res.StructuredContent != nil {
				item["structured_content"] = res.StructuredContent
			}
			if res.IsError {
				failedCount++
			}
			results = append(results, item)
		}
		allFailed := failedCount == len(results)
		summary := fmt.Sprintf("Executed %d tool(s): %d succeeded, %d failed.", len(results), len(results)-failedCount, failedCount)
		return &mcp.CallToolResult{
			IsError:           allFailed,
			StructuredContent: map[string]any{"results": results},
			Content:           []mcp.Content{&mcp.TextContent{Text: summary}},
		}, nil
	}
	destructive := true
	server.AddTool(&mcp.Tool{
		Name:         "execute_tools",
		Title:        "Execute Tools",
		Description:  "Execute one or more panel tools discovered via search_tools.",
		InputSchema:  executeSchema,
		OutputSchema: executeOutput,
		Annotations: &mcp.ToolAnnotations{
			Title:           "Execute Tools",
			DestructiveHint: &destructive,
			OpenWorldHint:   &openWorld,
		},
	}, executeHandler)
}

// Package anthropic adapts the official Anthropic Messages SDK to Asaka.
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/qalainau/asaka/asaka"
)

type Model struct {
	APIKey, Model   string
	MaxTokens       int64
	Effort, BaseURL string
	NoFallback      bool
}

func (m Model) Respond(ctx context.Context, req asaka.AssistantRequest) (asaka.AssistantReply, error) {
	opts := []option.RequestOption{}
	if m.APIKey != "" {
		opts = append(opts, option.WithAPIKey(m.APIKey))
	}
	if m.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(m.BaseURL))
	}
	client := sdk.NewClient(opts...)
	name := m.Model
	if name == "" {
		name = "claude-opus-5-5"
	}
	tokens := m.MaxTokens
	if tokens == 0 {
		tokens = 16000
	}
	params := sdk.BetaMessageNewParams{Model: sdk.Model(name), MaxTokens: tokens, System: []sdk.BetaTextBlockParam{{Text: req.System}}}
	if !m.NoFallback {
		params.Betas = []sdk.AnthropicBeta{"server-side-fallback-2026-07-01"}
		params.Fallbacks = sdk.BetaFallbacksParamOfDefault()
	}
	if m.Effort != "" {
		params.OutputConfig = sdk.BetaOutputConfigParam{Effort: sdk.BetaOutputConfigEffort(m.Effort)}
	}
	for _, message := range req.Messages {
		blocks := []sdk.BetaContentBlockParamUnion{}
		if message.Role == "assistant" && rawToolCallsMatch(message) {
			var raw []json.RawMessage
			if err := json.Unmarshal(message.Raw, &raw); err != nil {
				return asaka.AssistantReply{}, err
			}
			for _, b := range raw {
				blocks = append(blocks, param.Override[sdk.BetaContentBlockParamUnion](b))
			}
		} else {
			if message.Text != "" {
				blocks = append(blocks, sdk.NewBetaTextBlock(message.Text))
			}
			for _, call := range message.ToolCalls {
				blocks = append(blocks, sdk.NewBetaToolUseBlock(call.ID, call.Input, call.Name))
			}
			for _, result := range message.ToolResults {
				blocks = append(blocks, sdk.NewBetaToolResultBlock(result.ID, result.Content, result.IsError))
			}
		}
		if message.Role == "assistant" {
			params.Messages = append(params.Messages, sdk.BetaMessageParam{OfAssistant: &sdk.BetaAssistantMessageParam{Content: blocks}})
		} else {
			params.Messages = append(params.Messages, sdk.NewBetaUserMessage(blocks...))
		}
	}
	for _, tool := range req.Tools {
		schemaBytes, _ := json.Marshal(tool.InputSchema)
		var schema sdk.BetaToolInputSchemaParam
		if err := json.Unmarshal(schemaBytes, &schema); err != nil {
			return asaka.AssistantReply{}, err
		}
		params.Tools = append(params.Tools, sdk.BetaToolUnionParam{OfTool: &sdk.BetaToolParam{Name: tool.Name, Description: sdk.String(tool.Description), InputSchema: schema}})
	}
	response, err := client.Beta.Messages.New(ctx, params)
	if err != nil {
		return asaka.AssistantReply{}, err
	}
	if response.StopReason == "refusal" {
		return asaka.AssistantReply{}, errors.New("anthropic: model refused the request")
	}
	var envelope struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal([]byte(response.RawJSON()), &envelope); err != nil {
		return asaka.AssistantReply{}, err
	}
	reply := asaka.AssistantReply{Raw: envelope.Content}
	texts := []string{}
	for _, block := range response.Content {
		switch block.Type {
		case "text":
			texts = append(texts, block.Text)
		case "tool_use":
			reply.ToolCalls = append(reply.ToolCalls, asaka.AssistantToolCall{ID: block.ID, Name: block.Name, Input: block.Input})
		}
	}
	reply.Text = strings.Join(texts, "\n")
	return reply, nil
}

// rawToolCallsMatch preserves opaque thinking blocks only when the replay's tool
// identities agree with the transcript validated by the assistant turn handler.
func rawToolCallsMatch(message asaka.AssistantMessage) bool {
	if len(message.Raw) == 0 {
		return false
	}
	var blocks []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if json.Unmarshal(message.Raw, &blocks) != nil {
		return false
	}
	calls := map[string]string{}
	for _, call := range message.ToolCalls {
		if _, exists := calls[call.ID]; exists {
			return false
		}
		calls[call.ID] = call.Name
	}
	for _, block := range blocks {
		switch block.Type {
		case "text", "thinking", "redacted_thinking":
			continue
		case "tool_use":
			name, exists := calls[block.ID]
			if !exists || name != block.Name {
				return false
			}
			delete(calls, block.ID)
		default:
			return false
		}
	}
	return len(calls) == 0
}

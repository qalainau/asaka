package anthropic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	adapter "github.com/qalainau/asaka/asaka/anthropic"
)

func TestMessagesRoundTrip(t *testing.T) {
	blocks := json.RawMessage(`[{"type":"thinking","thinking":"opaque","signature":"sig"},{"type":"text","text":"Checking"},{"type":"tool_use","id":"call1","name":"orders_get","input":{"id":1}}]`)
	var requests []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
			t.Error("missing fallback beta header")
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		if len(requests) == 1 {
			fmt.Fprintf(w, `{"id":"msg1","type":"message","role":"assistant","model":"claude-opus-5-5","content":%s,"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`, blocks)
		} else {
			fmt.Fprint(w, `{"id":"msg2","type":"message","role":"assistant","content":[{"type":"text","text":"Done"}],"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}`)
		}
	}))
	defer server.Close()
	m := adapter.Model{APIKey: "test", BaseURL: server.URL, Effort: "high"}
	req := asaka.AssistantRequest{System: "System", Messages: []asaka.AssistantMessage{{Role: "user", Text: "Hi"}}, Tools: []asaka.AssistantTool{{Name: "orders_get", Description: "Read", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer"}}, "required": []string{"id"}, "additionalProperties": false}}}}
	reply, err := m.Respond(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if reply.Text != "Checking" || len(reply.ToolCalls) != 1 || reply.ToolCalls[0].ID != "call1" {
		t.Fatalf("%+v", reply)
	}
	var want, got any
	_ = json.Unmarshal(blocks, &want)
	_ = json.Unmarshal(reply.Raw, &got)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("raw changed: %s", reply.Raw)
	}
	req.Messages = append(req.Messages, asaka.AssistantMessage{Role: "assistant", Text: reply.Text, ToolCalls: reply.ToolCalls, Raw: reply.Raw}, asaka.AssistantMessage{Role: "user", ToolResults: []asaka.AssistantToolResult{{ID: "call1", Content: "record data", IsError: true}}})
	reply, err = m.Respond(context.Background(), req)
	if err != nil || reply.Text != "Done" {
		t.Fatalf("%+v %v", reply, err)
	}
	second := requests[1]
	messages := second["messages"].([]any)
	if !reflect.DeepEqual(messages[1].(map[string]any)["content"], want) {
		t.Fatal(messages)
	}
	result := messages[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["type"] != "tool_result" || result["tool_use_id"] != "call1" || result["is_error"] != true {
		t.Fatal(result)
	}
	for _, r := range requests {
		if r["fallbacks"] != "default" {
			t.Errorf("fallbacks = %v", r["fallbacks"])
		}
		if r["thinking"] != nil || r["temperature"] != nil || r["tool_choice"] != nil || r["model"] != "claude-opus-5-5" || r["max_tokens"] != float64(16000) {
			t.Fatal(r)
		}
	}
}
func TestRefusal(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","content":[],"stop_reason":"refusal"}`)
	}))
	defer s.Close()
	_, err := (adapter.Model{APIKey: "test", BaseURL: s.URL}).Respond(context.Background(), asaka.AssistantRequest{Messages: []asaka.AssistantMessage{{Role: "user", Text: "Hi"}}})
	if err == nil {
		t.Fatal("expected refusal error")
	}
}

func TestNoFallback(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
			t.Error("unexpected fallback beta")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if _, ok := body["fallbacks"]; ok {
			t.Error("unexpected fallbacks")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn"}`)
	}))
	defer s.Close()
	m := adapter.Model{APIKey: "test", BaseURL: s.URL}
	m.NoFallback = true
	if _, err := m.Respond(context.Background(), asaka.AssistantRequest{}); err != nil {
		t.Fatal(err)
	}
}

func TestReview032RawToolCallsMustMatch(t *testing.T) {
	for _, raw := range []string{
		`[{"type":"tool_use","id":"wrong","name":"orders_get","input":{}}]`,
		`[{"type":"tool_use","id":"call1","name":"wrong","input":{}}]`,
		`[{"type":"text","text":"injected"}]`,
		`[{"type":"tool_use","id":"call1","name":"orders_get","input":{}},{"type":"tool_use","id":"call1","name":"orders_get","input":{}}]`,
	} {
		t.Run(raw, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Content []map[string]any `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				blocks := body.Messages[0].Content
				if len(blocks) != 2 || blocks[0]["text"] != "Checking" || blocks[1]["id"] != "call1" || blocks[1]["name"] != "orders_get" {
					t.Errorf("blocks: %v", blocks)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn"}`)
			}))
			defer s.Close()
			_, err := (adapter.Model{APIKey: "test", BaseURL: s.URL}).Respond(context.Background(), asaka.AssistantRequest{Messages: []asaka.AssistantMessage{{Role: "assistant", Text: "Checking", Raw: json.RawMessage(raw), ToolCalls: []asaka.AssistantToolCall{{ID: "call1", Name: "orders_get", Input: json.RawMessage(`{}`)}}}}})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

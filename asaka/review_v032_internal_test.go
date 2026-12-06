package asaka

import (
	"bytes"
	"context"
	"encoding/json"
	"go.laravel.com/config"
	"go.laravel.com/web"
	"net/http"
	"testing"
)

func TestReview032AssistantDiscard(t *testing.T) {
	for _, store := range []string{"discard", "failover"} {
		t.Run(store, func(t *testing.T) {
			p := New("Test", "/admin").WithoutAuth().Register(&Resource{Slug: "docs", Table: "docs", API: true}).WithAssistant(AssistantConfig{Model: internalAssistant{}})
			cfg := &config.Config{Cache: config.Cache{Store: store, FailoverStores: []string{"memory", "discard"}}}
			if err := p.assistantError(cfg); err == nil {
				t.Fatal("discard must be rejected without confirmation actions")
			}
		})
	}
}
func TestReview032ConfirmIDRoundTrip(t *testing.T) {
	const input = `{"input":{"data":{"n":9007199254740993},"ids":[9007199254740993]}}`
	req, _ := http.NewRequestWithContext(context.Background(), "POST", "/assistant/confirm", bytes.NewBufferString(input))
	var body struct {
		Input map[string]any `json:"input"`
	}
	if response := New("Test", "/admin").assistantBody(web.NewRequest(req), &body); response != nil {
		t.Fatal(response)
	}
	raw, _ := json.Marshal(body)
	if string(raw) != input {
		t.Fatalf("round trip: %s", raw)
	}
}

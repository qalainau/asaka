package asaka

import (
	"context"
	"encoding/json"
	"testing"

	"go.laravel.com/config"
)

func TestAssistantStartupChecks(t *testing.T) {
	for _, kind := range []string{"model", "node", "entry", "discard", "resources"} {
		t.Run(kind, func(t *testing.T) {
			p := New("Test", "/admin").WithoutAuth().Register(&Resource{Slug: "docs", Table: "docs", API: true})
			switch kind {
			case "model":
				p.WithAssistant(AssistantConfig{})
			case "node":
				p.Resources[0].FormSchema = Schema(Section("Group", Assistant("Help")))
			case "entry":
				p.Resources[0].InfolistSchema = Infolist(EntryNode(AssistantEntry("Help")))
			case "resources":
				p.Resources[0].API = false
				p.WithAssistant(AssistantConfig{Model: internalAssistant{}})
			case "discard":
				p.WithAssistant(AssistantConfig{Model: internalAssistant{}})
				p.Resources[0].RowActions = []Action{NewAction("approve", "Approve").WithAPI().WithConfirm("Sure?").WithRun(func(context.Context, []int64) (string, error) { return "", nil })}
			}
			cfg := &config.Config{}
			cfg.Cache.Store = "discard"
			if err := p.assistantError(cfg); err == nil {
				t.Fatal("expected startup error")
			}
		})
	}
}

type internalAssistant struct{}

func (internalAssistant) Respond(context.Context, AssistantRequest) (AssistantReply, error) {
	return AssistantReply{}, nil
}

func TestAssistantPropsTranslateTitleForRequest(t *testing.T) {
	p := New("Test", "/admin").WithLabelTranslations("ja", map[string]string{"Record assistant": "レコードのアシスタント"}).
		WithAssistant(AssistantConfig{Model: internalAssistant{}, Title: "Record assistant", Launcher: true})
	for _, tc := range []struct{ locale, title string }{
		{"ja", "レコードのアシスタント"}, {"en", "Record assistant"}, {"ja", "レコードのアシスタント"},
	} {
		r := i18nRequest(tc.locale)
		for _, props := range []map[string]any{p.assistantProps(r), p.assistantPageProps(r)["asaka"].(map[string]any)["assistant"].(map[string]any)} {
			if got := props["title"]; got != tc.title {
				t.Errorf("%s title = %v, want %s", tc.locale, got, tc.title)
			}
			if props["launcher"] != true || props["endpoint"] != "/admin/assistant" || props["confirm_endpoint"] != "/admin/assistant/confirm" {
				t.Fatalf("assistant props changed: %v", props)
			}
		}
	}
	if p.assistant.Title != "Record assistant" {
		t.Fatal("translation mutated configured title")
	}
}

func TestAssistantEntryAtInfolistRoot(t *testing.T) {
	res := &Resource{InfolistSchema: Infolist(AssistantEntry("Help").Node())}
	data, err := json.Marshal(res.EffectiveInfolist())
	if err != nil {
		t.Fatal(err)
	}
	var nodes []InfolistNode
	if err := json.Unmarshal(data, &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Kind != "entry" || nodes[0].Entry == nil || nodes[0].Entry.Type != "assistant" || nodes[0].Entry.Label != "Help" {
		t.Fatalf("root assistant lost in infolist: %s", data)
	}
}

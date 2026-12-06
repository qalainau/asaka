package asaka

import (
	"context"
	"go.laravel.com/config"
	"testing"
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

package asaka

import (
	"context"
	"encoding/json"
	"go.laravel.com/web"
	"reflect"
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

func TestAssistantPropsSendUntranslatedTitle(t *testing.T) {
	p := New("Test", "/admin").WithLabelTranslations("ja", map[string]string{"Record assistant": "レコードのアシスタント"}).
		WithAssistant(AssistantConfig{Model: internalAssistant{}, Title: "Record assistant", Launcher: true})
	for _, tc := range []struct{ locale, title string }{
		{"ja", "Record assistant"}, {"en", "Record assistant"},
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

func TestAPIActionsDedupeAndPreferRowChecks(t *testing.T) {
	for _, mode := range []string{"enabled", "disabled", "hidden", "denied", "not_api"} {
		t.Run(mode, func(t *testing.T) {
			row := NewAction("touch", "Touch").WithAPI()
			switch mode {
			case "disabled":
				row.Disabled = func(map[string]any) bool { return true }
			case "hidden":
				row.Visible = func(map[string]any) bool { return false }
			case "denied":
				row.Authorize = func(*web.Request, map[string]any) bool { return false }
			case "not_api":
				row.API = false
			}
			res := &Resource{RowActions: []Action{row}, BulkActions: []Action{NewAction("touch", "Bulk").WithAPI(), NewAction("other", "Other").WithAPI()}}
			names := New("Test", "/admin").apiActions(i18nRequest("en"), res, map[string]any{"id": 1})
			want := []string{"other"}
			if mode == "enabled" {
				want = []string{"touch", "other"}
			}
			if !reflect.DeepEqual(names, want) {
				t.Fatalf("got %v want %v", names, want)
			}
		})
	}
}

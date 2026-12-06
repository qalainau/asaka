package asaka

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
)

func TestMCPConcurrentToolState(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{}, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))
	shared := &apiRequestState{rows: map[string]apiRowValues{}}
	ctx, cancel := context.WithTimeout(context.WithValue(c.Context(), apiRequestKey{}, shared), 10*time.Second)
	defer cancel()
	hr, _ := http.NewRequestWithContext(ctx, "POST", "/mcp", nil)
	r := web.NewRequest(hr)
	p := New("Test", "/admin").WithoutAuth()
	var mu sync.Mutex
	seen := map[*apiRequestState]bool{}
	a := NewAction("run", "Run").WithRun(func(ctx context.Context, _ []int64) (string, error) {
		state, _ := ctx.Value(apiRequestKey{}).(*apiRequestState)
		mu.Lock()
		defer mu.Unlock()
		if state == nil || state == shared || seen[state] {
			t.Error("tool call reused API request state")
		}
		seen[state] = true
		return "OK", nil
	})
	res := &Resource{Slug: "docs", HeaderActions: []Action{a}}
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	(&mcpRequest{p: p, r: r}).add(s, res, "run", &a, objectSchema(map[string]any{}), false)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Go(func() {
			result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "docs_run", Arguments: map[string]any{}})
			if err != nil || result.IsError {
				t.Errorf("result=%+v err=%v", result, err)
			}
		})
	}
	wg.Wait()
	if len(seen) != 16 {
		t.Fatalf("states=%d, want 16", len(seen))
	}
}

func TestMCPPruneDefinitions(t *testing.T) {
	schema := objectSchema(map[string]any{"data": map[string]any{"$ref": "#/$defs/Visible"}})
	defs := map[string]any{
		"Visible": objectSchema(map[string]any{"child": map[string]any{"$ref": "#/$defs/Child"}}),
		"Child":   map[string]any{"type": "string"},
		"Hidden":  objectSchema(map[string]any{"secret": scalarSchema("string")}),
	}
	used := reachableMCPDefinitions(schema, defs)
	if len(used) != 2 || used["Hidden"] != nil || used["Child"] == nil {
		t.Fatal(used)
	}
	schema["$defs"] = used
	if _, err := resolveMCPSchema(schema); err != nil {
		t.Fatal(err)
	}
	schema["$defs"] = map[string]any{}
	if _, err := resolveMCPSchema(schema); err == nil {
		t.Fatal("missing ref should fail resolution")
	}
}

func TestMCPStartupActionChecks(t *testing.T) {
	for _, kind := range []string{"handler", "schema"} {
		t.Run(kind, func(t *testing.T) {
			a := NewAction("run", "Run").WithAPI()
			if kind == "schema" {
				a = a.WithRun(func(context.Context, []int64) (string, error) { return "", nil })
				a.inputType = reflect.TypeFor[struct{ Bad complex128 }]()
			}
			p := New("Test", "/admin").WithAPI(APIConfig{}).WithMCP(MCPConfig{}).Register(&Resource{Slug: "docs", Table: "docs", API: true, HeaderActions: []Action{a}})
			if err := p.mcpError(); err == nil {
				t.Fatal("expected startup error")
			}
		})
	}
}

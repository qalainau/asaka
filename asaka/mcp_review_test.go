package asaka_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/db"
)

func TestMCPReviewProxyAndBatches(t *testing.T) {
	c := mcpClient(t).WithToken("test").WithHeader("Accept", "application/json, text/event-stream")
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"proxy", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, 200},
		{"batch", " \n\t" + `[{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}]`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("POST", "http://app.example.com/api/admin/mcp", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp := c.WithContext(func(ctx context.Context) context.Context {
				return context.WithValue(ctx, http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8000})
			}).Do(req)
			resp.AssertStatus(tc.want)
		})
	}
	// No version header: the SDK otherwise accepts legacy batches.
	req, _ := http.NewRequest("POST", "/api/admin/mcp", bytes.NewBufferString(` [{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`))
	req.Header.Set("Content-Type", "application/json")
	c.Do(req).AssertStatus(400).AssertSee(`"code":-32600`)
}

func TestMCPReviewSingleUse(t *testing.T) {
	for _, header := range []bool{false, true} {
		t.Run(map[bool]string{false: "row", true: "header"}[header], func(t *testing.T) {
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				p.Resources[0].BulkActions[0] = p.Resources[0].BulkActions[0].WithConfirm("Review?").WithEach(func(context.Context, map[string]any, map[string]any) error { calls++; return nil })
				p.Resources[0].HeaderActions = []asaka.Action{asaka.NewAction("purge", "Purge").WithAPI().WithConfirm("Sure?").WithRun(func(context.Context, []int64) (string, error) { calls++; return "OK", nil })}
			})
			apiSeed(t, c, 1, "Alpha")
			c = c.WithToken("test")
			name, args := "docs_purge", map[string]any{}
			if !header {
				name = "docs_touch"
				args = map[string]any{"ids": []int{1}, "versions": map[string]string{"1": mcpGetVersion(t, c, 1)}, "data": map[string]any{"note": "OK"}}
			}
			args["confirmation"] = mcpCall(t, c, name, args)["structuredContent"].(map[string]any)["confirmation"]
			for i := 0; i < 3; i++ {
				result := mcpCall(t, c, name, args)
				if (result["isError"] == true) != (i > 0) {
					t.Errorf("call %d: %+v", i, result)
				}
			}
			if calls != 1 {
				t.Fatalf("runs=%d, want 1", calls)
			}
		})
	}
}

func TestMCPReviewVersionOutputHash(t *testing.T) {
	calls := 0
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].BulkActions[0].Each = func(context.Context, map[string]any, map[string]any) error { calls++; return nil }
	})
	apiSeed(t, c, 1, "Alpha")
	c = c.WithToken("test")
	v := mcpGetVersion(t, c, 1)
	list := mcpCall(t, c, "docs_list", map[string]any{})["structuredContent"].(map[string]any)["data"].([]any)
	if list[0].(map[string]any)["_version"] != v {
		t.Fatal("get/list versions differ")
	}
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET title='Changed' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if mcpGetVersion(t, c, 1) == v {
		t.Error("visible output changed but version did not")
	}
	result := mcpCall(t, c, "docs_touch", map[string]any{"ids": []int{1}, "versions": map[string]string{"1": v}, "data": map[string]any{"note": "OK"}})
	if calls != 0 || result["isError"] != true {
		t.Fatalf("stale call ran: runs=%d result=%+v", calls, result)
	}
}

func TestMCPReviewListNumbers(t *testing.T) {
	c := mcpClient(t).WithToken("test")
	result := mcpCall(t, c, "docs_list", map[string]any{"page": 1000000})
	if result["isError"] == true {
		t.Fatal(result)
	}
}

func TestMCPReviewConcurrentCalls(t *testing.T) {
	c := mcpClient(t)
	apiSeed(t, c, 1, "Alpha")
	c = c.WithToken("test")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Go(func() { mcpGetVersion(t, c, 1) })
	}
	wg.Wait()
}

func TestMCPReviewActionTransaction(t *testing.T) {
	for _, kind := range []string{"each", "run"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := mcpClient(t, func(p *asaka.Panel) {
				check := func(ctx context.Context) {
					calls++
					if !db.InTransaction(ctx) {
						t.Error("version check and action must share a transaction")
					}
					if _, err := db.From(ctx).ExecContext(ctx, `UPDATE rs_docs SET title='Committed' WHERE id=1`); err != nil {
						t.Error(err)
					}
				}
				a := &p.Resources[0].BulkActions[0]
				if kind == "each" {
					a.Each = func(ctx context.Context, _ map[string]any, _ map[string]any) error { check(ctx); return nil }
				} else {
					a.Each = nil
					*a = a.WithRun(func(ctx context.Context, _ []int64) (string, error) { check(ctx); return "OK", nil })
				}
			})
			apiSeed(t, c, 1, "Alpha")
			c = c.WithToken("test")
			result := mcpCall(t, c, "docs_touch", map[string]any{"ids": []int{1}, "versions": map[string]string{"1": mcpGetVersion(t, c, 1)}, "data": map[string]any{"note": "OK"}})
			if result["isError"] == true || calls != 1 {
				t.Fatalf("runs=%d result=%+v", calls, result)
			}
			var title string
			if err := db.From(c.Context()).QueryRowContext(c.Context(), `SELECT title FROM rs_docs WHERE id=1`).Scan(&title); err != nil || title != "Committed" {
				t.Fatalf("title=%s err=%v", title, err)
			}
		})
	}
}

func TestMCPReviewPurposeKey(t *testing.T) {
	c := mcpClient(t, func(p *asaka.Panel) {
		p.Resources[0].HeaderActions = []asaka.Action{asaka.NewAction("purge", "Purge").WithAPI().WithConfirm("Sure?").WithRun(func(context.Context, []int64) (string, error) { return "OK", nil })}
	}).WithToken("test")
	preview := mcpCall(t, c, "docs_purge", map[string]any{})["structuredContent"].(map[string]any)
	token := preview["confirmation"].(string)
	payload, _ := json.Marshal(map[string]any{"panel": "/admin", "resource": "docs", "action": "purge", "ids": nil, "versions": nil, "data": nil, "user": "1", "tenant": "1", "expiry": preview["expires_at"]})
	purpose := hmac.New(sha256.New, []byte("0123456789abcdef0123456789abcdef"))
	_, _ = purpose.Write([]byte("asaka:mcp-confirm"))
	mac := hmac.New(sha256.New, purpose.Sum(nil))
	_, _ = mac.Write(payload)
	if strings.Split(token, ".")[1] != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("confirmation MAC does not use the purpose key")
	}
}

func TestMCPReviewVersionExcludesHiddenOutput(t *testing.T) {
	c := mcpClient(t)
	apiSeed(t, c, 1, "Alpha")
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `ALTER TABLE rs_docs ADD COLUMN secret TEXT`); err != nil {
		t.Fatal(err)
	}
	c = c.WithToken("test")
	v := mcpGetVersion(t, c, 1)
	if _, err := db.From(c.Context()).ExecContext(c.Context(), `UPDATE rs_docs SET secret='hidden' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if mcpGetVersion(t, c, 1) != v {
		t.Fatal("hidden output changed version")
	}
}

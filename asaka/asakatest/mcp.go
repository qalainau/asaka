package asakatest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
)

// MCPTester provides a fluent client for asserting against an Asaka MCP endpoint.
type MCPTester struct {
	t       *testing.T
	handler http.Handler
	path    string
	headers map[string]string
}

// MCP returns a fluent MCP test helper targeting this panel's /api{prefix}/mcp endpoint.
func (h *Harness) MCP() *MCPTester {
	h.t.Helper()
	prefix := strings.TrimRight(h.panel.Prefix, "/")
	return NewMCP(h.t, h.handler, "/api"+prefix+"/mcp")
}

// NewMCPPanel mounts panel via asaka.Package onto an isolated Laravel Go app so API and MCP routes
// are registered in the API group, and returns a fluent MCPTester for /api{prefix}/mcp.
func NewMCPPanel(t *testing.T, panel *asaka.Panel) *MCPTester {
	t.Helper()
	if panel.Guard == nil && (panel.Auth == nil || !panel.Auth.Enabled) {
		panel.WithoutAuth()
	}
	cfg := config.Default()
	cfg.App.Key = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	app, err := laravel.New(laravel.Options{
		Config:   cfg,
		Packages: []laravel.Package{asaka.Package(panel)},
	})
	if err != nil {
		t.Fatalf("asakatest: initialize MCP app: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	prefix := strings.TrimRight(panel.Prefix, "/")
	return NewMCP(t, app, "/api"+prefix+"/mcp")
}

// NewMCP creates a fluent MCP test helper targeting endpoint on any http.Handler.
func NewMCP(t *testing.T, handler http.Handler, endpoint string) *MCPTester {
	t.Helper()
	return &MCPTester{
		t:       t,
		handler: handler,
		path:    endpoint,
		headers: map[string]string{
			"Accept":               "application/json, text/event-stream",
			"Content-Type":         "application/json",
			"MCP-Protocol-Version": "2025-06-18",
		},
	}
}

func (m *MCPTester) clone() *MCPTester {
	headers := make(map[string]string, len(m.headers))
	for k, v := range m.headers {
		headers[k] = v
	}
	return &MCPTester{t: m.t, handler: m.handler, path: m.path, headers: headers}
}

// WithToken returns a copy of MCPTester sending an Authorization Bearer token.
func (m *MCPTester) WithToken(token string) *MCPTester {
	c := m.clone()
	c.headers["Authorization"] = "Bearer " + token
	return c
}

// WithHeader returns a copy of MCPTester with an additional HTTP header.
func (m *MCPTester) WithHeader(key, value string) *MCPTester {
	c := m.clone()
	c.headers[key] = value
	return c
}

// WithTenant returns a copy of MCPTester selecting the given tenant ID via X-Asaka-Tenant.
func (m *MCPTester) WithTenant(tenantID string) *MCPTester {
	return m.WithHeader("X-Asaka-Tenant", tenantID)
}

// WithPath returns a copy of MCPTester targeting a custom MCP endpoint path.
func (m *MCPTester) WithPath(path string) *MCPTester {
	c := m.clone()
	c.path = path
	return c
}

// RawPost sends an arbitrary JSON-RPC payload and returns the raw HTTP response recorder.
func (m *MCPTester) RawPost(body any) *httptest.ResponseRecorder {
	m.t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		m.t.Fatalf("asakatest: encode MCP request: %v", err)
	}
	target := m.path
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = "http://localhost" + target
	}
	req := httptest.NewRequest(http.MethodPost, target, &buf)
	for k, v := range m.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	m.handler.ServeHTTP(rec, req)
	return rec
}

// RPC sends a JSON-RPC request, asserts HTTP 200, and decodes the response object.
func (m *MCPTester) RPC(method string, params any) map[string]any {
	m.t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	rec := m.RawPost(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if rec.Code != http.StatusOK {
		m.t.Fatalf("asakatest: MCP %s returned HTTP %d: %s", method, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		m.t.Fatalf("asakatest: decode MCP %s response: %v (%s)", method, err, rec.Body.String())
	}
	return out
}

func (m *MCPTester) rpcResult(method string, params any) map[string]any {
	m.t.Helper()
	resp := m.RPC(method, params)
	if resp["error"] != nil {
		m.t.Fatalf("asakatest: MCP %s returned protocol error: %+v", method, resp["error"])
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		m.t.Fatalf("asakatest: MCP %s missing result object: %+v", method, resp)
	}
	return result
}

// Initialize sends an MCP initialize request and returns the result payload.
func (m *MCPTester) Initialize() map[string]any {
	m.t.Helper()
	return m.rpcResult("initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "asakatest", "version": "1"},
	})
}

// ListTools calls tools/list and returns the advertised tool objects.
func (m *MCPTester) ListTools() []map[string]any {
	m.t.Helper()
	return extractMapSlice(m.t, m.rpcResult("tools/list", map[string]any{})["tools"], "tools")
}

// CallTool invokes a named tool via tools/call and wraps the response for fluent assertions.
func (m *MCPTester) CallTool(name string, args any) *MCPResult {
	m.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	return &MCPResult{
		t:   m.t,
		raw: m.rpcResult("tools/call", map[string]any{"name": name, "arguments": args}),
	}
}

// ListResources calls resources/list and returns the advertised static resources.
func (m *MCPTester) ListResources() []map[string]any {
	m.t.Helper()
	return extractMapSlice(m.t, m.rpcResult("resources/list", map[string]any{})["resources"], "resources")
}

// ListResourceTemplates calls resources/templates/list and returns the advertised resource templates.
func (m *MCPTester) ListResourceTemplates() []map[string]any {
	m.t.Helper()
	return extractMapSlice(m.t, m.rpcResult("resources/templates/list", map[string]any{})["resourceTemplates"], "resourceTemplates")
}

// ReadResource calls resources/read for uri and returns the wrapped content result.
func (m *MCPTester) ReadResource(uri string) *MCPResourceResult {
	m.t.Helper()
	res := m.rpcResult("resources/read", map[string]any{"uri": uri})
	contents := extractMapSlice(m.t, res["contents"], "contents")
	if len(contents) == 0 {
		m.t.Fatalf("asakatest: resources/read %q returned empty contents", uri)
	}
	return &MCPResourceResult{t: m.t, content: contents[0]}
}

// ListPrompts calls prompts/list and returns the advertised prompts.
func (m *MCPTester) ListPrompts() []map[string]any {
	m.t.Helper()
	return extractMapSlice(m.t, m.rpcResult("prompts/list", map[string]any{})["prompts"], "prompts")
}

// GetPrompt calls prompts/get and returns the wrapped prompt result.
func (m *MCPTester) GetPrompt(name string, args map[string]string) *MCPPromptResult {
	m.t.Helper()
	params := map[string]any{"name": name}
	if args != nil {
		params["arguments"] = args
	}
	return &MCPPromptResult{t: m.t, raw: m.rpcResult("prompts/get", params)}
}

// MCPResult wraps a tools/call result for fluent assertions.
type MCPResult struct {
	t   *testing.T
	raw map[string]any
}

// AssertOK fails the test if the tool result has isError == true.
func (r *MCPResult) AssertOK() *MCPResult {
	r.t.Helper()
	if r.raw["isError"] == true {
		r.t.Fatalf("asakatest: expected MCP tool success, got error: %+v", r.raw)
	}
	return r
}

// AssertError fails the test unless the tool result has isError == true.
func (r *MCPResult) AssertError() *MCPResult {
	r.t.Helper()
	if r.raw["isError"] != true {
		r.t.Fatalf("asakatest: expected MCP tool error, got success: %+v", r.raw)
	}
	return r
}

// Text returns the concatenated text content of the tool result.
func (r *MCPResult) Text() string {
	items, _ := r.raw["content"].([]any)
	parts := make([]string, 0, len(items))
	for _, item := range items {
		m, _ := item.(map[string]any)
		if text, ok := m["text"].(string); ok && text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

// AssertTextContains fails the test if the tool's text response does not contain substr.
func (r *MCPResult) AssertTextContains(substr string) *MCPResult {
	r.t.Helper()
	if !strings.Contains(r.Text(), substr) {
		r.t.Fatalf("asakatest: expected MCP text to contain %q, got %q", substr, r.Text())
	}
	return r
}

// Structured returns the structuredContent map from the tool result.
func (r *MCPResult) Structured() map[string]any {
	r.t.Helper()
	sc, ok := r.raw["structuredContent"].(map[string]any)
	if !ok {
		r.t.Fatalf("asakatest: expected structuredContent object, got %+v", r.raw["structuredContent"])
	}
	return sc
}

// ConfirmationToken extracts structuredContent.confirmation for two-step destructive actions.
func (r *MCPResult) ConfirmationToken() string {
	r.t.Helper()
	tok, _ := r.Structured()["confirmation"].(string)
	if tok == "" {
		r.t.Fatalf("asakatest: expected confirmation token in structuredContent, got %+v", r.Structured())
	}
	return tok
}

// AssertStructuredPath asserts the value at a dot-delimited path inside structuredContent
// (supports array indexes such as "tools.0.name" or "data.title").
func (r *MCPResult) AssertStructuredPath(dotPath string, want any) *MCPResult {
	r.t.Helper()
	got, ok := lookupPath(r.Structured(), dotPath)
	if !ok {
		r.t.Fatalf("asakatest: path %q not found in structuredContent: %+v", dotPath, r.Structured())
	}
	if !jsonValueEqual(got, want) {
		r.t.Fatalf("asakatest: structuredContent[%q] = %#v (%T), want %#v (%T)", dotPath, got, got, want, want)
	}
	return r
}

// AssertStructuredCount asserts the length of the array or object at dotPath inside structuredContent.
func (r *MCPResult) AssertStructuredCount(dotPath string, want int) *MCPResult {
	r.t.Helper()
	var target any = r.Structured()
	if dotPath != "" {
		var ok bool
		target, ok = lookupPath(r.Structured(), dotPath)
		if !ok {
			r.t.Fatalf("asakatest: path %q not found in structuredContent: %+v", dotPath, r.Structured())
		}
	}
	switch v := target.(type) {
	case []any:
		if len(v) != want {
			r.t.Fatalf("asakatest: len(structuredContent[%q]) = %d, want %d", dotPath, len(v), want)
		}
	case map[string]any:
		if len(v) != want {
			r.t.Fatalf("asakatest: len(structuredContent[%q]) = %d, want %d", dotPath, len(v), want)
		}
	default:
		r.t.Fatalf("asakatest: structuredContent[%q] is %T, expected array or object", dotPath, target)
	}
	return r
}

// MCPResourceResult wraps a resources/read content item.
type MCPResourceResult struct {
	t       *testing.T
	content map[string]any
}

// Text returns the resource's text body.
func (r *MCPResourceResult) Text() string {
	text, _ := r.content["text"].(string)
	return text
}

// JSON decodes the resource's text body as a JSON object.
func (r *MCPResourceResult) JSON() map[string]any {
	r.t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(r.Text()), &out); err != nil {
		r.t.Fatalf("asakatest: decode MCP resource JSON: %v (%s)", err, r.Text())
	}
	return out
}

// AssertMIMEType fails the test if the resource MIME type does not match want.
func (r *MCPResourceResult) AssertMIMEType(want string) *MCPResourceResult {
	r.t.Helper()
	if got, _ := r.content["mimeType"].(string); got != want {
		r.t.Fatalf("asakatest: resource mimeType = %q, want %q", got, want)
	}
	return r
}

// AssertContains fails the test if the resource text does not contain substr.
func (r *MCPResourceResult) AssertContains(substr string) *MCPResourceResult {
	r.t.Helper()
	if !strings.Contains(r.Text(), substr) {
		r.t.Fatalf("asakatest: expected resource text to contain %q, got %q", substr, r.Text())
	}
	return r
}

// MCPPromptResult wraps a prompts/get response.
type MCPPromptResult struct {
	t   *testing.T
	raw map[string]any
}

// Text returns the concatenated message text from the prompt result.
func (r *MCPPromptResult) Text() string {
	msgs, _ := r.raw["messages"].([]any)
	parts := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		m, _ := msg.(map[string]any)
		content, _ := m["content"].(map[string]any)
		if text, ok := content["text"].(string); ok && text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

// AssertContains fails the test if the prompt text does not contain substr.
func (r *MCPPromptResult) AssertContains(substr string) *MCPPromptResult {
	r.t.Helper()
	if !strings.Contains(r.Text(), substr) {
		r.t.Fatalf("asakatest: expected prompt text to contain %q, got %q", substr, r.Text())
	}
	return r
}

func extractMapSlice(t *testing.T, raw any, label string) []map[string]any {
	t.Helper()
	if raw == nil {
		return nil
	}
	slice, ok := raw.([]any)
	if !ok {
		t.Fatalf("asakatest: expected %s array, got %T", label, raw)
	}
	out := make([]map[string]any, 0, len(slice))
	for _, item := range slice {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("asakatest: expected object inside %s, got %T", label, item)
		}
		out = append(out, m)
	}
	return out
}

func lookupPath(root any, dotPath string) (any, bool) {
	cur := root
	for _, segment := range strings.Split(dotPath, ".") {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[segment]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(segment)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func jsonValueEqual(got, want any) bool {
	if gf, ok := toFloat64(got); ok {
		if wf, ok := toFloat64(want); ok {
			return gf == wf
		}
	}
	return reflect.DeepEqual(got, want) || fmt.Sprint(got) == fmt.Sprint(want) && reflect.TypeOf(got) == reflect.TypeOf(want)
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	default:
		return 0, false
	}
}

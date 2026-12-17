package asakatest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/webtest"
)

// LiveCheck validates only field without persisting the payload.
func LiveCheck(client *laraveltest.Client, method, path, field string, payload any) *webtest.Response {
	body, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	req, err := http.NewRequest(strings.ToUpper(method), path, bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return client.WithPrecognition().WithHeader("Precognition-Validate-Only", field).Do(req)
}

// AssertLiveValid checks the successful Precognition response.
func AssertLiveValid(t testing.TB, client *laraveltest.Client, method, path, field string, payload any) {
	t.Helper()
	res := LiveCheck(client, method, path, field, payload)
	if res.Status != 204 || res.Header.Get("Precognition-Success") != "true" {
		t.Fatalf("expected live validation success for %q: status %d, body %s", field, res.Status, res.Body)
	}
}

// AssertLiveInvalid checks that only the requested field failed validation.
func AssertLiveInvalid(t testing.TB, client *laraveltest.Client, method, path, field string, payload any) {
	t.Helper()
	res := LiveCheck(client, method, path, field, payload)
	var data struct {
		Errors map[string]json.RawMessage `json:"errors"`
	}
	err := json.Unmarshal([]byte(res.Body), &data)
	if res.Status != 422 || err != nil || len(data.Errors) != 1 || len(data.Errors[field]) == 0 {
		t.Fatalf("expected live validation error only on %q: status %d, body %s", field, res.Status, res.Body)
	}
}

// AssertIndexRows checks the number of records on the current index page.
func AssertIndexRows(t testing.TB, client *laraveltest.Client, path string, n int) {
	t.Helper()
	c := client.WithHeader("X-Inertia", "true")
	res := c.Get(path)
	if res.Status == http.StatusConflict && res.Header.Get("X-Inertia-Version") != "" {
		res = c.WithHeader("X-Inertia-Version", res.Header.Get("X-Inertia-Version")).Get(path)
	}
	res.AssertOK().AssertPropCount("records", n)
}

package asaka

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/web"
)

func jobIDs(t *testing.T, rec *httptest.ResponseRecorder) map[string]bool {
	t.Helper()
	var body struct {
		Jobs []JobSnapshot `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad jobs body %q: %v", rec.Body.String(), err)
	}
	ids := map[string]bool{}
	for _, j := range body.Jobs {
		ids[j.ID] = true
	}
	return ids
}

func TestJobsAreOwnerScoped(t *testing.T) {
	p, send := scopedPanel(t)

	// Build a request as alice, the way a handler would receive it.
	aliceReq := &web.Request{Request: httptest.NewRequest(http.MethodPost, "/start", nil)}
	aliceReq.Header.Set("X-User", "alice")

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	wait := func(ctx context.Context, _ func(done, total int, msg string)) error {
		select {
		case <-ctx.Done():
		case <-block:
		}
		return nil
	}

	owned := p.StartJob(aliceReq, "alice-job", wait)
	system := p.Jobs().Start(context.Background(), "system-job", wait)

	if !strings.HasPrefix(owned.ID, "job-") || len(owned.ID) != len("job-")+32 {
		t.Fatalf("job id %q should be job-<32 hex>", owned.ID)
	}

	alice := jobIDs(t, send(http.MethodGet, "/admin/jobs", "alice", ""))
	if !alice[owned.ID] || !alice[system.ID] {
		t.Fatalf("alice should see her job and the system job, got %v", alice)
	}
	bob := jobIDs(t, send(http.MethodGet, "/admin/jobs", "bob", ""))
	if bob[owned.ID] || !bob[system.ID] {
		t.Fatalf("bob should see only the system job, got %v", bob)
	}

	if rec := send(http.MethodGet, "/admin/jobs/"+owned.ID+"/stream", "bob", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("bob stream = %d, want 404", rec.Code)
	}
	if rec := send(http.MethodPost, "/admin/jobs/"+owned.ID+"/cancel", "bob", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("bob cancel = %d, want 404", rec.Code)
	}
	if snap, _ := p.Jobs().Get(owned.ID); snap.Status != JobStatusRunning {
		t.Fatalf("bob must not have cancelled alice's job, status %s", snap.Status)
	}

	if rec := send(http.MethodPost, "/admin/jobs/"+owned.ID+"/cancel", "alice", ""); rec.Code != http.StatusOK {
		t.Fatalf("alice cancel = %d, want 200", rec.Code)
	}
	if rec := send(http.MethodPost, "/admin/jobs/"+system.ID+"/cancel", "bob", ""); rec.Code != http.StatusOK {
		t.Fatalf("bob cancelling a system job = %d, want 200", rec.Code)
	}
}

func TestJobsAreTenantScoped(t *testing.T) {
	p, send := scopedPanel(t)

	req := &web.Request{Request: httptest.NewRequest(http.MethodPost, "/start", nil)}
	req.Header.Set("X-User", "alice")
	req.Header.Set("X-Tenant", "t1")

	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	job := p.StartJob(req, "tenant-job", func(ctx context.Context, _ func(done, total int, msg string)) error {
		<-block
		return nil
	})

	if !jobIDs(t, send(http.MethodGet, "/admin/jobs", "alice", "t1"))[job.ID] {
		t.Fatal("alice in t1 should see the job")
	}
	if jobIDs(t, send(http.MethodGet, "/admin/jobs", "alice", "t2"))[job.ID] {
		t.Fatal("alice in t2 must not see the t1 job")
	}
}

func TestStartJobSurvivesRequestCancellation(t *testing.T) {
	p, _ := scopedPanel(t)

	ctx, cancel := context.WithCancel(context.Background())
	req := &web.Request{Request: httptest.NewRequest(http.MethodPost, "/start", nil).WithContext(ctx)}

	done := make(chan error, 1)
	job := p.StartJob(req, "outlives-request", func(ctx context.Context, _ func(done, total int, msg string)) error {
		cancel()
		select {
		case <-ctx.Done():
			done <- ctx.Err()
		default:
			done <- nil
		}
		return nil
	})
	if err := <-done; err != nil {
		t.Fatalf("job context was cancelled with the request: %v", err)
	}
	_ = job
}

func TestNotificationDeleteQueryIgnoresBroadcasts(t *testing.T) {
	p := New("Test", "/test").WithAuth(AuthConfig{})
	query, args := p.notificationDeleteQuery(7, "alice")
	if !strings.Contains(query, `"recipient_id" <> ''`) {
		t.Fatalf("delete query must not match broadcast rows: %s", query)
	}
	if len(args) != 2 || args[0] != int64(7) || args[1] != "alice" {
		t.Fatalf("unexpected args %#v", args)
	}
}

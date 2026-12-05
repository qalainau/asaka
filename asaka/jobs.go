package asaka

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"time"

	"go.laravel.com/web"
)

// JobStatus represents the lifecycle state of an in-process Go background job.
type JobStatus string

const (
	JobStatusRunning   JobStatus = "running"
	JobStatusCompleted JobStatus = "completed"
	JobStatusFailed    JobStatus = "failed"
	JobStatusCancelled JobStatus = "cancelled"
)

// JobSnapshot is an immutable JSON-serializable view of a job's progress.
type JobSnapshot struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Status     JobStatus `json:"status"`
	Done       int       `json:"done"`
	Total      int       `json:"total"`
	Message    string    `json:"message,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

type jobEntry struct {
	// owner, tenant and hasTenant are set once at creation and never change.
	// A job with no owner and no tenant is a system job.
	owner     string
	tenant    string
	hasTenant bool

	mu     sync.RWMutex
	snap   JobSnapshot
	cancel context.CancelFunc
	subs   map[chan JobSnapshot]struct{}
	closed bool
}

// JobRunner manages zero-dependency in-process goroutine jobs with context.Context cancellation
// and live SSE progress streaming (no Redis or external worker daemon required).
type JobRunner struct {
	mu      sync.RWMutex
	jobs    map[string]*jobEntry
	maxKeep int
}

// NewJobRunner creates a new in-process JobRunner.
func NewJobRunner() *JobRunner {
	return &JobRunner{
		jobs:    make(map[string]*jobEntry),
		maxKeep: 100,
	}
}

// Jobs returns the panel's in-process JobRunner (lazily initialized).
func (p *Panel) Jobs() *JobRunner {
	if p.jobs == nil {
		p.jobs = NewJobRunner()
	}
	return p.jobs
}

// Start launches fn in a goroutine with a cancellable context and progress reporter.
// The job is a system job: it has no owner, so every panel user can see, stream
// and cancel it. Use Panel.StartJob for jobs that belong to one user.
func (jr *JobRunner) Start(
	parent context.Context,
	name string,
	fn func(ctx context.Context, report func(done, total int, msg string)) error,
) JobSnapshot {
	return jr.start(parent, name, "", "", false, fn)
}

// StartJob launches fn like JobRunner.Start but records the requesting user and
// tenant as the job's owner. Only that user (in that tenant) can see, stream and
// cancel it; system jobs started with Jobs().Start stay visible to everyone.
// The job outlives the request: r supplies context values only, not cancellation.
func (p *Panel) StartJob(
	r *web.Request,
	name string,
	fn func(ctx context.Context, report func(done, total int, msg string)) error,
) JobSnapshot {
	parent := context.Background()
	var (
		owner, tenant string
		hasTenant     bool
	)
	if r != nil {
		parent = context.WithoutCancel(r)
		owner = p.requestOwner(r)
		_, val, ok := p.tenantScope(r, nil)
		if ok {
			hasTenant = true
			tenant = fmt.Sprintf("%v", val)
		}
	}
	return p.Jobs().start(parent, name, owner, tenant, hasTenant, fn)
}

func (jr *JobRunner) start(
	parent context.Context,
	name, owner, tenant string,
	hasTenant bool,
	fn func(ctx context.Context, report func(done, total int, msg string)) error,
) JobSnapshot {
	if parent == nil {
		parent = context.Background()
	}
	id := "job-" + randomHex(16)
	ctx, cancel := context.WithCancel(parent)

	entry := &jobEntry{
		owner:     owner,
		tenant:    tenant,
		hasTenant: hasTenant,
		snap: JobSnapshot{
			ID:        id,
			Name:      name,
			Status:    JobStatusRunning,
			StartedAt: time.Now(),
		},
		cancel: cancel,
		subs:   make(map[chan JobSnapshot]struct{}),
	}

	jr.mu.Lock()
	jr.jobs[id] = entry
	jr.pruneLocked()
	jr.mu.Unlock()

	report := func(done, total int, msg string) {
		entry.mu.Lock()
		entry.snap.Done = done
		entry.snap.Total = total
		if msg != "" {
			entry.snap.Message = msg
		}
		snap := entry.snap
		entry.broadcastLocked(snap)
		entry.mu.Unlock()
	}

	initial := entry.snap
	go func() {
		defer cancel()
		err := fn(ctx, report)

		entry.mu.Lock()
		entry.snap.FinishedAt = time.Now()
		switch {
		case ctx.Err() != nil:
			entry.snap.Status = JobStatusCancelled
			if entry.snap.Message == "" {
				entry.snap.Message = "Cancelled via context.Context"
			}
		case err != nil:
			entry.snap.Status = JobStatusFailed
			entry.snap.Error = err.Error()
		default:
			entry.snap.Status = JobStatusCompleted
			if entry.snap.Total > 0 && entry.snap.Done < entry.snap.Total {
				entry.snap.Done = entry.snap.Total
			}
		}
		snap := entry.snap
		entry.broadcastLocked(snap)
		entry.closeSubsLocked()
		entry.mu.Unlock()
	}()

	return initial
}

// Cancel immediately cancels a running job's context.Context.
func (jr *JobRunner) Cancel(id string) bool {
	jr.mu.RLock()
	entry, ok := jr.jobs[id]
	jr.mu.RUnlock()
	if !ok {
		return false
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.snap.Status != JobStatusRunning {
		return false
	}
	if entry.cancel != nil {
		entry.cancel()
	}
	return true
}

// Get returns a snapshot of a single job by ID.
func (jr *JobRunner) Get(id string) (JobSnapshot, bool) {
	jr.mu.RLock()
	entry, ok := jr.jobs[id]
	jr.mu.RUnlock()
	if !ok {
		return JobSnapshot{}, false
	}
	entry.mu.RLock()
	defer entry.mu.RUnlock()
	return entry.snap, true
}

// List returns recent jobs sorted newest-first.
func (jr *JobRunner) List() []JobSnapshot {
	jr.mu.RLock()
	entries := make([]*jobEntry, 0, len(jr.jobs))
	for _, e := range jr.jobs {
		entries = append(entries, e)
	}
	jr.mu.RUnlock()

	out := make([]JobSnapshot, 0, len(entries))
	for _, e := range entries {
		e.mu.RLock()
		out = append(out, e.snap)
		e.mu.RUnlock()
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	return out
}

// Stats returns counts of running, completed, failed, and cancelled jobs.
func (jr *JobRunner) Stats() (running, completed, failed, cancelled int) {
	for _, j := range jr.List() {
		switch j.Status {
		case JobStatusRunning:
			running++
		case JobStatusCompleted:
			completed++
		case JobStatusFailed:
			failed++
		case JobStatusCancelled:
			cancelled++
		}
	}
	return
}

// visibleTo reports whether a viewer may see and cancel the job: system jobs are
// visible to everyone, owned jobs only to the same owner within the same tenant.
func (e *jobEntry) visibleTo(owner, tenant string, hasTenant bool) bool {
	if e.owner == "" && !e.hasTenant {
		return true
	}
	return e.owner == owner && e.hasTenant == hasTenant && e.tenant == tenant
}

func (jr *JobRunner) visibleEntry(id, owner, tenant string, hasTenant bool) (*jobEntry, bool) {
	jr.mu.RLock()
	entry, ok := jr.jobs[id]
	jr.mu.RUnlock()
	if !ok || !entry.visibleTo(owner, tenant, hasTenant) {
		return nil, false
	}
	return entry, true
}

func (jr *JobRunner) listVisible(owner, tenant string, hasTenant bool) []JobSnapshot {
	jr.mu.RLock()
	entries := make([]*jobEntry, 0, len(jr.jobs))
	for _, e := range jr.jobs {
		if e.visibleTo(owner, tenant, hasTenant) {
			entries = append(entries, e)
		}
	}
	jr.mu.RUnlock()

	out := make([]JobSnapshot, 0, len(entries))
	for _, e := range entries {
		e.mu.RLock()
		out = append(out, e.snap)
		e.mu.RUnlock()
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	return out
}

// jobViewer returns the identity used to filter jobs for this request.
func (p *Panel) jobViewer(r *web.Request) (owner, tenant string, hasTenant bool) {
	owner = p.requestOwner(r)
	if _, val, ok := p.tenantScope(r, nil); ok {
		hasTenant = true
		tenant = fmt.Sprintf("%v", val)
	}
	return
}

func (jr *JobRunner) subscribe(id string) (JobSnapshot, <-chan JobSnapshot, func(), bool) {
	jr.mu.RLock()
	entry, ok := jr.jobs[id]
	jr.mu.RUnlock()
	if !ok {
		return JobSnapshot{}, nil, nil, false
	}

	ch := make(chan JobSnapshot, 16)
	entry.mu.Lock()
	initial := entry.snap
	if entry.closed {
		close(ch)
	} else {
		entry.subs[ch] = struct{}{}
	}
	entry.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			entry.mu.Lock()
			if !entry.closed {
				if _, exists := entry.subs[ch]; exists {
					delete(entry.subs, ch)
					close(ch)
				}
			}
			entry.mu.Unlock()
		})
	}
	return initial, ch, unsub, true
}

func (e *jobEntry) broadcastLocked(snap JobSnapshot) {
	for ch := range e.subs {
		select {
		case ch <- snap:
		default:
		}
	}
}

func (e *jobEntry) closeSubsLocked() {
	if e.closed {
		return
	}
	e.closed = true
	for ch := range e.subs {
		close(ch)
		delete(e.subs, ch)
	}
}

func (jr *JobRunner) pruneLocked() {
	if len(jr.jobs) <= jr.maxKeep {
		return
	}
	var finished []struct {
		id string
		at time.Time
	}
	for id, e := range jr.jobs {
		e.mu.RLock()
		if e.snap.Status != JobStatusRunning {
			finished = append(finished, struct {
				id string
				at time.Time
			}{id: id, at: e.snap.StartedAt})
		}
		e.mu.RUnlock()
	}
	sort.Slice(finished, func(i, j int) bool { return finished[i].at.Before(finished[j].at) })
	for _, f := range finished {
		if len(jr.jobs) <= jr.maxKeep {
			break
		}
		delete(jr.jobs, f.id)
	}
}

// JobsWidget returns a zero-Redis widget showing live in-process goroutine job counts.
func (p *Panel) JobsWidget() Widget {
	return StatsWidget("go-jobs-monitor", "In-Process Go Jobs", func(_ context.Context, _ map[string]string) ([]WidgetStat, error) {
		running, completed, failed, cancelled := p.Jobs().Stats()
		failTone := "emerald"
		if failed > 0 {
			failTone = "rose"
		}
		return []WidgetStat{
			{Label: "Running", Value: fmt.Sprintf("%d", running), Description: "Active goroutine tasks", Tone: "sky"},
			{Label: "Completed", Value: fmt.Sprintf("%d", completed), Description: "Zero Redis / Horizon overhead", Tone: "emerald"},
			{Label: "Failed", Value: fmt.Sprintf("%d", failed), Description: fmt.Sprintf("Cancelled: %d", cancelled), Tone: failTone},
		}, nil
	}).WithDescription("Live in-process goroutine job queue with context.Context cancellation")
}

func (p *Panel) handleJobsIndex(r *web.Request) *web.Response {
	owner, tenant, hasTenant := p.jobViewer(r)
	return web.JSON(map[string]any{"jobs": p.Jobs().listVisible(owner, tenant, hasTenant)})
}

func (p *Panel) handleJobCancel(r *web.Request) *web.Response {
	id := r.PathValue("id")
	owner, tenant, hasTenant := p.jobViewer(r)
	if _, ok := p.Jobs().visibleEntry(id, owner, tenant, hasTenant); !ok || !p.Jobs().Cancel(id) {
		return web.JSON(map[string]any{"ok": false, "error": "job not running or not found"}).WithStatus(http.StatusNotFound)
	}
	return web.JSON(map[string]any{"ok": true, "id": id})
}

func (p *Panel) handleJobStream(r *web.Request) *web.Response {
	id := r.PathValue("id")
	owner, tenant, hasTenant := p.jobViewer(r)
	if _, visible := p.Jobs().visibleEntry(id, owner, tenant, hasTenant); !visible {
		return web.Abort(http.StatusNotFound)
	}
	initial, ch, unsub, ok := p.Jobs().subscribe(id)
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	return web.Stream(func(w io.Writer) error {
		defer unsub()
		writeEvent := func(s JobSnapshot) error {
			b, err := json.Marshal(s)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(w, "event: progress\ndata: %s\n\n", b)
			return err
		}

		if err := writeEvent(initial); err != nil {
			return err
		}
		if initial.Status != JobStatusRunning {
			return nil
		}

		ctx := r.Context()
		for {
			select {
			case <-ctx.Done():
				return nil
			case snap, open := <-ch:
				if !open {
					return nil
				}
				if err := writeEvent(snap); err != nil {
					return err
				}
				if snap.Status != JobStatusRunning {
					return nil
				}
			}
		}
	}).
		WithHeader("Content-Type", "text/event-stream").
		WithHeader("Cache-Control", "no-cache").
		WithHeader("X-Accel-Buffering", "no")
}

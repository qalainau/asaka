package asaka

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func TestDBPoolWidgetAndObservability(t *testing.T) {
	p := New("Test Admin", "/admin").
		WithServerTiming(true).
		WithBackupEnabled(true).
		WithDBStats(func() sql.DBStats {
			return sql.DBStats{
				MaxOpenConnections: 25,
				OpenConnections:    6,
				InUse:              2,
				Idle:               4,
				WaitCount:          1,
				WaitDuration:       3 * time.Millisecond,
			}
		})

	w := p.DBPoolWidget()
	if w.ID != "go-db-pool" {
		t.Fatalf("expected go-db-pool widget id, got %q", w.ID)
	}
	payloads := resolveWidgets(context.Background(), []Widget{w}, nil)
	if len(payloads) != 1 || len(payloads[0].Stats) != 3 || payloads[0].Stats[0].Value != "6 / 25" {
		t.Fatalf("unexpected pool stats: %+v", payloads)
	}
}

func TestJobRunnerCancelAndStats(t *testing.T) {
	jr := NewJobRunner()

	// 1. Completed job
	doneSnap := jr.Start(context.Background(), "fast-export", func(ctx context.Context, report func(done, total int, msg string)) error {
		report(50, 100, "halfway")
		report(100, 100, "done")
		return nil
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s, ok := jr.Get(doneSnap.ID)
		if ok && s.Status == JobStatusCompleted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s, _ := jr.Get(doneSnap.ID)
	if s.Status != JobStatusCompleted || s.Done != 100 {
		t.Fatalf("expected completed job with done=100, got %+v", s)
	}

	// 2. Cancellable job via context.Context
	startedCh := make(chan struct{})
	cancelSnap := jr.Start(context.Background(), "long-import", func(ctx context.Context, report func(done, total int, msg string)) error {
		close(startedCh)
		<-ctx.Done()
		return ctx.Err()
	})
	<-startedCh
	if !jr.Cancel(cancelSnap.ID) {
		t.Fatalf("expected Cancel to return true")
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cs, ok := jr.Get(cancelSnap.ID)
		if ok && cs.Status == JobStatusCancelled {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cs, _ := jr.Get(cancelSnap.ID)
	if cs.Status != JobStatusCancelled {
		t.Fatalf("expected cancelled job, got %+v", cs)
	}

	running, completed, failed, cancelled := jr.Stats()
	if running != 0 || completed != 1 || failed != 0 || cancelled != 1 {
		t.Fatalf("unexpected stats: running=%d completed=%d failed=%d cancelled=%d", running, completed, failed, cancelled)
	}
}

func TestFormatSQLLiteral(t *testing.T) {
	if got := formatSQLLiteral(DialectPostgres, nil, false); got != "NULL" {
		t.Fatalf("expected NULL, got %s", got)
	}
	if got := formatSQLLiteral(DialectPostgres, "O'Reilly", false); got != "'O''Reilly'" {
		t.Fatalf("expected escaped single quote, got %s", got)
	}
	if got := formatSQLLiteral(DialectPostgres, 42, false); got != "42" {
		t.Fatalf("expected 42, got %s", got)
	}
	if got := formatSQLLiteral(DialectPostgres, true, false); got != "TRUE" {
		t.Fatalf("expected TRUE, got %s", got)
	}
	if !strings.HasPrefix(formatSQLLiteral(DialectPostgres, time.Unix(0, 0).UTC(), false), "'1970-01-01") {
		t.Fatalf("unexpected time literal: %s", formatSQLLiteral(DialectPostgres, time.Unix(0, 0).UTC(), false))
	}
}

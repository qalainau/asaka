package asaka

import (
	"strings"
	"testing"
)

type doctorNote struct {
	ID   int64
	Body string
}

func TestModelNotes(t *testing.T) {
	p := New("Admin", "/admin")
	p.Register(
		&Resource{Slug: "bound", Model: Model[doctorNote]()},
		&Resource{Slug: "plain", Table: "plain_rows"},
	)

	notes := modelNotes(p, true, false)
	if len(notes) != 2 {
		t.Fatalf("expected 2 notes, got %v", notes)
	}
	if !strings.Contains(notes[0], "plain") || !strings.Contains(notes[0], "does not run the app's model hooks and events") {
		t.Fatalf("unexpected first note: %q", notes[0])
	}
	if !strings.Contains(notes[1], "activity_logs") || !strings.Contains(notes[1], "changes") {
		t.Fatalf("unexpected second note: %q", notes[1])
	}

	if got := modelNotes(p, true, true); len(got) != 1 {
		t.Fatalf("with a changes column expected only the unbound resource, got %v", got)
	}
	if got := modelNotes(p, false, false); len(got) != 1 {
		t.Fatalf("without an activity_logs table expected only the unbound resource, got %v", got)
	}

	unboundOnly := New("Admin", "/admin")
	unboundOnly.Register(&Resource{Slug: "plain", Table: "plain_rows"})
	if got := modelNotes(unboundOnly, true, false); len(got) != 1 {
		t.Fatalf("no model resource: the changes note must not appear, got %v", got)
	}
}

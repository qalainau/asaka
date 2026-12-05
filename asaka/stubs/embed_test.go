package stubs_test

import (
	"io/fs"
	"testing"

	"github.com/qalainau/asaka/asaka/stubs"
)

func TestEmbeddedStubsPresent(t *testing.T) {
	if len(stubs.Paths) != 23 {
		t.Fatalf("expected 23 stub paths, got %d", len(stubs.Paths))
	}
	for _, p := range stubs.Paths {
		data, err := fs.ReadFile(stubs.Files, p)
		if err != nil {
			t.Errorf("failed to read embedded stub %s: %v", p, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("embedded stub %s is empty", p)
		}
	}
}

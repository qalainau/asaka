package stubs_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka/stubs"
)

func TestEmbeddedStubsPresent(t *testing.T) {
	if len(stubs.Paths) != 20 {
		t.Fatalf("expected 20 stub paths, got %d", len(stubs.Paths))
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

func TestEmbeddedStubsMatchResourcesJS(t *testing.T) {
	for _, p := range stubs.Paths {
		stubBytes, err := fs.ReadFile(stubs.Files, p)
		if err != nil {
			t.Errorf("failed to read embedded stub %s: %v", p, err)
			continue
		}

		srcPath := filepath.Join("..", "..", "resources", "js", filepath.FromSlash(p))
		srcBytes, err := os.ReadFile(srcPath)
		if err != nil {
			t.Errorf("failed to read source file %s for stub %s: %v", srcPath, p, err)
			continue
		}

		if bytes.Equal(stubBytes, srcBytes) {
			continue
		}

		stubLines := strings.Split(string(stubBytes), "\n")
		srcLines := strings.Split(string(srcBytes), "\n")
		diffLine := 1
		maxLines := len(stubLines)
		if len(srcLines) > maxLines {
			maxLines = len(srcLines)
		}
		var stubLine, srcLine string
		for i := 0; i < maxLines; i++ {
			var a, b string
			if i < len(stubLines) {
				a = stubLines[i]
			}
			if i < len(srcLines) {
				b = srcLines[i]
			}
			if a != b {
				diffLine = i + 1
				stubLine = a
				srcLine = b
				break
			}
		}

		t.Errorf(
			"embedded stub %s has drifted from %s (stub: %d bytes, source: %d bytes)\nfirst difference at line %d:\n  stub:   %q\n  source: %q",
			p, srcPath, len(stubBytes), len(srcBytes), diffLine, stubLine, srcLine,
		)
	}
}

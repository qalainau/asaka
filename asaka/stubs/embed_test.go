package stubs_test

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka/stubs"
)

func TestEmbeddedStubsPresent(t *testing.T) {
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

// Every .ts/.tsx file next to this test must be installed by `asaka install`.
func TestEveryStubFileIsInstalled(t *testing.T) {
	var onDisk []string
	err := fs.WalkDir(os.DirFS("."), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".tsx")) {
			onDisk = append(onDisk, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(onDisk)
	if !slices.Equal(onDisk, stubs.Paths) {
		t.Fatalf("stub files on disk differ from stubs.Paths:\n disk:  %v\n paths: %v", onDisk, stubs.Paths)
	}
	for _, want := range []string{"components/SecurityNotice.tsx", "pages/Admin/SecurityUpdates.tsx", "pages/Admin/Auth/TwoFactorChallenge.tsx", "pages/Admin/Auth/TwoFactorSettings.tsx"} {
		if !slices.Contains(stubs.Paths, want) {
			t.Errorf("stubs.Paths is missing %s", want)
		}
	}
}

var localImport = regexp.MustCompile(`from '((?:@/|\./|\.\./)[^']+)'`)

// Every @/ or relative import in a stub must resolve to another installed stub.
func TestStubImportsResolve(t *testing.T) {
	for _, p := range stubs.Paths {
		data, err := fs.ReadFile(stubs.Files, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range localImport.FindAllStringSubmatch(string(data), -1) {
			target := m[1]
			if strings.HasPrefix(target, "@/") {
				target = strings.TrimPrefix(target, "@/")
			} else {
				target = path.Join(path.Dir(p), target)
			}
			if !slices.Contains(stubs.Paths, target+".tsx") && !slices.Contains(stubs.Paths, target+".ts") {
				t.Errorf("%s imports %q, which asaka install does not write", p, m[1])
			}
		}
	}
}

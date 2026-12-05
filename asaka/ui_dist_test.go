package asaka

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// uiInputsHash is the hash that asaka/ui/scripts/inputs-hash.mjs computes: the
// stubs the bundle is built from, its sources and config, and the lock file,
// each as path, NUL, content (CRLF as LF), NUL, in the order of the paths, dotfiles left out. dir is the
// directory of this package.
func uiInputsHash(dir string) (string, error) {
	root, err := filepath.Abs(filepath.Join(dir, ".."))
	if err != nil {
		return "", err
	}
	var paths []string
	for _, input := range []string{"asaka/stubs/pages", "asaka/stubs/components", "asaka/stubs/lib", "asaka/ui/src", "asaka/ui/vite.config.ts", "asaka/ui/package-lock.json"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(input)), func(path string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(d.Name(), ".") && path != filepath.Join(root, filepath.FromSlash(input)) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if err == nil && !d.IsDir() {
				rel, relErr := filepath.Rel(root, path)
				paths = append(paths, filepath.ToSlash(rel))
				err = relErr
			}
			return err
		})
		if err != nil {
			return "", err
		}
	}
	slices.Sort(paths)
	hash := sha256.New()
	for _, rel := range paths {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		hash.Write([]byte(rel + "\x00"))
		hash.Write(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// The bundle that Asaka serves is built from asaka/stubs, so a change to a
// stub without `npm run build:asaka-ui` leaves the bundle behind.
func TestUIBundleMatchesTheStubs(t *testing.T) {
	want, err := uiInputsHash(".")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := uiDist.ReadFile("ui/dist/asaka-ui.json")
	if err != nil {
		t.Fatalf("read the build record: %v: run `npm run build:asaka-ui`", err)
	}
	var record struct {
		Inputs string `json:"inputs"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if record.Inputs != want {
		t.Fatalf("asaka/ui/dist was built from inputs %s, but asaka/stubs and asaka/ui/src hash to %s: run `npm run build:asaka-ui` and commit asaka/ui/dist", record.Inputs, want)
	}
	for _, name := range []string{"ui/dist/asaka.js", "ui/dist/asaka.css"} {
		if data, err := uiDist.ReadFile(name); err != nil || len(data) == 0 {
			t.Errorf("%s: %d bytes, %v", name, len(data), err)
		}
	}
}

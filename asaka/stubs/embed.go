package stubs

import (
	"embed"
	"io/fs"
	"sort"
	"strings"
)

// Files holds the embedded Asaka Core React/TypeScript frontend stubs
// matching the target Laravel Go project's resources/js/ directory layout.
//
// Whole folders are embedded so a new page or component cannot be left out of
// `asaka install` (v0.58 and v0.59 shipped AdminLayout.tsx importing files
// that a hand-written list did not include).
//
//go:embed pages components lib
var Files embed.FS

// Paths lists every embedded stub relative to resources/js/, sorted.
var Paths = func() []string {
	var paths []string
	err := fs.WalkDir(Files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".tsx")) {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	sort.Strings(paths)
	return paths
}()

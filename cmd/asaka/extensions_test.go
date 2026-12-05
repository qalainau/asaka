package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The plugin that `install --extensions` writes must leave no second React in
// the extension's bundle, however deep the file that imports it.
func TestViteAsakaPluginLeavesNoSecondReact(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	ui, _ := filepath.Abs(filepath.Join("..", "..", "asaka", "ui"))
	vite := filepath.Join(ui, "node_modules", "vite", "bin", "vite.js")
	if _, err := os.Stat(vite); err != nil {
		t.Skip("asaka/ui has no node_modules (cd asaka/ui && npm ci)")
	}
	// Inside asaka/ui, so that react and vite resolve from its node_modules.
	dir, err := os.MkdirTemp(ui, ".plugin-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	write := func(name, content string) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("vite.asaka.ts", viteAsakaTS)
	write("resources/js/asaka-extensions.ts", `
import { usePage } from '@inertiajs/react';
import Rating from './fields/Rating';
console.log(usePage, Rating);
import('./late');
`)
	write("resources/js/fields/Rating.ts", `
import { useState } from 'react';
import { createPortal } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { jsx } from 'react/jsx-runtime';
import { Link } from '@inertiajs/react';
import { thing } from './deep/Thing';
export default function Rating() { const [n] = useState(thing); return [jsx('b', {}), createPortal, createRoot, Link, n]; }
`)
	write("resources/js/fields/deep/Thing.ts", `import { useMemo } from 'react'; export const thing = useMemo;`)
	write("resources/js/late.ts", `import { useEffect } from 'react'; export const late = useEffect;`)
	write("vite.config.ts", `
import { defineConfig } from 'vite';
import asaka from './vite.asaka';
export default defineConfig({
    root: import.meta.dirname,
    publicDir: false,
    plugins: [asaka()],
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { outDir: 'out', rolldownOptions: { input: 'resources/js/asaka-extensions.ts' } },
});
`)
	cmd := exec.Command(node, vite, "build", "--config", filepath.Join(dir, "vite.config.ts"))
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("vite build: %v\n%s", err, out)
	}

	var all strings.Builder
	err = filepath.WalkDir(filepath.Join(dir, "out"), func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".js") {
			b, _ := os.ReadFile(path)
			all.Write(b)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	js := all.String()
	for _, marker := range []string{"react.transitional.element", "x-inertia", "react-dom.production", "scheduler"} {
		if strings.Contains(strings.ToLower(js), strings.ToLower(marker)) {
			t.Errorf("the extension bundle holds its own copy of a library (%q)", marker)
		}
	}
	for _, want := range []string{"window.Asaka.React", "window.Asaka.ReactDOM", "window.Asaka.ReactDOMClient", "window.Asaka.JsxRuntime", "window.Asaka.Inertia"} {
		if !strings.Contains(js, want) {
			t.Errorf("the extension bundle does not read %s", want)
		}
	}
}

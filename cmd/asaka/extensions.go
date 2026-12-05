package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// extensionFiles are what `asaka install --extensions` writes for an
// application that serves Asaka's bundled UI (Panel.WithBundledUI).
var extensionFiles = []struct{ path, content string }{
	{"vite.asaka.ts", viteAsakaTS},
	{filepath.Join("resources", "js", "asaka-extensions.ts"), asakaExtensionsTS},
}

// installExtensions writes the Vite adapter and the extension entry stub.
func installExtensions(force bool) error {
	fmt.Println("Installing Asaka extension files ...")
	for _, f := range extensionFiles {
		_, err := os.Stat(f.path)
		exists := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", f.path, err)
		}
		if exists && !force {
			fmt.Printf("  skip   %s (already exists; pass --force to overwrite)\n", f.path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(f.path), err)
		}
		if err := os.WriteFile(f.path, []byte(f.content), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", f.path, err)
		}
		if exists {
			fmt.Printf("  update %s\n", f.path)
		} else {
			fmt.Printf("  create %s\n", f.path)
		}
	}
	fmt.Print(`
Next steps:
  1. Add the adapter and the entry to vite.config.ts:
       import asaka from './vite.asaka';
       // plugins: [asaka(), ...]
       // laravel({ input: ['resources/css/app.css', 'resources/js/app.tsx', 'resources/js/asaka-extensions.ts'] })
  2. Serve Asaka's own UI, with your extension entry, in bootstrap/app.go:
       asaka.Package(admin.NewPanel().WithBundledUI(asaka.UIExtensions("resources/js/asaka-extensions.ts")))
  3. Build your assets:
       npm run build
`)
	return nil
}

// viteAsakaTS points react, react-dom and @inertiajs/react, in the extension
// entry and in every module it imports (also through a lazy import or a package
// in node_modules), at the copies that Asaka's bundle exposes on window.Asaka,
// so that the page runs one React.
const viteAsakaTS = `import { createRequire } from 'node:module';
import type { Plugin } from 'vite';

const require = createRequire(import.meta.url);

// The extension entry (resources/js/asaka-extensions.ts) shares React with
// Asaka's bundle, which serves the panel at /vendor/asaka/. Two copies of React
// in one page break hooks, so these modules resolve to window.Asaka for the
// entry and for everything that the entry imports.
const globals: Record<string, string> = {
    react: 'React',
    'react-dom': 'ReactDOM',
    'react-dom/client': 'ReactDOMClient',
    'react/jsx-runtime': 'JsxRuntime',
    'react/jsx-dev-runtime': 'JsxRuntime',
    '@inertiajs/react': 'Inertia',
};

const prefix = '\0asaka:';

export default function asaka(entry = /asaka-extensions/): Plugin {
    // The modules that the entry reaches, by their resolved id.
    const graph = new Set<string>();

    return {
        name: 'asaka-react-from-window',
        enforce: 'pre',
        async resolveId(id, importer, options) {
            if (id.startsWith(prefix) || !importer || !(entry.test(importer) || graph.has(importer))) {
                return;
            }
            if (globals[id]) {
                return prefix + id;
            }
            const resolved = await this.resolve(id, importer, { ...options, skipSelf: true });
            if (resolved && !resolved.external) {
                graph.add(resolved.id);
            }
            return resolved;
        },
        async load(id) {
            if (!id.startsWith(prefix)) {
                return;
            }
            const name = id.slice(prefix.length);
            const source = name === 'react/jsx-dev-runtime' ? 'react/jsx-runtime' : name;
            let exports: Record<string, unknown>;
            try {
                exports = require(source);
            } catch {
                exports = await import(source);
            }
            const names = Object.keys(exports).filter((key) => /^[A-Za-z_$][\w$]*$/.test(key) && key !== 'default');
            const dev =
                name === 'react/jsx-dev-runtime'
                    ? 'export const jsxDEV = (type, props, key, isStatic) => (isStatic ? M.jsxs(type, props, key) : M.jsx(type, props, key));\n'
                    : '';
            return (
                'const M = window.Asaka.' + globals[name] + ';\nexport default M;\n' + dev +
                names.map((key) => 'export const ' + key + ' = M.' + key + ';').join('\n')
            );
        },
    };
}
`

// asakaExtensionsTS is the entry of the application's own fields, widgets and
// pages for Asaka's bundled UI.
const asakaExtensionsTS = `// Entry of your own Asaka fields, widgets and pages. Asaka's bundle (served at
// /vendor/asaka/) loads first and exposes window.Asaka; this file runs after it
// and before the first render. List it in vite.config.ts and in
// WithBundledUI(asaka.UIExtensions("resources/js/asaka-extensions.ts")).
import { createElement } from 'react';

type AsakaGlobal = {
    registerAsakaField: (name: string, component: (props: { value: unknown; onChange: (value: unknown) => void }) => unknown) => void;
    registerAsakaWidget: (type: string, component: (props: { widget: { id: string } }) => unknown) => void;
    registerAsakaPage: (name: string, component: (props: Record<string, unknown>) => unknown) => void;
    ready: (task?: Promise<unknown> | (() => unknown)) => Promise<void>;
};
const Asaka = (window as unknown as { Asaka: AsakaGlobal }).Asaka;

// A field that a Resource uses with asaka.CustomField("title", "Title", "shout"):
Asaka.registerAsakaField('shout', ({ value }) => createElement('strong', null, String(value ?? '').toUpperCase()));

// A page that a Go handler renders with inertia.Render("Admin/Hello"):
// Asaka.registerAsakaPage('Admin/Hello', (props) => createElement('div', null, 'Hello'));

// Register after an await? Hold the first render until you are done:
// Asaka.ready(import('./late-registrations'));
`

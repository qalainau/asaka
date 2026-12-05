// The hash of everything the UI bundle is built from. The build writes it to
// dist/asaka-ui.json and a Go test computes it again, so a stub that changes
// without a rebuild fails the tests. Line endings are normalized to LF and
// dotfiles are skipped, so a checkout on Windows or an editor's file does not change it.
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import path from 'node:path';

const root = path.resolve(import.meta.dirname, '../../..');
const inputs = ['asaka/stubs/pages', 'asaka/stubs/components', 'asaka/stubs/lib', 'asaka/ui/src', 'asaka/ui/vite.config.ts', 'asaka/ui/package-lock.json'];

function files(rel) {
    const abs = path.join(root, rel);
    if (!statSync(abs).isDirectory()) {
        return [rel];
    }
    return readdirSync(abs, { withFileTypes: true })
        .filter((entry) => !entry.name.startsWith('.'))
        .flatMap((entry) => files(`${rel}/${entry.name}`));
}

export function inputsHash() {
    const hash = createHash('sha256');
    for (const rel of inputs.flatMap(files).sort()) {
        const text = readFileSync(path.join(root, rel)).toString('latin1').replaceAll('\r\n', '\n');
        hash.update(`${rel}\0`).update(Buffer.from(text, 'latin1')).update('\0');
    }
    return hash.digest('hex');
}

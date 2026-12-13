import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

const PAGES_DIR = path.resolve(import.meta.dirname, '../../stubs/pages/Admin');
const SNAKE_RE = /^[a-z0-9]+(_[a-z0-9]+)*$/;

// AccountForm.tsx is an internal shared React component (not an Inertia page route).
const SKIP_FILES = new Set(['Auth/AccountForm.tsx']);

function walk(dir, base = dir) {
    const out = [];
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        const full = path.join(dir, entry.name);
        if (entry.isDirectory()) out.push(...walk(full, base));
        else if (entry.name.endsWith('.tsx')) out.push({ rel: path.relative(base, full), full });
    }
    return out;
}

// Extract top-level prop keys from either `type Props = { ... }` or inline
// `export default function Name({ ... }: { ... })` parameter types.
function extractTopLevelPropKeys(src) {
    const keys = [];
    const typeProps = src.match(/type\s+Props\s*=\s*\{([\s\S]*?)\n\};/);
    const block = typeProps
        ? typeProps[1]
        : (() => {
              const fn = src.match(/export\s+default\s+function\s+\w+\s*\([\s\S]*?\}\s*:\s*\{([\s\S]*?)\n\}\s*\)/);
              if (fn) return fn[1];
              const oneLine = src.match(/export\s+default\s+function\s+\w+\s*\([^)]*:\s*\{([^}]*)\}\s*\)/);
              return oneLine ? oneLine[1] : '';
          })();

    if (!block) return keys;

    let depth = 0;
    for (const rawLine of block.split('\n')) {
        const line = rawLine.replace(/\/\/.*$/, '');
        if (depth === 0) {
            for (const m of line.matchAll(/(?:^|[{;])\s*([A-Za-z_][A-Za-z0-9_]*)\??\s*:/g)) {
                keys.push(m[1]);
            }
        }
        for (const ch of line) {
            if (ch === '{') depth++;
            else if (ch === '}') depth--;
        }
    }
    return keys;
}

test('all Asaka Inertia page stubs declare only snake_case top-level props', () => {
    const failures = [];
    for (const { rel, full } of walk(PAGES_DIR)) {
        if (SKIP_FILES.has(rel)) continue;
        const src = fs.readFileSync(full, 'utf8');
        const keys = extractTopLevelPropKeys(src);
        for (const key of keys) {
            if (!SNAKE_RE.test(key)) {
                failures.push(`${rel}: prop "${key}" is not snake_case (must match ${SNAKE_RE}). Rename it to snake_case in both Go and the React stub.`);
            }
        }
    }
    assert.deepEqual(failures, [], `Found non-snake_case Inertia page props:\n${failures.join('\n')}`);
});

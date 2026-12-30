import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..', '..', '..');

// Load the TypeScript evaluator directly via Node's native type stripping (Node 22.18+/24+).
const { evaluateExpression } = await import(path.join(rootDir, 'asaka', 'stubs', 'lib', 'expression.ts'));

const fixturePath = path.join(rootDir, 'contract', 'conformance', 'expressions.json');
const fixture = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));

for (const tc of fixture.cases) {
    test(`expression conformance: ${tc.name}`, () => {
        const got = evaluateExpression(tc.expr, tc.state);
        assert.deepEqual(got, tc.expected);
    });
}

// The generator needs TypeScript next to contract/, which only an app checkout installs.
const hasTypeScript = fs.existsSync(path.join(rootDir, 'node_modules', 'typescript'));
test('contract/contract.schema.json is up to date with contract/types.ts', { skip: !hasTypeScript }, async () => {
    const { execFileSync } = await import('node:child_process');
    execFileSync(process.execPath, [path.join(rootDir, 'contract', 'generate-schema.mjs'), '--check'], {
        cwd: rootDir,
        stdio: 'pipe',
    });
});

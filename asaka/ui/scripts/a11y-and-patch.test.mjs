import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..', '..', '..');

const { formatAriaLabel, formatPluralMessage, focusFirstErrorField } = await import(
    path.join(rootDir, 'asaka', 'stubs', 'lib', 'a11y.ts')
);
const { applyNodePatches, isHiddenSchemaComponent } = await import(
    path.join(rootDir, 'asaka', 'stubs', 'lib', 'schemaPatch.ts')
);

test('formatPluralMessage handles zero, one, and other with :count and :label', () => {
    const msgs = {
        zero: 'No results for :label',
        one: '1 result for :label',
        other: ':count results for :label',
    };
    assert.equal(formatPluralMessage(0, msgs, { label: 'Customer' }), 'No results for Customer');
    assert.equal(formatPluralMessage(1, msgs, { label: 'Customer' }), '1 result for Customer');
    assert.equal(formatPluralMessage(7, msgs, { label: 'Customer' }), '7 results for Customer');
});

test('formatAriaLabel interpolates :label cleanly', () => {
    assert.equal(formatAriaLabel('Clear :label', '  Category '), 'Clear Category');
    assert.equal(formatAriaLabel('Remove :label', 'Admin'), 'Remove Admin');
    assert.equal(formatAriaLabel('Search :label', 'Products'), 'Search Products');
});

test('focusFirstErrorField focuses the first matching error control including keyed repeater paths', () => {
    let focusedSelector = null;
    const fakeRoot = {
        querySelector(sel) {
            if (sel === '[data-asaka-error-key="items.k3f9.name"]') {
                return {
                    focus() {
                        focusedSelector = sel;
                    },
                    scrollIntoView() {},
                };
            }
            return null;
        },
    };
    globalThis.document = fakeRoot;
    try {
        const ok = focusFirstErrorField({ 'items.k3f9.name': 'Required', title: 'Required' }, fakeRoot);
        assert.equal(ok, true);
        assert.equal(focusedSelector, '[data-asaka-error-key="items.k3f9.name"]');
    } finally {
        delete globalThis.document;
    }
});

test('applyNodePatches replaces only patched keys and preserves untouched node references', () => {
    const untouched = { kind: 'field', field: { name: 'title', label: 'Title' } };
    const target = { kind: 'field', field: { name: 'secret', label: 'Secret' } };
    const tree = [untouched, target];

    const placeholder = { type: 'field', key: 'secret', hidden: true, props: {} };
    assert.equal(isHiddenSchemaComponent(placeholder), true);

    const patched = applyNodePatches(tree, { secret: placeholder });
    assert.equal(patched[0], untouched); // exact reference preserved
    assert.deepEqual(patched[1], placeholder);
});

test('valueToString keeps String() results and shows plain objects as JSON', async () => {
    const { valueToString } = await import(path.join(rootDir, 'asaka', 'stubs', 'lib', 'string.ts'));
    for (const v of ['a', '', 0, 1.5, true, false, null, undefined, [1, 'b'], new Date(0)]) {
        assert.equal(valueToString(v), String(v));
    }
    assert.equal(valueToString({ a: 1 }), '{"a":1}');
});

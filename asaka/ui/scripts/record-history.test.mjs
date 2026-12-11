import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/RecordHistory.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'RecordHistory.tsx', { jsx: { runtime: 'classic', pragma: 'element', pragmaFrag: 'Fragment' } });
const body = code.replace(/^import .*;\n/gm, '').replace('export default function RecordHistory', 'function RecordHistory').replace('export function historyValue', 'function historyValue');
const entry = { id: 5, summary: 'Updated Order #12', created_at: '2026-12-11T12:00:00Z', restorable: true, changes: [
    { column: 'title', label: 'Title', old: 'Before', new: 'After', restorable: true },
    { column: 'file', label: 'File', old: 'old-file', new: 'new-file', restorable: false },
] };
const response = (status, body) => ({ status, ok: status < 400, json: async () => body });
const settle = () => new Promise(resolve => setImmediate(resolve));
function harness(replies) {
    const state = [], refs = [], effects = [], requests = [], focus = [];
    let cursor = 0, refCursor = 0, first = true, reloads = 0;
    const element = (type, props, ...children) => ({ type, props: props ?? {}, children: children.flat(Infinity).filter(value => value !== false && value != null) });
    const useState = initial => {
        const index = cursor++;
        if (!(index in state)) state[index] = initial;
        return [state[index], value => { state[index] = typeof value === 'function' ? value(state[index]) : value; }];
    };
    const components = new Function('element', 'Fragment', 'router', 'useState', 'useRef', 'useEffect', 'useI18n', 'useFormat', 'useDialogFocus', 'asakaHeaders', 'fetch', 'window', `${body}; return { RecordHistory, historyValue };`)(
        element, 'fragment', { reload: () => reloads++ }, useState,
        initial => refs[refCursor++] ??= { current: initial },
        callback => { if (first) effects.push(callback); },
        () => ({ t: key => key, tLabel: label => label }), () => ({ dateTime: value => `local:${value}` }),
        open => { focus.push(open); return { current: null }; }, () => ({ 'X-XSRF-TOKEN': 'token', 'Content-Type': 'application/json' }),
        async (url, options) => { requests.push({ url, ...options }); const next = replies.shift(); if (next instanceof Error) throw next; return next; },
        { location: { hash: '#history' } },
    );
    const render = () => {
        cursor = refCursor = 0;
        const tree = components.RecordHistory({ endpoint: '/admin/orders/12/history', version: 'version-1' });
        first = false;
        return tree;
    };
    return { render, mount: () => effects.forEach(callback => callback()), requests, focus, reloads: () => reloads, value: components.historyValue };
}
function nodes(tree, predicate) {
    if (!tree || typeof tree !== 'object') return [];
    return [...(predicate(tree) ? [tree] : []), ...tree.children.flatMap(child => nodes(child, predicate))];
}
function text(tree) { return tree && typeof tree === 'object' ? tree.children.map(text).join('') : String(tree ?? ''); }
function button(tree, label) {
    const found = nodes(tree, n => n.type === 'button' && text(n) === label);
    assert.ok(found.length, label);
    return found.at(-1);
}

test('history loads pages, formats times and confirms only restorable columns', async () => {
    const h = harness([response(200, { data: [entry], has_more: true }), response(200, { data: [{ ...entry, id: 4 }], has_more: false })]);
    h.render(); h.mount(); await settle();
    let tree = h.render();
    assert.match(text(tree), /local:2026-12-11T12:00:00Z/);
    assert.equal(tree.props.open, true);
    await button(tree, 'historyMore').props.onClick();
    assert.equal(h.requests[1].url, '/admin/orders/12/history?page=2');
    tree = h.render();
    assert.equal(nodes(tree, n => n.type === 'article').length, 2);
    button(tree, 'historyRestore').props.onClick();
    tree = h.render();
    const dialog = nodes(tree, n => n.props.role === 'dialog')[0];
    assert.equal(dialog.props['aria-modal'], 'true');
    assert.equal(dialog.props['aria-labelledby'], 'history-confirm');
    assert.ok(h.focus.includes(true));
    assert.match(text(dialog), /historySkippedFile/);
    assert.match(text(dialog), /Title: Before/);
});

test('conflicts show later values, require a second confirmation and post force with the original version', async () => {
    const h = harness([
        response(200, { data: [entry], has_more: false }),
        response(409, { conflicts: [{ column: 'title', label: 'Title', current: 'Later', will_restore: 'Before' }] }),
        response(200, { ok: true, skipped: [] }),
    ]);
    h.render(); h.mount(); await settle();
    button(h.render(), 'historyRestore').props.onClick();
    await button(h.render(), 'historyRestore').props.onClick();
    const tree = h.render();
    assert.match(text(tree), /historyConflictsTitle: Later → Before/);
    assert.equal(h.reloads(), 0);
    assert.deepEqual(JSON.parse(h.requests[1].body), { expected_version: 'version-1', force: false });
    await button(tree, 'historyForce').props.onClick();
    assert.deepEqual(JSON.parse(h.requests[2].body), { expected_version: 'version-1', force: true });
    assert.equal(h.requests[2].headers['X-XSRF-TOKEN'], 'token');
    assert.equal(h.reloads(), 1);
});

for (const [status, error] of [[409, { code: 'stale', message: 'Reload first' }], [422, { errors: { title: 'Required' } }]]) {
    test(`${status} failure stays in the dialog without offering force or reloading`, async () => {
        const h = harness([response(200, { data: [entry], has_more: false }), response(status, error)]);
        h.render(); h.mount(); await settle();
        button(h.render(), 'historyRestore').props.onClick();
        await button(h.render(), 'historyRestore').props.onClick();
        const tree = h.render();
        assert.ok(nodes(tree, n => n.props.role === 'alert').length);
        assert.equal(nodes(tree, n => n.type === 'button' && text(n) === 'historyForce').length, 0);
        assert.equal(h.reloads(), 0);
    });
}

test('history values preserve empty, false, zero, and structured values', () => {
    const h = harness([]);
    assert.equal(h.value(null), '—');
    assert.equal(h.value(false), 'false');
    assert.equal(h.value(0), '0');
    assert.equal(h.value(''), '');
    assert.equal(h.value({ name: '<b>text</b>' }), '{"name":"<b>text</b>"}');
});

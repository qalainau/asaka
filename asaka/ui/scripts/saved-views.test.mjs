import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/SavedViewsMenu.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'SavedViewsMenu.tsx', { jsx: { runtime: 'classic', pragma: 'viewTestElement', pragmaFrag: 'Fragment' } });
const body = code.replace(/^import .*;\n/gm, '').replace('export default function SavedViewsMenu', 'function SavedViewsMenu').replace('export function hiddenColumnsForView', 'function hiddenColumnsForView');
const current = { id: 1, name: 'Mine', mine: true, shared: false, is_default: true, query: { search: 'old' }, hidden_columns: ['old_col'], url: '/admin/docs?view=1' };
const shared = { ...current, id: 2, name: 'Team', mine: false, url: '/admin/docs?view=2' };
function harness({ active = current, response = { ok: true, json: async () => ({ ...current, url: '/admin/docs?search=new&view=1' }) } } = {}) {
    let cursor = 0;
    const state = [];
    const refs = [];
    let refCursor = 0;
    const visits = [];
    const requests = [];
    const focus = [];
    const element = (type, props, ...children) => ({ type, props: props ?? {}, children: children.flat(Infinity).filter(Boolean) });
    const useState = initial => {
        const index = cursor++;
        if (!(index in state)) state[index] = initial;
        return [state[index], value => { state[index] = typeof value === 'function' ? value(state[index]) : value; }];
    };
    const useRef = initial => {
        const index = refCursor++;
        return refs[index] ??= { current: initial };
    };
    const components = new Function('viewTestElement', 'Fragment', 'router', 'useState', 'useRef', 'useEffect', 'useI18n', 'useDialogFocus', 'usePopoverFocus', 'asakaHeaders', 'fetch', 'window', `${body}; return { SavedViewsMenu, hiddenColumnsForView };`)(
        element, 'fragment', { get: url => visits.push(url) }, useState, useRef, () => {}, () => ({ t: key => key }),
        open => { focus.push(['dialog', open]); return { current: null }; },
        open => { focus.push(['popover', open]); return { current: null }; }, headers => ({ ...headers, 'X-CSRF-TOKEN': 'test-token' }),
        async (url, options) => { requests.push({ url, ...options }); return response; }, { location: { search: '?search=new&view=1' } },
    );
    const render = () => {
        cursor = refCursor = 0;
        return components.SavedViewsMenu({ baseUrl: '/admin/docs', views: [current, shared], active, query: { search: 'new' }, hiddenColumns: ['new_col'] });
    };
    return { render, requests, visits, focus, hiddenColumnsForView: components.hiddenColumnsForView };
}
function nodes(tree, type) {
    if (!tree || typeof tree !== 'object') return [];
    return [...(tree.type === type ? [tree] : []), ...tree.children.flatMap(child => nodes(child, type))];
}
function text(tree) {
    return typeof tree === 'object' && tree ? tree.children.map(text).join('') : String(tree ?? '');
}
function button(tree, label) {
    const found = nodes(tree, 'button').find(node => text(node) === label);
    assert.ok(found, `button ${label}`);
    return found;
}
const settle = () => new Promise(resolve => setImmediate(resolve));
const submit = tree => nodes(tree, 'form')[0].props.onSubmit({ preventDefault() {} });

test('views are separated by ownership, mark the active view and navigate to its URL', () => {
    const h = harness();
    button(h.render(), 'savedViews').props.onClick();
    const menu = h.render();
    assert.ok(h.focus.some(([kind, open]) => kind === 'popover' && open));
    assert.equal(nodes(menu, 'button').find(node => node.props['aria-current']).props['aria-current'], 'true');
    assert.ok(text(menu).indexOf('myViews') < text(menu).indexOf('sharedViews'));
    button(menu, 'Team').props.onClick();
    assert.deepEqual(h.visits, ['/admin/docs?view=2']);
});

test('saving posts current query, hidden columns and sharing/default options with CSRF', async () => {
    const h = harness();
    button(h.render(), 'savedViews').props.onClick();
    button(h.render(), 'saveCurrentView').props.onClick();
    let tree = h.render();
    const inputs = nodes(tree, 'input');
    inputs[0].props.onChange({ target: { value: 'New view' } });
    inputs[1].props.onChange({ target: { checked: true } });
    inputs[2].props.onChange({ target: { checked: true } });
    tree = h.render();
    assert.equal(nodes(tree, 'div').find(node => node.props.role === 'dialog').props['aria-modal'], 'true');
    submit(tree);
    await settle();
    assert.equal(h.requests[0].url, '/admin/docs/views');
    assert.equal(h.requests[0].method, 'POST');
    assert.equal(h.requests[0].headers['X-CSRF-TOKEN'], 'test-token');
    assert.deepEqual(JSON.parse(h.requests[0].body), { name: 'New view', shared: true, is_default: true, query: { search: 'new' }, hidden_columns: ['new_col'] });
    assert.deepEqual(h.visits, ['/admin/docs?search=new&view=1']);
});

test('rename preserves saved state while overwrite uses current state', async () => {
    for (const action of ['renameView', 'overwriteView']) {
        const h = harness();
        button(h.render(), 'savedViews').props.onClick();
        button(h.render(), action).props.onClick();
        if (action === 'renameView') {
            nodes(h.render(), 'input')[0].props.onChange({ target: { value: 'Renamed' } });
            submit(h.render());
        }
        await settle();
        const payload = JSON.parse(h.requests[0].body);
        assert.equal(h.requests[0].method, 'PUT');
        assert.deepEqual(payload.query, action === 'renameView' ? current.query : { search: 'new' });
        assert.deepEqual(payload.hidden_columns, action === 'renameView' ? current.hidden_columns : ['new_col']);
        assert.equal(payload.name, action === 'renameView' ? 'Renamed' : 'Mine');
    }
});

test('shared views cannot be modified and deletion has a keyboard-submittable confirmation', async () => {
    const other = harness({ active: shared });
    button(other.render(), 'savedViews').props.onClick();
    assert.ok(!nodes(other.render(), 'button').some(node => ['overwriteView', 'renameView', 'delete'].includes(text(node))));
    const h = harness({ response: { ok: true, status: 204 } });
    button(h.render(), 'savedViews').props.onClick();
    button(h.render(), 'delete').props.onClick();
    assert.ok(text(h.render()).includes('deleteViewConfirm'));
    submit(h.render());
    await settle();
    assert.equal(h.requests[0].method, 'DELETE');
    assert.equal(h.requests[0].body, undefined);
    assert.deepEqual(h.visits, ['/admin/docs?search=new&page=1']);
});

test('422 validation stays in the dialog and duplicate submits are blocked', async () => {
    const h = harness({ response: { ok: false, json: async () => ({ errors: { name: 'Duplicate name' } }) } });
    button(h.render(), 'savedViews').props.onClick();
    button(h.render(), 'saveCurrentView').props.onClick();
    const tree = h.render();
    submit(tree);
    submit(tree);
    await settle();
    assert.equal(h.requests.length, 1);
    assert.equal(nodes(h.render(), 'input')[0].props['aria-invalid'], true);
    assert.ok(text(h.render()).includes('Duplicate name'));
    assert.deepEqual(h.visits, []);
});


test('active view restores exactly its toggleable columns and an empty saved list reveals defaults', () => {
    const columns = [
        { name: 'always' },
        { name: 'default_hidden', toggleable: true, toggled_hidden_by_default: true },
        { name: 'chosen', toggleable: true },
    ];
    const { hiddenColumnsForView } = harness();
    assert.deepEqual(hiddenColumnsForView(columns, null), { default_hidden: true });
    assert.deepEqual(hiddenColumnsForView(columns, { ...current, hidden_columns: ['chosen', 'always', 'removed'] }), { chosen: true });
    assert.deepEqual(hiddenColumnsForView(columns, { ...current, hidden_columns: [] }), {});
});


test('list navigation retains the selected view while changing filters and pagination', async () => {
    const index = readFileSync(new URL('../../stubs/pages/Admin/ResourceIndex.tsx', import.meta.url), 'utf8');
    // Parse the integrated page as well as exercising its actual navigation function.
    const { code: indexCode } = await transformWithOxc(index, 'ResourceIndex.tsx');
    const start = indexCode.indexOf('function visitWithParams(');
    const end = indexCode.indexOf('async function cycleBadgeInline(', start);
    assert.ok(start >= 0 && end > start);
    const visits = [];
    const visit = new Function('active_view', 'searchText', 'query', 'meta', 'baseUrl', 'router', `${indexCode.slice(start, end)}; return visitWithParams;`)(
        current, 'new', { sort: 'title', dir: 'desc', filters: { status: 'open' } }, { per_page: 100 }, '/admin/docs', { get: (...args) => visits.push(args) },
    );
    visit({ filter_status: 'closed', page: 1 });
    assert.equal(visits[0][1].view, '1');
    assert.equal(visits[0][1].filter_status, 'closed');
    visit({ page: 2 });
    assert.equal(visits[1][1].view, '1');
    assert.equal(visits[1][1].page, '2');
});

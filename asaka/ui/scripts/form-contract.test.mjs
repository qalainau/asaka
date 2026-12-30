import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/SchemaRenderer.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'SchemaRenderer.tsx', {
    jsx: { runtime: 'classic', pragma: 'element', pragmaFrag: 'Fragment' },
});
const h = (type, props, ...children) => ({
    type,
    props: props ?? {},
    children: children.flat(Infinity).filter((v) => v !== null && v !== false && v !== undefined),
});
function extract(start, end) {
    return code.slice(code.indexOf(start), code.indexOf(end, code.indexOf(start)));
}
const { evaluateExpressionBool, evaluateExpressionString } = await import(
    new URL('../../stubs/lib/expression.ts', import.meta.url)
);
const { formatAriaLabel, formatPluralMessage } = await import(new URL('../../stubs/lib/a11y.ts', import.meta.url));
const { isHiddenSchemaComponent } = await import(new URL('../../stubs/lib/schemaPatch.ts', import.meta.url));
// The components below are cut out of their module, so their import is supplied as a global.
globalThis.valueToString = (await import(new URL('../../stubs/lib/string.ts', import.meta.url))).valueToString;
const conditions = extract('function evaluateCondition(', 'function withoutReadOnly(').replace(/\bexport\s+/g, '');
const styleSource = code.includes('FIELD_INPUT_CLASS')
    ? extract('const FIELD_INPUT_CLASS', 'function gridColsClass(')
    : '';
const dateSource = extract('function normalizeDateTimeLocal(', 'function getXsrfToken(');
const fieldSource = extract('function FieldNodeView(', 'function WizardNodeView(');
const schemaSource = extract('function SchemaNodeView(', 'export function SchemaRenderer(');
const useState = (initial) => [typeof initial === 'function' ? initial() : initial, () => {}];
const fieldView = new Function('element', 'useId', 'useState', `${styleSource}; ${dateSource}; ${fieldSource}; return FieldNodeView;`)(
    h,
    () => 'control',
    useState,
);
const schemaView = new Function(
    'element',
    'FieldNodeView',
    'evaluateExpressionBool',
    'evaluateExpressionString',
    'isHiddenSchemaComponent',
    `${conditions}; ${schemaSource}; return SchemaNodeView;`,
)(h, fieldView, evaluateExpressionBool, evaluateExpressionString, isHiddenSchemaComponent);
function nodes(tree, type) {
    if (!tree || typeof tree !== 'object') return [];
    return [...(tree.type === type ? [tree] : []), ...tree.children.flatMap((child) => nodes(child, type))];
}
const props = {
    formValues: {},
    formErrors: {},
    relationOptions: {},
    onChange() {},
    t: (x) => x,
    tLabel: (x) => x,
};

test('reactive required and disabled rules reach the field and native control', () => {
    const node = {
        kind: 'field',
        field: { name: 'detail', label: 'Detail', type: 'text', required: false },
        required_when: { field: 'status', op: '==', value: 'done' },
        disabled_when: { field: 'status', op: '==', value: 'cancelled' },
    };
    for (const status of ['pending', 'done', 'cancelled']) {
        const element = schemaView({ ...props, formValues: { status }, node });
        assert.equal(element.props.field.required, status === 'done');
        const tree = fieldView(element.props);
        assert.equal(nodes(tree, 'input')[0].props.required, status === 'done');
        assert.equal(nodes(tree, 'fieldset')[0].props.disabled, status === 'cancelled');
    }
});

test('native field selectors, validation attributes, and errors match the contract', () => {
    for (const type of ['text', 'email', 'number', 'textarea', 'datetime', 'select']) {
        const field = {
            name: 'detail',
            label: 'Detail',
            type,
            min: 3,
            max: 12,
            required: true,
            options: [{ value: 'one', label: 'One' }],
        };
        const tree = fieldView({ ...props, field, formErrors: { detail: 'Invalid' } });
        assert.equal(tree.props['data-asaka-field'], 'detail');
        const control = [...nodes(tree, 'input'), ...nodes(tree, 'textarea'), ...nodes(tree, 'select')][0];
        assert.equal(control.props.name, 'detail');
        assert.equal(control.props['aria-invalid'], true);
        if (['text', 'email', 'textarea'].includes(type)) {
            assert.equal(control.props.minLength, 3);
            assert.equal(control.props.maxLength, 12);
            assert.equal(control.props.min, undefined);
        }
        if (type === 'number') {
            assert.equal(control.props.min, 3);
            assert.equal(control.props.max, 12);
        }
        if (type === 'datetime') assert.equal(control.props.type, 'datetime-local');
        assert.equal(nodes(tree, 'p').find((p) => p.props['data-asaka-error']).props['data-asaka-error'], 'detail');
    }
});

test('wizard and tab identifiers retain declaration indices after visibility filtering', () => {
    const keySource = extract('function schemaKey(', 'function TabsNodeView(');
    const tabsSource = extract('function TabsNodeView(', 'function FieldNodeView(');
    const wizardSource = extract('function WizardNodeView(', 'function CollapsibleSectionNodeView(');
    const build = (name) =>
        new Function(
            'element',
            'useState',
            'SchemaNodeView',
            'nodeHasError',
            'gridColsClass',
            `${conditions}; ${keySource}; ${tabsSource}; ${wizardSource};return ${name};`,
        )(
            h,
            useState,
            () => null,
            () => false,
            () => 'grid',
        );
    for (const [kind, name] of [
        ['tabs', 'TabsNodeView'],
        ['wizard', 'WizardNodeView'],
    ]) {
        const node = {
            kind,
            children: [
                {
                    kind: kind === 'tabs' ? 'tab' : 'step',
                    label: 'First Step',
                    visible_when: { field: 'show', op: 'truthy' },
                },
                { kind: kind === 'tabs' ? 'tab' : 'step', label: 'Second' },
            ],
        };
        const tree = build(name)({ ...props, node });
        assert.equal(tree.props[kind === 'tabs' ? 'data-asaka-tabs' : 'data-asaka-wizard'], 'first-step');
        if (kind === 'tabs') {
            assert.equal(nodes(tree, 'button')[0].props['data-asaka-tab'], 1);
            assert.equal(
                nodes(tree, 'div').find((n) => n.props['data-asaka-tab-panel'] !== undefined).props[
                    'data-asaka-tab-panel'
                ],
                1,
            );
        } else {
            assert.equal(
                nodes(tree, 'div').find((n) => n.props['data-asaka-step'] !== undefined).props['data-asaka-step'],
                1,
            );
            assert.ok(nodes(tree, 'button').some((n) => n.props['data-asaka-wizard-next'] !== undefined));
            assert.ok(nodes(tree, 'button').some((n) => n.props['data-asaka-wizard-previous'] !== undefined));
        }
    }
});

test('interactive fields expose stable hooks without changing their values', () => {
    const icons = source
        .match(/import \{([\s\S]*?)\} from 'lucide-react'/)[1]
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
    const parsers = extract('function parseRepeaterItems(', 'function parseBoolValue(').replace(/\bexport\b/g, '');
    const components = extract('function SearchableSelect(', 'function CreateOptionModal(').replace(/\bexport\b/g, '');
    const hooks = {
        element: h,
        Fragment: 'Fragment',
        useState: (initial) => [
            initial === false ? true : typeof initial === 'function' ? initial() : initial,
            () => {},
        ],
        createContext: () => ({}),
        useMemo: (fn) => fn(),
        useRef: (initial) => ({ current: initial }),
        useEffect() {},
        usePopoverFocus: () => ({ current: null }),
        useI18n: () => props,
        useFormat: () => ({ money: (n) => String(n) }),
        formatAriaLabel,
        formatPluralMessage,
        ...Object.fromEntries(icons.map((name) => [name, name])),
    };
    const build = (name) =>
        new Function(...Object.keys(hooks), `${parsers}; ${components}; return ${name};`)(...Object.values(hooks));
    for (const name of ['SearchableSelect', 'MultiSelectField']) {
        const tree = build(name)({
            ...props,
            id: 'choice',
            field: { name: 'status', label: 'Status', type: 'select', searchable: true },
            options: [
                { value: 'one', label: 'One' },
                { value: 'two', label: 'Two' },
            ],
            value: name === 'MultiSelectField' ? ['one'] : 'one',
        });
        assert.equal(nodes(tree, 'button').filter((n) => n.props['data-asaka-trigger'] !== undefined).length, 1);
        assert.equal(nodes(tree, 'input').filter((n) => n.props['data-asaka-search'] !== undefined).length, 1);
        assert.deepEqual(nodes(tree, 'button').filter((n) => n.props['data-asaka-search-option'] !== undefined).map((n) => n.props['data-asaka-search-option']), ['one', 'two']);
        assert.deepEqual(
            nodes(tree, 'button')
                .filter((n) => n.props['data-asaka-option'] !== undefined)
                .map((n) => n.props['data-asaka-option']),
            ['one', 'two'],
        );
        if (name === 'MultiSelectField')
            assert.equal(
                nodes(tree, 'button').find((n) => n.props['data-asaka-remove-value']).props['data-asaka-remove-value'],
                'one',
            );
    }
    for (const [name, field, value] of [
        ['KeyValueField', {}, { key: 'value' }],
        ['BuilderField', { blocks: [{ type: 'text', label: 'Text', fields: [] }] }, [{ type: 'text', data: {} }]],
        ['RepeaterField', { sub_fields: [] }, [{}]],
        ['RepeaterField', { sub_fields: [], compact: true }, [{}]],
    ]) {
        const tree = build(name)({ ...props, field, value });
        const all = [...nodes(tree, 'div'), ...nodes(tree, 'tr'), ...nodes(tree, 'button')];
        for (const hook of ['data-asaka-row', 'data-asaka-add-row', 'data-asaka-remove-row']) {
            assert.equal(all.filter((n) => n.props[hook] !== undefined).length, 1, `${name} ${hook}`);
        }
    }
    for (const name of ['RichEditorField', 'MarkdownEditorField']) {
        const start = source.indexOf(`function ${name}(`);
        const end = source.indexOf('\nfunction ', start + 1);
        assert.match(source.slice(start, end), /data-asaka-editor/);
    }
    assert.match(
        readFileSync(new URL('../../stubs/components/CodeEditorField.tsx', import.meta.url), 'utf8'),
        /data-asaka-editor/,
    );
    const upload = source.slice(
        source.indexOf('function FileUploadField('),
        source.indexOf('function RichEditorField('),
    );
    assert.match(upload, /data-asaka-file-input/);
    assert.match(upload, /onChange=\{\(e\) => void handleFiles\(e.target.files\)\}/);
    assert.match(upload, /fetch\(`\$\{prefix\}\/upload`/);
    assert.match(upload, /data-asaka-uploaded-file=\{url\}/);
});

test('choice wrappers report scalar and multiple values for selects and relations', () => {
    const view = new Function(
        'element',
        'useId',
        'useState',
        'parseStringArray',
        'MultiSelectField',
        'SearchableSelect',
        `${styleSource}; ${dateSource}; ${fieldSource}; return FieldNodeView;`,
    )(
        h,
        () => 'control',
        useState,
        (value) => (Array.isArray(value) ? value : []),
        () => null,
        () => null,
    );
    for (const type of ['select', 'belongs_to']) {
        for (const multiple of [false, true]) {
            const value = multiple ? ['one', 'two'] : 'one';
            const tree = view({
                ...props,
                field: { name: 'status', label: 'Status', type, searchable: true, multiple },
                formValues: { status: value },
            });
            assert.equal(tree.props['data-asaka-value'], multiple ? '["one","two"]' : 'one');
        }
    }
});

test('preloaded belongs_to controls expose native choice selectors and the selected id', () => {
    const tree = fieldView({
        ...props,
        field: { name: 'owner_id', label: 'Owner', type: 'belongs_to' },
        relationOptions: { owner_id: [{ value: '7', label: 'Allowed owner' }] },
        formValues: { owner_id: '7' },
    });
    assert.equal(tree.props['data-asaka-field'], 'owner_id');
    assert.equal(tree.props['data-asaka-value'], '7');
    const select = nodes(tree, 'select')[0];
    assert.equal(select.props.name, 'owner_id');
    assert.equal(select.props.value, '7');
    assert.deepEqual(
        nodes(select, 'option').map((option) => option.props.value),
        ['', '7'],
    );
});

test('upload steps can target the file input and wait for image or document previews', () => {
    const uploadSource = extract('function FileUploadField(', 'function RichEditorField(');
    const hooks = {
        element: h,
        Fragment: 'Fragment',
        useState,
        useRef: (value) => ({ current: value }),
        useMemo: (fn) => fn(),
        useI18n: () => props,
        parseStringArray: (value) => value,
        isImageUrl: (url) => url.endsWith('.png'),
        UploadCloud: 'UploadCloud',
        Loader2: 'Loader2',
        X: 'X',
        FileText: 'FileText',
    };
    const view = new Function(...Object.keys(hooks), `${uploadSource}; return FileUploadField;`)(
        ...Object.values(hooks),
    );
    for (const name of ['contract.png', 'contract.txt']) {
        const url = `/uploads/${name}`;
        const tree = view({
            field: { name: 'file', accept: 'image/*', max_size_kb: 10 },
            value: url,
            prefix: '/admin',
        });
        const input = nodes(tree, 'input').find((node) => node.props['data-asaka-file-input'] !== undefined);
        assert.equal(input.props.type, 'file');
        assert.equal(input.props.accept, 'image/*');
        assert.equal(typeof input.props.onChange, 'function');
        assert.equal(nodes(tree, 'div').filter((node) => node.props['data-asaka-uploaded-file'] === url).length, 1);
    }
});

test('every header action button receives the server disabled state', () => {
    for (const name of ['CustomPage', 'ResourceEdit', 'ResourceView']) {
        const page = readFileSync(new URL(`../../stubs/pages/Admin/${name}.tsx`, import.meta.url), 'utf8');
        const start =
            page.indexOf('header_actions.map(') >= 0
                ? page.indexOf('header_actions.map(')
                : page.indexOf('header_actions ?? []');
        const button = page.slice(start, page.indexOf('</button>', start));
        assert.match(button, /disabled=\{act.disabled\}/, name);
    }
    const index = readFileSync(new URL('../../stubs/pages/Admin/ResourceIndex.tsx', import.meta.url), 'utf8');
    const start = index.indexOf('ungroupedHeaderActions.map(');
    assert.match(index.slice(start, index.indexOf('</button>', start)), /disabled=\{act.disabled\}/);
    assert.match(index, /disabled: act.disabled/);
    assert.match(index, /disabled=\{item.disabled\}/);
});


test('missing custom components and live round trips expose their contract state', () => {
    assert.match(source, /data-asaka-custom-missing/);
    for (const name of ['ResourceCreate', 'ResourceEdit']) {
        const page = readFileSync(new URL(`../../stubs/pages/Admin/${name}.tsx`, import.meta.url), 'utf8');
        assert.match(page, /data-asaka-live=\{liveResponses\}/);
        assert.match(page, /data-asaka-live-error=\{liveError/);
        assert.match(page, /setLiveResponses\(\(n\) => n \+ 1\)/);
        assert.match(page, /if \(!res.ok\) throw new Error/);
        assert.match(page, /catch \{\s*setLiveError\(true\)/);
    }
});


test('resolver options reach native selects, including an empty resolver result', () => {
    for (const options of [[{ value: 'tokyo', label: 'Tokyo' }], []]) {
        const tree = fieldView({
            ...props,
            field: { name: 'city', label: 'City', type: 'select', options: [{ value: 'stale', label: 'Stale' }] },
            relationOptions: { city: options },
            formValues: { city: 'tokyo' },
        });
        assert.deepEqual(nodes(tree, 'option').map((option) => option.props.value), options.map((option) => option.value));
    }
});

test('Expression AST rules evaluate hidden_when, disabled_expr, required_expr, label_expr and preserve edits across lock/unlock', () => {
    const node = {
        kind: 'field',
        field: { name: 'discount', label: 'Discount', type: 'text', required: false },
        hidden_when: { op: 'eq', left: { op: 'state', path: 'mode' }, right: { op: 'value', value: 'hidden' } },
        disabled_expr: { op: 'eq', left: { op: 'state', path: 'mode' }, right: { op: 'value', value: 'locked' } },
        required_expr: { op: 'eq', left: { op: 'state', path: 'mode' }, right: { op: 'value', value: 'required' } },
        label_expr: {
            op: 'if',
            condition: { op: 'eq', left: { op: 'state', path: 'mode' }, right: { op: 'value', value: 'required' } },
            then: { op: 'value', value: 'Mandatory Discount' },
            otherwise: { op: 'value', value: 'Discount' },
        },
    };

    // 1. Unlocked with user edit in formValues
    const state = { mode: 'open', discount: '25' };
    const openEl = schemaView({ ...props, formValues: state, node });
    assert.equal(openEl.props.field.disabled, false);
    assert.equal(openEl.props.field.required, false);
    assert.equal(openEl.props.field.label, 'Discount');
    assert.equal(nodes(fieldView(openEl.props), 'input')[0].props.value, '25');

    // 2. Controller locks the field; browser state keeps the edit intact
    const lockedEl = schemaView({ ...props, formValues: { ...state, mode: 'locked' }, node });
    assert.equal(lockedEl.props.field.disabled, true);
    assert.equal(nodes(fieldView(lockedEl.props), 'fieldset')[0].props.disabled, true);

    // 3. Controller hides the field
    const hiddenEl = schemaView({ ...props, formValues: { ...state, mode: 'hidden' }, node });
    assert.equal(hiddenEl, null);

    // 4. Controller returns to required/unlocked; user's edit ('25') is still preserved
    const unlockedEl = schemaView({ ...props, formValues: { ...state, mode: 'required' }, node });
    assert.equal(unlockedEl.props.field.disabled, false);
    assert.equal(unlockedEl.props.field.required, true);
    assert.equal(unlockedEl.props.field.label, 'Mandatory Discount');
    assert.equal(nodes(fieldView(unlockedEl.props), 'input')[0].props.value, '25');
});

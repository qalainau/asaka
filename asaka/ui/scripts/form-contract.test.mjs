import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/SchemaRenderer.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'SchemaRenderer.tsx', { jsx: { runtime: 'classic', pragma: 'element', pragmaFrag: 'Fragment' } });
const h = (type, props, ...children) => ({ type, props: props ?? {}, children: children.flat(Infinity).filter(v => v !== null && v !== false && v !== undefined) });
function extract(start, end) { return code.slice(code.indexOf(start), code.indexOf(end, code.indexOf(start))); }
const conditions = extract('function evaluateCondition(', 'function withoutReadOnly(').replace(/export\s*$/, '');
const dateSource = extract('function normalizeDateTimeLocal(', 'function getXsrfToken(');
const fieldSource = extract('function FieldNodeView(', 'function WizardNodeView(');
const schemaSource = extract('function SchemaNodeView(', 'export function SchemaRenderer(');
const useState = initial => [typeof initial === 'function' ? initial() : initial, () => {}];
const fieldView = new Function('element', 'useId', 'useState', `${dateSource}; ${fieldSource}; return FieldNodeView;`)(h, () => 'control', useState);
const schemaView = new Function('element', 'FieldNodeView', `${conditions}; ${schemaSource}; return SchemaNodeView;`)(h, fieldView);
function nodes(tree, type) {
    if (!tree || typeof tree !== 'object') return [];
    return [...(tree.type === type ? [tree] : []), ...tree.children.flatMap(child => nodes(child, type))];
}
const props = { formValues: {}, formErrors: {}, relationOptions: {}, onChange() {}, t: x => x, tLabel: x => x };

test('reactive required and disabled rules reach the field and native control', () => {
    const node = { kind: 'field', field: { name: 'detail', label: 'Detail', type: 'text', required: false }, required_when: { field: 'status', op: '==', value: 'done' }, disabled_when: { field: 'status', op: '==', value: 'cancelled' } };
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
        const field = { name: 'detail', label: 'Detail', type, min: 3, max: 12, required: true, options: [{ value: 'one', label: 'One' }] };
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
        if (type === 'number') { assert.equal(control.props.min, 3); assert.equal(control.props.max, 12); }
        if (type === 'datetime') assert.equal(control.props.type, 'datetime-local');
        assert.equal(nodes(tree, 'p').find(p => p.props['data-asaka-error']).props['data-asaka-error'], 'detail');
    }
});

test('wizard and tab identifiers retain declaration indices after visibility filtering', () => {
    const keySource = extract('function schemaKey(', 'function TabsNodeView(');
    const tabsSource = extract('function TabsNodeView(', 'function FieldNodeView(');
    const wizardSource = extract('function WizardNodeView(', 'function CollapsibleSectionNodeView(');
    const build = name => new Function('element', 'useState', 'SchemaNodeView', 'nodeHasError', 'gridColsClass', `${conditions}; ${keySource}; ${tabsSource}; ${wizardSource};return ${name};`)(h, useState, () => null, () => false, () => 'grid');
    for (const [kind, name] of [['tabs', 'TabsNodeView'], ['wizard', 'WizardNodeView']]) {
        const node = { kind, children: [{ kind: kind === 'tabs' ? 'tab' : 'step', label: 'First Step', visible_when: { field: 'show', op: 'truthy' } }, { kind: kind === 'tabs' ? 'tab' : 'step', label: 'Second' }] };
        const tree = build(name)({ ...props, node });
        assert.equal(tree.props[kind === 'tabs' ? 'data-asaka-tabs' : 'data-asaka-wizard'], 'first-step');
        if (kind === 'tabs') {
            assert.equal(nodes(tree, 'button')[0].props['data-asaka-tab'], 1);
            assert.equal(nodes(tree, 'div').find(n => n.props['data-asaka-tab-panel'] !== undefined).props['data-asaka-tab-panel'], 1);
        } else {
            assert.equal(nodes(tree, 'div').find(n => n.props['data-asaka-step'] !== undefined).props['data-asaka-step'], 1);
            assert.ok(nodes(tree, 'button').some(n => n.props['data-asaka-wizard-next'] !== undefined));
            assert.ok(nodes(tree, 'button').some(n => n.props['data-asaka-wizard-previous'] !== undefined));
        }
    }
});

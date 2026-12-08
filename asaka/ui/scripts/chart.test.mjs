import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/ChartView.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'ChartView.tsx', { jsx: { runtime: 'classic', pragma: 'chartTestElement', pragmaFrag: 'Fragment' } });
const body = code.replace(/^import .*;\n/gm, '').replace(/export function ChartView/, 'function ChartView');
function harness(props) {
    let state = false;
    const h = (type, props, ...children) => ({ type, props: props ?? {}, children: children.flat(Infinity).filter(v => v !== null && v !== false && v !== undefined) });
    const useI18n = () => ({ t: (key, vars) => vars ? `${key}: ${Object.values(vars).join(', ')}` : key, tLabel: text => text });
    const ChartView = new Function('chartTestElement', 'Fragment', 'useState', 'useId', 'useFormat', 'useI18n', `${body}; return ChartView;`)(
        h, 'fragment', () => [state, update => { state = update(state); }], () => 'chart-table',
        () => ({ number: (n, o) => String(o ? Number(n.toFixed(o.maximumFractionDigits)) : n) }), useI18n,
    );
    return () => ChartView(props);
}
function nodes(tree, type) {
    if (!tree || typeof tree !== 'object') return [];
    return [...(tree.type === type ? [tree] : []), ...tree.children.flatMap(child => nodes(child, type))];
}
// Body cells in reading order: the row header (th scope=row) then the data cells.
function cells(tree) {
    if (!tree || typeof tree !== 'object') return [];
    if (tree.type === 'thead') return [];
    return [...((tree.type === 'td' || (tree.type === 'th' && tree.props.scope === 'row')) ? [tree] : []), ...tree.children.flatMap(cells)];
}
const colHeaders = tree => nodes(tree, 'th').filter(n => n.props.scope === 'col');
function text(tree) {
    return typeof tree === 'object' ? tree.children.map(text).join('') : String(tree);
}
const chart = { labels: ['January', 'February', 'March'], datasets: [{ label: 'Sales', data: [2, null, -3] }] };

test('data button toggles its controlled table, caption and null cells', () => {
    const render = harness({ chart, chartType: 'line', title: 'Monthly sales' });
    let tree = render();
    const button = nodes(tree, 'button')[0];
    assert.equal(button.props['aria-expanded'], false);
    assert.equal(nodes(tree, 'div').find(n => n.props.id === button.props['aria-controls']).props.hidden, true);
    assert.equal(text(nodes(tree, 'caption')[0]), 'Monthly sales');
    assert.deepEqual(cells(tree).map(text), ['January', '2', 'February', '—', 'March', '-3']);
    button.props.onClick();
    tree = render();
    assert.equal(nodes(tree, 'button')[0].props['aria-expanded'], true);
    assert.equal(nodes(tree, 'button')[0].children[0], 'chartHideData');
    assert.equal(nodes(tree, 'div').find(n => n.props.id === 'chart-table').props.hidden, false);
    nodes(tree, 'button')[0].props.onClick();
    assert.equal(nodes(render(), 'button')[0].props['aria-expanded'], false);
});

test('scatter and bubble use points without categories and expose axis headers and rows', () => {
    const chart = { labels: null, x_label: 'Time', y_label: 'Revenue', datasets: [
        { label: 'North', data: [], points: [{ x: 1, y: -2, r: 9, label: 'Store' }] },
        { label: 'South', data: [], points: [{ x: -3, y: 4, r: 0 }] },
    ] };
    for (const chartType of ['scatter', 'bubble']) {
        const tree = harness({ chart, chartType, title: 'Locations' })();
        assert.deepEqual(colHeaders(tree).map(text), ['chartDataset', 'chartLabel', 'Time', 'Revenue', ...(chartType === 'bubble' ? ['chartSize'] : [])]);
        assert.deepEqual(cells(tree).map(text), ['North', 'Store', '1', '-2', ...(chartType === 'bubble' ? ['9'] : []), 'South', '—', '-3', '4', ...(chartType === 'bubble' ? ['0'] : [])]);
        assert.deepEqual(nodes(tree, 'circle').map(n => n.props.r), chartType === 'bubble' ? [24, 4] : [4, 4]);
        assert.equal(nodes(tree, 'li').length, 2);
    }
});

test('line and area split at null and keep negative values on the plot', () => {
    for (const chartType of ['line', 'area']) {
        const tree = harness({ chart, chartType })();
        assert.equal(nodes(tree, 'polyline').length, 2);
        assert.equal(nodes(tree, 'circle').length, 2);
        assert.equal(nodes(tree, 'polygon').length, chartType === 'area' ? 2 : 0);
        for (const mark of nodes(tree, 'circle')) assert.ok(mark.props.cy >= 25 && mark.props.cy <= 205);
    }
});

test('all types have an accessible SVG and table; grouped bars include every series', () => {
    for (const chartType of ['line', 'bar', 'area', 'pie', 'doughnut', 'scatter', 'bubble', 'radar', 'polarArea']) {
        const tree = harness({ chart: { ...chart, datasets: [...chart.datasets, { label: 'Costs', data: [-1, 1, 3] }] }, chartType })();
        assert.equal(nodes(tree, 'svg')[0].props.role, 'img');
        assert.equal(nodes(tree, 'svg')[0].props.direction, 'ltr');
        assert.ok(nodes(tree, 'svg')[0].props['aria-label'].includes(`chartType_${chartType}`));
        assert.equal(nodes(tree, 'table').length, 1);
        assert.equal(colHeaders(tree).length, chartType === 'bubble' ? 5 : chartType === 'scatter' ? 4 : 3);
        if (chartType === 'bar') assert.equal(nodes(tree, 'rect').length, 5);
    }
});

test('single-point line segments and title-aware accessibility are preserved', () => {
    const tree = harness({ chart: { labels: ['Only'], datasets: [{ label: 'Sales', data: [4] }] }, chartType: 'line', title: 'Daily sales' })();
    assert.equal(nodes(tree, 'svg')[0].props['aria-label'], 'Daily sales: chartSummary: chartType_line, 1, 1');
    assert.equal(nodes(tree, 'circle').length, 1);
    assert.equal(nodes(tree, 'button')[0].props['aria-label'], 'chartShowData: Daily sales');
    assert.equal(nodes(tree, 'th').filter(n => n.props.scope === 'row').length, 1);
    assert.equal(nodes(tree, 'th').filter(n => n.props.scope === 'col').length, 2);
});

test('first data column uses row headers and untitled charts omit captions', () => {
    const tree = harness({ chart: { labels: ['A'], datasets: [{ label: 'Sales', data: [2] }] } })();
    assert.equal(nodes(tree, 'caption').length, 0);
    assert.equal(nodes(tree, 'th').find(n => n.props.scope === 'row') !== undefined, true);
});

test('the scrollable data table can be reached by keyboard', () => {
    const tree = harness({ chart, chartType: 'bar', title: 'Monthly sales' })();
    const region = nodes(tree, 'div').find(n => n.props.id === 'chart-table');
    assert.equal(region.props.tabIndex, 0);
    assert.equal(region.props.role, 'region');
    assert.ok(region.props['aria-label'].startsWith('Monthly sales: '));
});

test('scatter ticks use few decimals and a non-negative scale stays at or above zero', () => {
    const tree = harness({ chart: { labels: null, datasets: [{ label: 'Orders', data: null, points: [{ x: 0, y: 3 }, { x: 1000, y: 41 }] }] }, chartType: 'scatter' })();
    const ticks = nodes(tree, 'text').map(text).filter(t => /^-?[0-9.]+$/.test(t));
    assert.ok(ticks.length >= 6);
    for (const t of ticks) {
        assert.ok(Number(t) >= 0, `negative tick ${t}`);
        assert.ok(!t.includes('.') || t.split('.')[1].length <= 1, `too many decimals ${t}`);
    }
});

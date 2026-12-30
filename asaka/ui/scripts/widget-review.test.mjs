import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/AssistantChat.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'AssistantChat.tsx', { jsx: { runtime: 'classic', pragma: 'h', pragmaFrag: 'Fragment' } });
const body = code.replace(/^import .*;\n/gm, '').replace(/export default /g, '').replace(/export /g, '');
function harness(request = async () => ({ ok: true, json: async () => ({ display: { kind: 'widget', widget: {type: 'stats'} } }) })) {
    const effects = [], states = [], changes = [];
    const h = (type, props, ...children) => ({ type, props: props ?? {}, children: children.flat(Infinity).filter(v => v !== null && v !== false && v !== undefined) });
    const api = new Function('createContext', 'h', 'useI18n', 'useState', 'useRef', 'useEffect', 'useId', 'fetch', 'asakaHeaders', 'WidgetRenderer', 'ChartView', `${body}; return {modelTranscript, mergeTurn, storageTranscript, saveTranscript, validWidgetDisplay, unavailableWidget, WidgetCard, GeneratedChartCard};`)(
        () => ({}), h, () => ({t: key => key, tLabel: x => x}), value => [value, value => states.push(value)],
        value => ({current: value}), effect => effects.push(effect), () => 'note-id', request, () => ({}), 'WidgetRenderer', 'ChartView',
    );
    return {...api, effects, states, changes};
}
const api = harness();
const display = {kind: 'widget', tool: 'widget_sales', input: {period:'week'}, values: {period:'week'}, filters:[{name:'period'}], widget:{type:'pivot', heading:'Sales', data:{secret:42}}};
const items = [{role:'tool', results:[{id:'1', name:'widget_sales', content:'shown', display}]}];

test('turn success and failure preserve refreshes made during the request', () => {
    const refreshed = [{...items[0], results:[{...items[0].results[0], display:{...display, widget:{type:'pivot', data:99}}}]}, {role:'user',text:'next'}];
    const result = api.mergeTurn(refreshed, 1, [{role:'user',text:'next'}, {role:'assistant',text:'done'}]);
    assert.equal(result[0].results[0].display.widget.data, 99);
    assert.equal(result.length, 3);
    assert.deepEqual(api.mergeTurn(refreshed, 1), refreshed.slice(0,1));
    assert.match(source, /setItems\(\(?current\)? => mergeTurn\(current, transcript\.length, data\.items as Item\[\]\)\)/);
    assert.match(source, /setItems\(\(?current\)? => mergeTurn\(current, transcript\.length\)\)/);
});

test('model transcript preserves opaque display keys in provider data and tool inputs', () => {
    const opaque = {role:'assistant', raw:{display:{x:1}}, tool_calls:[{input:{display:'column', nested:{display:2}}}]};
    const transcript = api.modelTranscript([...items, opaque]);
    assert.equal(transcript[0].results[0].display, undefined);
    assert.deepEqual(transcript[1].raw, opaque.raw);
    assert.deepEqual(transcript[1].tool_calls, opaque.tool_calls);
    assert.ok(items[0].results[0].display.widget);
});

test('storage keeps widget identity and filters but never caches its data; charts stay', () => {
    const chart = {kind:'chart', generated:true, chart:{labels:['A'], datasets:[]}};
    const saved = api.storageTranscript([...items, {role:'event', display:chart}, {role:'event', display}]);
    const expected = {kind:'widget', tool:'widget_sales', input:{period:'week'}, values:{period:'week'}, heading:'Sales'};
    assert.deepEqual(saved[0].results[0].display, expected);
    assert.deepEqual(saved[2].display, expected);
    assert.deepEqual(saved[1].display, chart);
    assert.ok(!JSON.stringify(saved).includes('secret'));
    assert.deepEqual(api.storageTranscript([{role:'tool',results:[{name:'read'}]}]), [{role:'tool',results:[{name:'read'}]}]);
    assert.match(source, /asaka:assistant:\$\{prefix\}:\$\{tenant/);
    assert.match(source, /tenant=\{props.panel\?\.tenancy\?\.current_id\}/);
});

test('storage quota failure discards oldest items and retries exactly once', () => {
    const calls=[];
    api.saveTranscript({setItem:(key,value) => {calls.push([key,JSON.parse(value)]); if(calls.length===1) throw Error('quota');}}, 'key', Array.from({length:4},(_,i)=>({role:'user',text:String(i)})));
    assert.equal(calls.length,2);
    assert.deepEqual(calls[1][1].map(x=>x.text),['2','3']);
    let attempts=0;
    assert.doesNotThrow(()=>api.saveTranscript({setItem:()=>{attempts++; throw Error('disabled');}},'key',items));
    assert.equal(attempts,2);
});

test('widget refresh shape requires a widget object and type', () => {
    for (const value of [null, {}, {kind:'chart',widget:{type:'bar'}}, {kind:'widget'}, {kind:'widget',widget:[]}, {kind:'widget',widget:{}}, {kind:'widget',widget:{type:3}}]) assert.equal(api.validWidgetDisplay(value), false);
    assert.equal(api.validWidgetDisplay(display), true);
});
function nodes(tree, predicate) {
    if (!tree || typeof tree !== 'object') return [];
    return [...(predicate(tree) ? [tree] : []), ...tree.children.flatMap(child=>nodes(child,predicate))];
}
for (const status of [403,404,500]) {
    test(`refresh ${status} handles stale payload and preserves a mounted live region`, async () => {
        const h = harness(async()=>({ok:false,status}));
        const tree = h.WidgetCard({display,endpoint:'/refresh',onChange:d=>h.changes.push(d)});
        const regions = nodes(tree, n=>n.props['aria-live']==='polite');
        assert.equal(regions.length,1);
        await h.effects[0]();
        await new Promise(resolve=>setImmediate(resolve));
        assert.equal(h.changes.length,status===500 ? 0 : 1);
        if(status!==500) {
            assert.equal(h.changes[0].widget,undefined);
            assert.equal(h.changes[0].unavailable,true);
            assert.ok(!JSON.stringify(api.storageTranscript([{role:'event',display:h.changes[0]}])).includes('secret'));
        }
    });
}
test('restored widget refetches on mount with saved filter values', async()=>{
    let posted;
    const h=harness(async(_,options)=>{posted=JSON.parse(options.body);return {ok:true,json:async()=>({display})};});
    h.WidgetCard({display:api.storageTranscript(items)[0].results[0].display, endpoint:'/refresh',onChange:d=>h.changes.push(d)});
    h.effects[0]();
    await new Promise(resolve=>setImmediate(resolve));
    assert.deepEqual(posted,{tool:'widget_sales',input:{period:'week'}});
    assert.equal(h.changes[0].widget.data.secret,42);
});
test('malformed refresh cannot replace the widget',async()=>{
    const h=harness(async()=>({ok:true,json:async()=>({display:{kind:'widget'}})}));
    h.WidgetCard({display,endpoint:'/refresh',onChange:d=>h.changes.push(d)});
    h.effects[0]();
    await new Promise(resolve=>setImmediate(resolve));
    assert.equal(h.changes.length,0);
    assert.ok(h.states.includes(0));
});
test('generated chart region references its not-live-data note',()=>{
    const tree=api.GeneratedChartCard({display:{kind:'chart',chart:{labels:[],datasets:[]}}});
    const region=nodes(tree,n=>n.props.role==='region')[0];
    assert.equal(region.props['aria-describedby'],'note-id');
    assert.equal(nodes(tree,n=>n.props.id==='note-id')[0].children[0],'asaka.assistant.generatedChart');
});

test('every resource page renders its header and footer widgets', () => {
    for (const name of ['ResourceIndex', 'ResourceView', 'ResourceCreate', 'ResourceEdit']) {
        const page = readFileSync(new URL(`../../stubs/pages/Admin/${name}.tsx`, import.meta.url), 'utf8');
        for (const slot of ['header', 'footer']) {
            assert.match(page, new RegExp(`<WidgetRenderer widgets=\\{${slot}_?widgets\\}`, 'i'), `${name} ${slot}`);
        }
    }
});

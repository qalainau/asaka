import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import test from 'node:test';

const source = readFileSync(new URL('../../stubs/components/AssistantChat.tsx', import.meta.url), 'utf8');
const urlBody = source.slice(source.indexOf('function safeURL('), source.indexOf('\nconst neutral'))
    .replace('url?: string', 'url').replace(': string | undefined', '');
const safeURL = new Function('window', `${urlBody}; return safeURL;`)({ location: { origin: 'https://admin.example' } });

test('links accept only local paths, including after browser URL normalization', () => {
    for (const value of ['https://evil.example', 'https://admin.example/path', '//evil.example', '/\\evil.example', '/\t/evil.example', 'javascript:alert(1)', 'orders/1']) {
        assert.equal(safeURL(value), undefined, value);
    }
    assert.equal(new URL(safeURL('/admin/docs/1'), 'https://admin.example').pathname, '/admin/docs/1');
});

const confirmBody = source.slice(source.indexOf('    const confirm = async'), source.indexOf('    const event ='))
    .replace('key: string, display: Display', 'key, display').replace(/ as Failure/g, '').replace(/ as Item/g, '');
function harness(request) {
    const tokens = { current: new Map([['0:0', 'token']]) };
    const cards = [];
    const failures = [];
    const confirm = new Function('tokens', 'locked', 'setBusy', 'setFailure', 'setCard', 'setItems', 'request', 'alive', 'failed', 'withoutTokens', 'config', 'setCardFailures',
        `${confirmBody}; return confirm;`)(tokens, {current: false}, () => {}, () => {}, (...args) => cards.push(args), () => {}, request, {current: true}, () => {}, x => x, {confirm_endpoint: '/confirm'}, update => {
            failures.push(typeof update === 'function' ? update({}) : update);
        });
    return { tokens, cards, failures, confirm };
}
test('confirmation retains its token while pending and consumes it on 200', async () => {
    let resolve;
    const h = harness(() => new Promise(done => { resolve = done; }));
    const pending = h.confirm('0:0', {});
    assert.equal(h.tokens.current.get('0:0'), 'token');
    resolve({item: {role: 'event', ok: true}});
    await pending;
    assert.equal(h.tokens.current.has('0:0'), false);
    assert.equal(h.cards.at(-1)[1], 'done');
});
for (const error of [{status: 429}, new TypeError('network failed')]) {
    test(`confirmation can be retried after ${error.status ?? 'network error'}`, async () => {
        const h = harness(async () => {throw error;});
        await h.confirm('0:0', {});
        assert.equal(h.tokens.current.get('0:0'), 'token');
        assert.equal(h.cards.at(-1)[1], undefined);
        assert.ok(h.failures.some(value => value['0:0']), 'error belongs to its card');
    });
}
test('confirmation labels include the explicit row id', () => {
    assert.match(source, /#\$\{valueText\(row\.id\)\}/);
});
test('confirmation posts large ids using the lossless input JSON', async () => {
    let posted;
    const h = harness(async (_, body) => {posted = body; return {item: {role: 'event', ok: true}};});
    await h.confirm('0:0', {input: {ids: [9007199254740992]}, input_json: '{"ids":[9007199254740993]}'});
    assert.equal(typeof posted, 'string');
    assert.ok(posted.includes('"ids":[9007199254740993]'));
});

test('already used confirmation stays neutral', async () => {
    const h = harness(async () => ({item: {role: 'event', ok: false, status: 'already_used'}}));
    await h.confirm('0:0', {});
    assert.equal(h.cards.at(-1)[1], 'already_used');
    assert.match(source, /item.status === 'already_used'/);
});

test('model error events remain in the transcript and use the failure card', () => {
    assert.match(source, /item.role === 'event' \? \(\s*<Fragment[^>]*>\s*\{event\(item,/);
    const event = source.slice(source.indexOf('    const event ='), source.indexOf('    const renderDisplay'));
    assert.match(event, /item.ok \|\| cancelled \? neutral : danger/);
    assert.match(event, /item.text/);
});

const pollBody = source.slice(source.indexOf('function shouldPoll('), source.indexOf('\nfunction pageInput('))
    .replace('status?: string', 'status').replace(': boolean', '');
const shouldPoll = new Function(`${pollBody}; return shouldPoll;`)();
test('only queued and running actions keep polling', () => {
    for (const status of ['queued', 'running']) assert.equal(shouldPoll(status), true);
    for (const status of ['done', 'failed', 'cancelled', 'unknown', undefined]) assert.equal(shouldPoll(status), false);
});
const pageBody = source.slice(source.indexOf('function pageInput('), source.indexOf('\ntype Run ='))
    .replace('input: Record<string, unknown> = {}', 'input = {}')
    .replace('page: number', 'page').replace('search?: string', 'search')
    .replace('): Record<string, unknown>', ')').replace('next: Record<string, unknown>', 'next');
const pageInput = new Function(`${pageBody}; return pageInput;`)();
test('paging preserves filters, sorting and search without mutating transcript input', () => {
    const input = {search: 'open', filters: {status: 'active'}, sort: 'name', dir: 'desc', per_page: 5, cursor: 'old', pagination: 'cursor'};
    const next = pageInput(input, 2);
    assert.deepEqual(next, {search: 'open', filters: {status: 'active'}, sort: 'name', dir: 'desc', per_page: 5, pagination: 'page', page: 2});
    assert.equal(input.cursor, 'old');
    assert.equal(input.pagination, 'cursor');
    assert.equal(input.page, undefined);
});
test('search resets to the first page and allows clearing the query', () => {
    assert.deepEqual(pageInput({search: 'old', cursor: 'old'}, 1, 'new'), {search: 'new', page: 1, pagination: 'page'});
    assert.equal(pageInput({search: 'old'}, 1, '').search, '');
    assert.equal(pageInput({}, 0).page, 1);
});
test('polling waits two seconds, aborts requests and clears the timer on unmount', () => {
    const card = source.slice(source.indexOf('function RunCard('), source.indexOf('function TableCard('));
    assert.match(card, /if \(shouldPoll\(data.run.status\)\) timer = setTimeout\(poll, 2000\)/);
    assert.match(card, /return \(\) => \{\s*abort\.abort\(\);\s*clearTimeout\(timer\);\s*\}/);
});
test('queued confirmations render the event run display', () => {
    assert.match(source, /item.display && renderDisplay\(item.display,/);
});

const runCard = source.slice(source.indexOf('function RunCard('), source.indexOf('function TableCard('));
const pollEffect = runCard.slice(runCard.indexOf('    useEffect(() => {') + '    useEffect(() => {'.length, runCard.indexOf('    }, [url, retry, active]);'))
    .replace('let timer: ReturnType<typeof setTimeout>;', 'let timer;');
function pollingHarness(request, active = true) {
    const timers = new Map();
    const runs = [];
    const errors = [];
    const controller = {current: null};
    let id = 0;
    const cleanup = new Function('active', 'url', 'controller', 'fetch', 'setRun', 'setError', 'shouldPoll', 'setTimeout', 'clearTimeout', 'asakaHeaders', pollEffect)(
        active, '/admin/action-runs/run', controller, request, run => runs.push(run), error => errors.push(error), shouldPoll,
        (callback, delay) => { assert.equal(delay, 2000); timers.set(++id, callback); return id; },
        timer => timers.delete(timer), () => ({Accept: 'application/json'}),
    );
    const tick = async () => {
        const entry = timers.entries().next().value;
        assert.ok(entry, 'a poll was scheduled');
        timers.delete(entry[0]);
        await entry[1]();
    };
    return {timers, runs, errors, controller, cleanup, tick};
}
for (const status of ['done', 'failed', 'cancelled', 'unknown']) {
    test(`polling stops after receiving ${status}`, async () => {
        const h = pollingHarness(async () => ({ok: true, json: async () => ({run: {status}})}));
        await h.tick();
        assert.equal(h.runs.at(-1).status, status);
        assert.equal(h.timers.size, 0);
        h.cleanup();
    });
}
test('running polls schedule one delayed request, and unmount clears it', async () => {
    const h = pollingHarness(async () => ({ok: true, json: async () => ({run: {status: 'running'}})}));
    await h.tick();
    assert.equal(h.timers.size, 1);
    h.cleanup();
    assert.equal(h.timers.size, 0);
    assert.equal(h.controller.current.signal.aborted, true);
});
test('unmount aborts an in-flight poll without updating the card', async () => {
    let resolve;
    const h = pollingHarness(() => new Promise(done => {resolve = done;}));
    const pending = h.tick();
    h.cleanup();
    resolve({ok: true, json: async () => ({run: {status: 'running'}})});
    await pending;
    assert.equal(h.runs.length, 0);
    assert.equal(h.timers.size, 0);
});
for (const request of [async () => {throw new TypeError('network');}, async () => ({ok: false, status: 429})]) {
    test('poll errors pause requests until a delayed retry', async () => {
        const h = pollingHarness(request);
        await h.tick();
        assert.equal(h.errors.at(-1), true);
        assert.equal(h.timers.size, 0);
        h.cleanup();
    });
}
test('terminal initial state schedules no poll', () => {
    const h = pollingHarness(() => assert.fail('unexpected poll'), false);
    assert.equal(h.timers.size, 0);
});

const tokenBody = source.slice(source.indexOf('function withoutTokens'), source.indexOf('\n// Displays stay'))
    .replace('withoutTokens<T>(value: T): T', 'withoutTokens(value)').replace(/ as T/g, '');
const transcriptBody = source.slice(source.indexOf('function modelTranscript'), source.indexOf('\nfunction mergeTurn'))
    .replace('items: Item[]', 'items').replace('): Item[]', ')').replace(/ as Item\[\]/g, '');
const modelTranscript = new Function(`${tokenBody}\n${transcriptBody}; return modelTranscript;`)();
test('transcript strips result displays while local transcript retains live and generated widgets', () => {
    const items = [
        {role: 'tool', results: [{id: 'live', name: 'widget_pivot', content: '{"shown":"pivot"}', display: {kind: 'widget', widget: {data: 'PRIVATE_WIDGET'}, values: {period: 'week'}}}]},
        {role: 'tool', results: [{id: 'chart', name: 'show_chart', content: '{"shown":"chart"}', display: {kind: 'chart', generated: true, chart: {labels: ['One'], datasets: []}}}]},
        {role: 'assistant', tool_calls: [{input: {confirmation: 'SECRET', period: 'week'}}]},
        {role: 'event', display: {kind: 'run', confirmation: 'SECRET'}, text: 'Started'},
    ];
    const copy = JSON.parse(JSON.stringify(items));
    const transcript = modelTranscript(items);
    const json = JSON.stringify(transcript);
    assert.ok(!json.includes('PRIVATE_WIDGET'));
    assert.equal(transcript[0].results[0].display, undefined);
    assert.equal(transcript[3].display.kind, 'run');
    assert.ok(!json.includes('SECRET'));
    assert.equal(transcript[0].results[0].content, '{"shown":"pivot"}');
    assert.equal(transcript[2].tool_calls[0].input.period, 'week');
    assert.deepEqual(items, copy);
});

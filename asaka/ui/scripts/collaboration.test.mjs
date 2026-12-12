import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { transformWithOxc } from 'vite';

const source = readFileSync(new URL('../../stubs/components/Collaboration.tsx', import.meta.url), 'utf8');
const { code } = await transformWithOxc(source, 'Collaboration.tsx', {
    jsx: { runtime: 'classic', pragma: 'element', pragmaFrag: 'Fragment' },
});

const start = code.indexOf('export function tokenizeCollabText(');
const end = code.indexOf('export function usePresenceWatcher(');
const mergeModule = code
    .slice(start, end)
    .replace(/export function /g, 'function ');

const { merge3CollabText, tokenizeCollabText } = new Function(
    `${mergeModule}; return { merge3CollabText, tokenizeCollabText };`,
)();

test('HTML tags and entities stay atomic tokens during tokenization', () => {
    const tokens = tokenizeCollabText('<p>Hello <strong>world</strong>&nbsp;!</p>', true);
    assert.ok(tokens.includes('<p>'));
    assert.ok(tokens.includes('<strong>'));
    assert.ok(tokens.includes('</strong>'));
    assert.ok(tokens.includes('&nbsp;'));
    assert.ok(tokens.includes('</p>'));
});

test('concurrent rich-text edits in separate paragraphs merge cleanly without breaking HTML', () => {
    const base = '<p>Delivery: Friday</p><p>Notes: standard packing</p>';
    const alice = '<p>Delivery: Monday AM</p><p>Notes: standard packing</p>';
    const bob = '<p>Delivery: Friday</p><p>Notes: fragile crate packing</p>';
    const merged = merge3CollabText(base, alice, bob, true);
    assert.equal(merged, '<p>Delivery: Monday AM</p><p>Notes: fragile crate packing</p>');
});

test('concurrent Japanese CJK edits inside the same paragraph preserve both changes and outer tags', () => {
    const base = '<p>納期: 12月15日 / 担当: 田中</p>';
    const alice = '<p>納期: 12月20日 / 担当: 田中</p>';
    const bob = '<p>納期: 12月15日 / 担当: 佐藤</p>';
    const merged = merge3CollabText(base, alice, bob, true);
    assert.equal(merged, '<p>納期: 12月20日 / 担当: 佐藤</p>');
});

test('identical concurrent edits deduplicate cleanly', () => {
    const base = 'Status: draft';
    const both = 'Status: approved';
    assert.equal(merge3CollabText(base, both, both, false), 'Status: approved');
});

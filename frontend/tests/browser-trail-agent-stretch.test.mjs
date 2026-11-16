import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// The Markdown parser's entity decoder makes one element when loaded; these rows decode no entities.
globalThis.document ??= { createElement: () => ({ innerHTML: '', textContent: '' }) };
const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/browser/browserTrailEntries.ts', import.meta.url)), formats: ['es'], fileName: 't' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { trailEntries } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const at = (minute) => `2026-11-15T10:${String(minute).padStart(2, '0')}:00Z`;
const visit = (id, minute, agent) => ({ id, url: `https://${id}.example/`, title: id, observed_at: at(minute),
  ...(agent ? { standing_agent_id: 'agent:prime:main', operation_id: agent } : {}) });
const names = (id) => (id === 'agent:prime:main' ? 'prime' : undefined);

test('one agent operation\'s unbroken visits fold into one agent row that keeps each visit', () => {
  // Oldest first, as the host sends history: a person's visit, three by operation op-1, a person's, two by op-2.
  const history = [visit('a', 1), visit('b', 2, 'op-1'), visit('c', 3, 'op-1'), visit('d', 4, 'op-1'), visit('e', 5), visit('f', 6, 'op-2'), visit('g', 7, 'op-2')];
  const rows = trailEntries({ history, url: 'https://e.example/' }, null, names);
  assert.deepEqual(rows.map((row) => [row.kind, row.title]), [
    ['agent', 'prime browsed 2 pages'], ['page', 'e'], ['agent', 'prime browsed 3 pages'], ['page', 'a'],
  ]);
  assert.deepEqual(rows[2].pages.map((page) => page.title), ['d', 'c', 'b']);
  assert.equal(rows[2].meta.startsWith('b.example'), true);
  assert.equal(rows[1].active, true);
});

test('a visit saved without an agent is a person\'s page, and an unnamed agent is "An agent"', () => {
  const rows = trailEntries({ history: [visit('a', 1), { ...visit('b', 2), standing_agent_id: 'agent:other', operation_id: 'op-9' }], url: '' }, null, names);
  assert.deepEqual(rows.map((row) => [row.kind, row.title]), [['agent', 'An agent browsed 1 page'], ['page', 'a']]);
});

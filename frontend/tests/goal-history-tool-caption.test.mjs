import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultFacts.ts', import.meta.url)),
    formats: ['es'], fileName: 'tool-result-facts' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output)
  .find((item) => item.type === 'chunk' && item.isEntry);
const { describeToolResult } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const describe = (reply) => describeToolResult('goals', JSON.stringify({ action: 'read', view: 'detail' }), JSON.stringify(reply)).text;
const page = {
  projection: 'detail', owner_revision: 59, goals: [],
  history: { mode: 'records', goal_id: '26c1540af01f996de6a4e323aac0707f', goal_revision: 5,
    goal_state: 'completed', section: 'completion_accounting', complete: false, next_cursor: 'next-page',
    records: [{ section: 'completion_accounting', record_id: 'dd770eb71854583eade2cc414ae6215e',
      total_bytes: 22411, sha256: '3a4d9b52b41d2f090a017e188699b434cc7963fa6c3a778ae30c76dcb9534c0e',
      fragment: { offset_bytes: 0, returned_bytes: 6505, next_offset: 6505, complete: false, text: 'fragment' } }] },
};

test('Source72 accounting pages describe retained fragments despite empty outer goal list', () => {
  const first = describe(page);
  assert.equal(first, 'Read completion accounting history · 1 record fragment · bytes 0→6505 of 22411 · goal completed · revision 5 · more history');
  const next = structuredClone(page);
  Object.assign(next.history.records[0].fragment, { offset_bytes: 6505, returned_bytes: 6451, next_offset: 12956 });
  assert.match(describe(next), /bytes 6505→12956 of 22411/);
  assert.doesNotMatch(describe(next), /Read 0 goals|history complete|record complete/);
});

test('complete specification record does not imply complete history section', () => {
  const spec = structuredClone(page);
  spec.history.section = 'specifications';
  spec.history.records = [{ section: 'specifications', record_id: '5', total_bytes: 1371, json: { objective: 'retained scope' } }];
  assert.equal(describe(spec), 'Read specifications history · 1 record · goal completed · revision 5 · more history');
  delete spec.history.next_cursor;
  spec.history.complete = true;
  assert.match(describe(spec), /history complete$/);
});

test('catalog and unavailable modes explicitly report that no history was read', () => {
  const catalog = { goals: [], next_cursor: 'more-selections', history: { mode: 'catalog', records: [],
    catalog: [{ goal_id: 'a', revision: 5, state: 'completed' }] } };
  assert.equal(describe(catalog), 'Listed 1 goal selection · no history read');
  assert.equal(describe({ goals: [], history: { mode: 'unavailable', records: [] } }), 'Goal unavailable · no history read');
});

test('changed final fragment and empty section keep record and history completion distinct', () => {
  const final = structuredClone(page);
  Object.assign(final.history.records[0], { record_changed: true });
  Object.assign(final.history.records[0].fragment, { offset_bytes: 0, next_offset: 22411, complete: true });
  assert.match(describe(final), /changed record restarted · record complete/);
  assert.doesNotMatch(describe(final), /history complete/);
  final.history.records = [];
  final.history.complete = true;
  delete final.history.next_cursor;
  assert.equal(describe(final), 'Read completion accounting history · 0 records · goal completed · revision 5 · history complete');
});

test('current and legacy detailed read captions retain their existing summaries', () => {
  assert.equal(describe({ projection: 'current', goals: [{ state: 'stopped', progress: [{ summary: 'retained update' }] }] }),
    'Read 1 goal · stopped · progress: retained update');
  assert.equal(describe({ goals: [{ state: 'active', progress: [] }, { state: 'paused', progress: [] }] }),
    'Read 2 goals · 1 active, 1 paused');
  assert.equal(describe({ goals: [] }), 'Read 0 goals');
});

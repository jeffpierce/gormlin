import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/pendingInboxRender.tsx', import.meta.url)), formats: ['es'], fileName: 'pending-inbox' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderPendingBatch } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'))
  .catch((cause) => { throw new Error(`Pending inbox render fixture: ${cause.message}`); });
// Actual Source87 accepted human+child identities, same next-turn delivery batch.
const chips = [{ item_id: '59cdd1fe-7fef-49c6-b600-dc68b99f357a', origin: 'operator', text: 'RESUME87_HUMAN' },
  { item_id: 'd50549eac4d4688f21a3233a54fd2b28', origin: 'agent', text: 'RESUME87_CHILD 2026-10-18T11:10:58.0243858Z' }]
  .map(({ text, ...item }) => ({ held: false, item: { ...item, conversation_id: 'cacf621f438b4ac30af130eb8e5a8fa7',
    content: { blocks: [{ type: 'text', text }] }, state: 'preparing', revision: 2, created_at: '2026-10-18T11:12:00Z' } }));

// Queued is the word of a message that can still be taken back (the summary of
// its menu). A batch the host has taken for a turn (preparing) is sent: no word
// at all (gormlin_bugs:653, Jeff counted ten seconds of a Queued Esc could not undo).
const passiveQueued = (html) => (html.match(/>Queued<\/span>(?!<\/summary>)/g) ?? []).length;

test('one accepted human+child batch shows no Queued word and retains differing or actionable item states', () => {
  const before = structuredClone(chips);
  const html = renderPendingBatch(chips);
  assert.equal(passiveQueued(html), 0);
  assert.doesNotMatch(html, />Queued</);
  assert.doesNotMatch(html, /Sending|Delivery uncertain/);
  for (const chip of chips) assert.equal((html.match(new RegExp(`data-inbox-item="${chip.item.item_id}"`, 'g')) ?? []).length, 1);
  assert.equal((html.match(/>RESUME87_HUMAN</g) ?? []).length, 1);
  assert.equal((html.match(/>RESUME87_CHILD /g) ?? []).length, 1);
  assert.deepEqual(chips, before, 'presentation does not remove or mutate the actual inbox items');
  const mixed = renderPendingBatch([chips[0], { ...chips[1], item: { ...chips[1].item, state: 'pending' } }]);
  assert.equal(passiveQueued(mixed), 0);
  assert.equal((mixed.match(/>Queued</g) ?? []).length, 1, 'only the item that can still be taken back says Queued');
  assert.match(mixed, />Queued<\/span><\/summary>/); assert.match(mixed, />Edit<\/button>/); assert.match(mixed, />Remove<\/button>/);
  // A failed send is the item's own failure: its row says so and offers Retry, not the old host-check button.
  const errors = renderPendingBatch(chips.map((chip) => ({ ...chip, error: `Unconfirmed ${chip.item.item_id}`, retryable: true, item: { ...chip.item, state: 'pending' } })));
  assert.equal((errors.match(/>Send failed<\/span><\/summary>/g) ?? []).length, 2);
  assert.equal((errors.match(/>Retry<\/button>/g) ?? []).length, 2);
  assert.doesNotMatch(errors, /Check saved submission/);
  for (const chip of chips) assert.match(errors, new RegExp(`role="alert">Unconfirmed ${chip.item.item_id}<`));
  const pending = renderPendingBatch(chips.map((chip) => ({ ...chip, item: { ...chip.item, state: 'pending' } })));
  assert.equal((pending.match(/>Queued<\/span><\/summary>/g) ?? []).length, 2);
  assert.equal((pending.match(/>Edit<\/button>/g) ?? []).length, 2);
  assert.equal((pending.match(/>Remove<\/button>/g) ?? []).length, 2);
});

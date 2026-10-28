import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/reviewFeedbackPresentation.tsx', import.meta.url)), formats: ['es'], fileName: 'review-feedback' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { reviewFeedbackText, reviewFeedbackContent, inboxInputRows, contentRows, inboxSegment, workingResponseContent, responseRows, entryRows, appendInboxFrame, renderPending } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const payload = { schema_version: 'gormlin.review.run-feedback-input.v1', review_id: 'review', review_revision: 2, review_digest: 'review-digest',
  source_set: { run_id: 'run', snapshot_id: 'snapshot', source_set_id: 'whole-set', catalog_revision: 9, digest: 'set-digest' }, feedback: 'Keep both repository changes together.' };
const item = { item_id: 'canonical-inbox', conversation_id: 'prime-conversation', origin: 'operator', source_ref: 'review feedback',
  content: { blocks: [{ type: 'text', text: JSON.stringify(payload) }] }, state: 'delivered', boundary: 'tool_round', revision: 1, created_at: '2026-10-18T16:00:00Z',
  provenance: { kind: 'automated', producer_kind: 'review.feedback', producer_resource_id: 'review-action-task', work_origin_id: 'canonical-inbox', standing_agent_id: 'prime', conversation_id: 'prime-conversation' } };
const texts = (rows) => rows.flatMap((row) => row.segments.flatMap((segment) => segment.kind === 'input-item' ? segment.segments.map((part) => part.text) : [segment.text])).filter((text) => text !== undefined);

test('host-qualified aggregate feedback shows its actual text once live, cold and in mixed inbox batches', () => {
  const before = structuredClone(item);
  assert.equal(reviewFeedbackText(item), payload.feedback);
  assert.deepEqual(texts(inboxInputRows([item], item.content, contentRows)), [payload.feedback]);
  const live = []; appendInboxFrame(live, item);
  assert.deepEqual(texts(live), [payload.feedback]); assert.deepEqual(live[0].segments[0].itemIDs, [item.item_id]);
  const human = { item_id: 'human-item', origin: 'operator', content: { blocks: [{ type: 'text', text: 'A separate human message.' }] } };
  const batch = inboxInputRows([human, item], null, contentRows);
  assert.deepEqual(batch[0].inboxItemIDs, [human.item_id, item.item_id]);
  assert.deepEqual(texts(batch), ['A separate human message.', payload.feedback]);
  const working = { revision: 1, turns: [{ sequence: 1, role: 'user', content: { blocks: [...human.content.blocks, ...item.content.blocks] }, control_links: [
    { inbox_item_id: human.item_id, inbox_origin: 'operator', inbox_block_start: 0, inbox_block_count: 1 },
    { inbox_item_id: item.item_id, inbox_origin: item.origin, inbox_source_ref: item.source_ref, inbox_provenance: item.provenance, inbox_block_start: 1, inbox_block_count: 1 },
  ] }] };
  const cold = responseRows(workingResponseContent(working));
  assert.deepEqual(texts(cold), ['A separate human message.', payload.feedback]);
  assert.deepEqual(cold[0].segments.map((segment) => segment.itemIDs), [[human.item_id], [item.item_id]]);
  const entry = entryRows([{ message_id: 'accepted', operation_id: 'operation', created_at: item.created_at, inbox_items: [item], input: item.content, outcome: 'completed' }]);
  assert.deepEqual(texts(entry), [payload.feedback]);
  const pending = renderPending({ ...item, state: 'preparing' });
  assert.equal(pending.split(`>${payload.feedback}<`).length - 1, 1); // visible text once; the context-menu copy attribute carries it too assert.doesNotMatch(pending, /source_set|review_digest|review-action-task/);
  assert.deepEqual(item, before);
});

test('human/agent JSON, unqualified producers, unknown shapes and nontext inputs remain verbatim', () => {
  const original = item.content.blocks[0].text;
  const variants = [
    { ...item, provenance: undefined }, { ...item, origin: 'agent' }, { ...item, source_ref: 'ordinary source' },
    { ...item, provenance: { ...item.provenance, kind: 'human' } },
    { ...item, provenance: { ...item.provenance, producer_kind: 'dag.run' } },
    { ...item, provenance: { ...item.provenance, work_origin_id: 'another-item' } },
    { ...item, provenance: { ...item.provenance, producer_resource_id: '' } },
    { ...item, content: { blocks: [{ type: 'text', text: JSON.stringify({ ...payload, unknown: 'preserve' }) }] } },
    { ...item, content: { blocks: [...item.content.blocks, { type: 'image', uri: 'gormlin-artifacts://image', media_type: 'image/png' }] } },
    { ...item, content: { ...item.content, unknown: 'preserve' } },
  ];
  for (const variant of variants) {
    assert.equal(reviewFeedbackText(variant), undefined);
    assert.equal(reviewFeedbackContent(variant), variant.content);
    assert.equal(inboxSegment(variant).text, variant.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n'));
  }
  const human = { ...item, provenance: { kind: 'human' } };
  assert.deepEqual(texts(inboxInputRows([human], human.content, contentRows)), [original]);
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/failedTurnPresentation.tsx', import.meta.url)), formats: ['es'], fileName: 'held-work' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { projectConversationFrames, contentRows, inboxInputRows, renderFailureRows, renderExpandedFailureRows, toolCallStatus } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
// Canonical Source93 successor held before provider dispatch; no human input.
const operation = '45d0e0b8158573d52dbfe495b099533e';
const provenance = { kind: 'automated', producer_kind: 'dag.run', producer_resource_id: 'dd25fc60e754750b03902f9c1c4e2568', work_origin_id: 'bd58c57a2b45e52cf91fe20442259a00' };
const error = { code: 'ERR-POLICY-UNAVAILABLE', message: 'Request settings could not be verified. No provider request was sent.',
  underlying_cause: { source: 'message.policy', type: 'policy_unavailable',
    message: 'ERR-DAG-INVALID: A recorded work successor differs from its committed rollover.' } };
const frame = (schema, payload, sequence) => ({ frame_id: 'held-' + sequence, operation_id: operation, schema_version: schema,
  conversation_sequence: sequence, created_at: '2026-10-18T13:54:33Z', payload });
const frames = [frame('gormlin.message.accepted.v1', { state: 'accepted', input: { blocks: null }, provenance, message_id: 'automated' }, 1),
  frame('gormlin.message.result.v1', { operation_id: operation, receipt_id: 'held-receipt', outcome: 'held', response: null, error }, 2),
  frame('gormlin.message.error.v1', { operation_id: operation, error }, 3)];

test('live/cold held projection keeps exact cause in existing details and omits only empty automated Content', () => {
  const before = structuredClone(frames);
  for (const active of [new Set([operation]), new Set()]) {
    const projected = projectConversationFrames([], structuredClone(frames), active);
    assert.equal(projected.operations[0].state, 'held'); assert.equal(projected.messages.length, 1);
    const call = projected.messages[0].segments[0].toolCall;
    assert.equal(toolCallStatus(call).kind, 'holding');
    assert.equal(call.error.cause.message, error.underlying_cause.message);
    const summary = renderFailureRows(projected.messages);
    assert.doesNotMatch(summary, /blocks|AUTOMATED WORK|ERR-DAG-INVALID/);
    // A transcript written before ERR-POLICY-UNAVAILABLE stopped holding: plain sentence, code only in details.
    assert.match(summary, /The next request was not sent\./); assert.doesNotMatch(summary, /could not be checked|ERR-POLICY-UNAVAILABLE/);
    const detail = renderExpandedFailureRows(projected.messages);
    assert.match(detail, /Technical details/); assert.match(detail, /ERR-DAG-INVALID: A recorded work successor differs from its committed rollover\./);
    assert.match(detail, /message.policy/); assert.match(detail, /policy_unavailable/); assert.match(detail, new RegExp(operation));
  }
  assert.deepEqual(frames, before);
  for (const blocks of [null, []]) {
    for (const batch of [undefined, null, []]) assert.deepEqual(inboxInputRows(batch, { blocks }, contentRows, provenance), []);
    assert.equal(inboxInputRows(undefined, { blocks }, contentRows, { kind: 'human' }).length, 1);
    assert.equal(inboxInputRows(undefined, { blocks }, contentRows).length, 1);
    assert.equal(inboxInputRows('unknown batch', { blocks }, contentRows, provenance).length, 1);
    assert.equal(inboxInputRows(undefined, { blocks, unknown: 'preserve' }, contentRows, provenance).length, 1);
  }
  const literal = '{"blocks":null}';
  assert.equal(inboxInputRows(undefined, literal, contentRows, provenance)[0].segments[0].text, literal);
  const image = { blocks: [{ type: 'image', uri: 'gormlin-artifacts://actual-image', media_type: 'image/png', filename: 'actual.png', size: 10 }] };
  assert.equal(inboxInputRows(undefined, image, contentRows, provenance)[0].segments[0].kind, 'image');
  const batch = [{ item_id: 'retained-input', origin: 'operator', content: { blocks: [] } }];
  const batched = inboxInputRows(batch, { blocks: null }, contentRows, provenance);
  assert.deepEqual(batched[0].inboxItemIDs, ['retained-input']); assert.equal(batch[0].content.blocks.length, 0);
  assert.equal(inboxInputRows(undefined, { Blocks: null }, contentRows, provenance).length, 1);
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/conversationControllerState.ts', import.meta.url)), formats: ['es'], fileName: 'controller' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { newController, mergeControllerFrames, hydrateController } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const coordinate = { conversation_id: 'parent', standing_agent_id: 'agent', head_id: 'original-head', generation: 3 };
const attachment = { attachment_id: 'view', attachment_revision: 1, conversation_id: 'parent', acknowledged_sequence: 0 };
const text = (text) => ({ blocks: [{ type: 'text', text }] });
const operation = 'interrupted-operation';
const frame = (id, sequence, schema, payload, op = operation) => ({ frame_id: id, conversation_id: 'parent',
  conversation_sequence: sequence, operation_id: op, schema_version: `gormlin.message.${schema}.v1`,
  created_at: '2026-10-17T00:00:00Z', payload });
const accepted = frame('accepted', 1, 'accepted', { state: 'accepted', command_id: 'send', input: text('original request') });
const stream = frame('partial', 2, 'stream', { event_type: 'content.delta', delta: { text: 'saved assistant work' } });
const uncertainty = 'The provider stopped before its final result was received. The work above is kept and the request will not be replayed.';
const image = { type: 'image', uri: `gormlin-objects://sha256/aa/aa/${'a'.repeat(64)}`, media_type: 'image/png', filename: 'saved.png', size: 12 };
const working = { turns: [
  { sequence: 0, role: 'user', content: text('original request') },
  { sequence: 1, role: 'assistant', content: text('saved assistant work') },
  { sequence: 2, role: 'user', content: text('steer while running'), control_links: [{ inbox_item_id: 'steering-input', inbox_delivery_state: 'delivered' }] },
  { sequence: 3, role: 'assistant', content: { blocks: [
    { type: 'tool_use', tool_call: { id: 'saved-tool', name: 'screenshot', arguments: {} } },
    { type: 'tool_result', tool_result: { tool_call_id: 'saved-tool', content: { blocks: [image] } } },
    { type: 'text', text: `\n\n${uncertainty}` },
  ] } },
] };
const failure = { code: 'ERR-STREAM-TERMINAL-LOST', message: 'This reply ended before a final result.',
  underlying_cause: { source: 'conversation.restart', type: 'owner_lost', message: 'The owning process exited.' } };
const result = frame('settlement', 3, 'result', { operation_id: operation, receipt_id: 'crash-receipt', outcome: 'interrupted',
  partial_committed: true, conversation_head_id: 'partial-head', conversation_generation: 4,
  response: text('flat fallback should not replace working turns'), working_turns: working, error: failure });
const controller = () => newController(coordinate, attachment, 'Parent');
const snapshot = (pending_frames) => ({ attachment, transcript: { ...coordinate, head_id: 'partial-head', generation: 4 },
  history: { items: [{ entry_id: 'partial-entry', entries: [{ MessageID: 'saved-message', OperationID: operation, ConversationGeneration: 4, Outcome: 'interrupted',
    Input: text('original request'), Response: text('flat fallback should not replace working turns'), WorkingTurns: working }] }] },
  snapshot_sequence: pending_frames.at(-1).conversation_sequence, pending_frames, dispatches: [] });

function checkRetained(controller) {
  assert.equal(controller.coordinate.head_id, 'partial-head');
  assert.equal(controller.coordinate.generation, 4);
  const rows = controller.messages.filter((row) => row.chronology?.operationId === operation);
  assert.equal(rows.filter((row) => row.role === 'user').length, 1);
  assert.equal(rows.filter((row) => row.segments.some((segment) => segment.kind === 'text' && segment.text.includes('saved assistant work'))).length, 1);
  assert.equal(rows.filter((row) => row.segments.some((segment) => segment.kind === 'text' && segment.text.includes(uncertainty))).length, 1);
  assert.equal(rows.filter((row) => row.segments.some((segment) => segment.kind === 'inbox' && segment.itemIDs.includes('steering-input'))).length, 1);
  const tools = rows.flatMap((row) => row.segments).filter((segment) => segment.kind === 'tool-call').map((segment) => segment.toolCall);
  const completed = tools.filter((tool) => tool.kind === 'live-tool-call');
  assert.equal(completed.length, 1);
  assert.equal(completed[0].status, 'done');
  assert.equal(completed[0].blocks[0].uri, image.uri);
  const terminal = tools.filter((tool) => tool.kind === 'typed-error' || tool.kind === 'outcome');
  assert.equal(terminal.length, 1);
  assert.equal(terminal[0].kind, 'outcome');
  assert.equal(terminal[0].outcome, 'interrupted');
  assert.equal(terminal[0].error.code, failure.code);
  assert.equal(terminal[0].error.cause.type, 'owner_lost');
  assert.equal(terminal[0].error.references.receiptId, 'crash-receipt');
}

test('live committed interruption uses the canonical working result and one terminal cause', () => {
  checkRetained(mergeControllerFrames(controller(), [accepted, stream, result]));
});

test('saved committed outcome also joins an older terminal error without partial-result metadata', () => {
  const legacyResult = { ...result, payload: { ...result.payload, partial_committed: undefined, response: undefined, working_turns: undefined } };
  checkRetained(hydrateController(controller(), snapshot([accepted, stream, legacyResult])));
});

test('reopened committed interruption joins terminal cause once and preserves a distinct uncommitted failure', () => {
  const nextAccepted = frame('next-accepted', 4, 'accepted', { state: 'accepted', command_id: 'next-send', input: text('next request') }, 'next-operation');
  const nextResult = frame('next-failed', 5, 'result', { outcome: 'failed', error: { code: 'ERR-PROVIDER-REJECTED', message: 'turn/start request shape invalid' } }, 'next-operation');
  const reopened = hydrateController(controller(), snapshot([accepted, stream, result, nextAccepted, nextResult]));
  checkRetained(reopened);
  const nextRows = reopened.messages.filter((row) => row.chronology?.operationId === 'next-operation');
  assert.equal(nextRows.filter((row) => row.role === 'user').length, 1);
  assert.equal(nextRows.flatMap((row) => row.segments).filter((segment) => segment.kind === 'tool-call'
    && segment.toolCall.kind === 'typed-error' && segment.toolCall.code === 'ERR-PROVIDER-REJECTED').length, 1);
});

// A finished turn's stream frames leave the page: kept, they ran the chat pane
// out of memory. These check what must survive that: the rows, the coverage the
// page acknowledges, the tool times, and a stopped turn's partial work.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function load(entry) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(entry, import.meta.url)), formats: ['es'], fileName: 'entry' } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { newController, mergeControllerFrames, hydrateController, parkController } = await load('../src/shell/conversationControllerState.ts');
const { mergeJournalPage } = await load('../src/shell/conversationJournalPage.ts');

const coordinate = { conversation_id: 'chat', standing_agent_id: 'agent', head_id: 'head', generation: 1 };
const attachment = { attachment_id: 'view', attachment_revision: 1, conversation_id: 'chat', acknowledged_sequence: 0 };
const at = (sequence) => `2026-12-16T00:00:${String(sequence).padStart(2, '0')}Z`;
const frame = (sequence, schema, payload, op = 'op-1') => ({ frame_id: `${op}-${sequence}`, conversation_id: 'chat',
  conversation_sequence: sequence, operation_id: op, schema_version: `gormlin.message.${schema}.v1`, created_at: at(sequence), payload });
const text = (value) => ({ blocks: [{ type: 'text', text: value }] });
const accepted = (sequence, op) => frame(sequence, 'accepted', { state: 'accepted', command_id: `send-${op}`, input: text('question') }, op);
const chunk = (sequence, value, op) => frame(sequence, 'stream', { event_type: 'content.delta', delta: { text: value } }, op);
const toolStart = (sequence, op) => frame(sequence, 'stream', { event_type: 'tool.started',
  delta: { tool_call_id: 'call', name: 'exec', arguments: { command: 'x'.repeat(5000) } }, tool_event: { tool_call_id: 'call', name: 'exec' } }, op);
const toolEnd = (sequence, op) => frame(sequence, 'stream', { event_type: 'tool.completed',
  delta: { tool_call_id: 'call', result: text('y'.repeat(50000)) }, tool_event: { tool_call_id: 'call' } }, op);
const mark = { history_truncated: { entry_id: 'saved-line', original_bytes: 50000, shown_bytes: 4096 } };
const response = { blocks: [
  { type: 'tool_use', tool_call: { id: 'call', name: 'exec', arguments: {} } },
  { type: 'tool_result', tool_result: { tool_call_id: 'call', content: text('start of the output'), metadata: mark } },
  { type: 'text', text: 'the answer' },
] };
const result = (sequence, op, extra = {}) => frame(sequence, 'result', { operation_id: op ?? 'op-1', outcome: 'completed',
  conversation_head_id: `head-${sequence}`, conversation_generation: sequence, response, ...extra }, op);
const turn = [accepted(1), chunk(2, 'working'), toolStart(3), toolEnd(4), chunk(5, 'the answer')];
const start = () => ({ ...newController(coordinate, attachment, 'Chat'), hydrated: true });
const streams = (item) => item.frameLog.filter((entry) => entry.schema_version === 'gormlin.message.stream.v1');
const toolCalls = (item) => item.messages.flatMap((row) => row.segments).filter((segment) => segment.kind === 'tool-call').map((segment) => segment.toolCall);
const shownText = (item) => item.messages.flatMap((row) => row.segments).filter((segment) => segment.kind === 'text').map((segment) => segment.text).join('|');

test('a running turn keeps its frames and a finished one gives them up', () => {
  const running = mergeControllerFrames(start(), turn);
  assert.equal(streams(running).length, 4);
  const done = mergeControllerFrames(running, [result(6)]);
  assert.equal(done.throughSequence, 6);
  assert.equal(done.stale, null);
  assert.equal(streams(done).length, 2, 'only the two tool times are left');
  assert.ok(JSON.stringify(streams(done)).length < 2000, 'and they carry no input or output');
  assert.match(shownText(done), /the answer/);
  const [call] = toolCalls(done);
  assert.equal(call.startedAt, at(3));
  assert.equal(call.completedAt, at(4));
  assert.deepEqual(call.historyRef, { conversationId: 'chat', entryId: 'saved-line' });
});

test('dropped frames never read as a gap, and one sent again does not stay', () => {
  const done = mergeControllerFrames(mergeControllerFrames(start(), turn), [result(6)]);
  const next = mergeControllerFrames(done, [accepted(7, 'op-2'), chunk(8, 'more', 'op-2')]);
  assert.equal(next.throughSequence, 8);
  assert.equal(next.stale, null);
  const again = mergeControllerFrames(next, [turn[1], turn[3]]);
  assert.equal(streams(again).length, streams(next).length);
  assert.equal(again.throughSequence, 8);
  const scanned = mergeJournalPage(next, [], 4).controller;
  assert.equal(scanned.throughSequence, 8);
  assert.equal(scanned.stale, null);
});

test('a snapshot older than the live frames keeps what the page has covered', () => {
  const live = mergeControllerFrames(mergeControllerFrames(start(), turn), [result(6), accepted(7, 'op-2')]);
  const reply = { attachment, transcript: coordinate, history: { items: [] }, snapshot_sequence: 1, pending_frames: [turn[0]], dispatches: [] };
  const hydrated = hydrateController(live, reply);
  assert.equal(hydrated.throughSequence, 7);
  assert.equal(hydrated.stale, null);
  assert.match(shownText(hydrated), /the answer/);
});

test('a turn that ended without a kept reply still shows its partial work', () => {
  const failed = mergeControllerFrames(mergeControllerFrames(start(), turn), [result(6, 'op-1', { outcome: 'cancelled', response: undefined })]);
  assert.equal(streams(failed).length, 4);
  assert.match(shownText(failed), /working/);
});

test('a parked chat holds no frames or rows', () => {
  const parked = parkController(mergeControllerFrames(start(), turn));
  assert.equal(parked.frameLog.length, 0);
  assert.equal(parked.messages.length, 0);
  assert.equal(parked.hydrated, false);
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';
import { transcriptRevision } from '../src/shell/transcriptRevision.ts';

const built = await build({
  configFile: false, logLevel: 'silent',
  build: { write: false, minify: false, lib: {
    entry: fileURLToPath(new URL('../src/shell/conversationControllerState.ts', import.meta.url)),
    formats: ['es'], fileName: 'conversation-controller',
  } },
});
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { newController, mergeControllerFrames, hydrateController, prependControllerHistory } = await import(
  'data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const coordinate = { conversation_id: 'parent', standing_agent_id: 'agent', head_id: 'head', generation: 0 };
const attachment = { attachment_id: 'view', attachment_revision: 1, endpoint_id: 'endpoint',
  conversation_id: 'parent', acknowledged_sequence: 0, closed: false };
const wake = { frame_id: 'wake-frame', conversation_id: 'parent', conversation_sequence: 1,
  operation_id: 'wake-origin-operation', schema_version: 'gormlin.conversation.work-queued.v1',
  created_at: '2026-09-19T06:00:00Z', payload: { input: { blocks: [{ type: 'text', text: 'queued input' }] } } };
const accepted = { frame_id: 'provider-frame', conversation_id: 'parent', conversation_sequence: 2,
  operation_id: 'provider-operation', schema_version: 'gormlin.message.accepted.v1',
  created_at: '2026-09-19T06:00:01Z', payload: { state: 'accepted', command_id: 'send',
    selected_binding: { model_binding_id: 'binding' }, input: { blocks: [{ type: 'text', text: 'actual request' }] } } };

test('wake advances delivery ordering without creating a provider operation on live replay', () => {
  const controller = newController(coordinate, attachment, 'Parent', 'binding');
  const queued = mergeControllerFrames(controller, [wake]);
  assert.equal(queued.throughSequence, 1);
  assert.equal(queued.frameLog[0].frame_id, 'wake-frame');
  assert.deepEqual(queued.operations, []);
  assert.deepEqual(queued.messages, []);
  const withProvider = mergeControllerFrames(queued, [accepted, wake]);
  assert.equal(withProvider.throughSequence, 2);
  assert.equal(withProvider.frameLog.length, 2);
  assert.equal(withProvider.operations.length, 1);
  assert.equal(withProvider.operations[0].operationId, 'provider-operation');
  assert.equal(withProvider.stale, null);
});

test('empty and repeated frame replies keep controller and transcript identity; a real stream change bumps it', () => {
  const base = newController(coordinate, attachment, 'Parent', 'binding');
  const empty = mergeControllerFrames(base, []);
  assert.strictEqual(empty, base);
  const emptyRevision = transcriptRevision(empty.messages);
  assert.equal(transcriptRevision(mergeControllerFrames(empty, []).messages), emptyRevision);

  const acceptedState = mergeControllerFrames(base, [wake, accepted]);
  const beforeDuplicate = transcriptRevision(acceptedState.messages);
  const duplicate = mergeControllerFrames(acceptedState, [{ ...wake }, { ...accepted }]);
  assert.strictEqual(duplicate, acceptedState);
  assert.strictEqual(duplicate.messages, acceptedState.messages);
  assert.equal(transcriptRevision(duplicate.messages), beforeDuplicate);

  const delta = { frame_id: 'stream-frame', conversation_id: 'parent', conversation_sequence: 3,
    operation_id: 'provider-operation', schema_version: 'gormlin.message.stream.v1',
    payload: { event_type: 'content.delta', delta: { text: 'new reply text' } } };
  const streamed = mergeControllerFrames(acceptedState, [delta]);
  assert.notStrictEqual(streamed.messages, acceptedState.messages);
  assert.notEqual(transcriptRevision(streamed.messages), beforeDuplicate);
});

test('reopened queue-only hydration retains the frame and does not invent a held turn', () => {
  const controller = hydrateController(newController(coordinate, attachment, 'Parent', 'binding'), {
    attachment, transcript: coordinate, history: { items: [] }, snapshot_sequence: 1,
    model_choice: { conversation_id: 'parent', route_model: null, effort: '', revision: 0, source: 'none' },
    pending_frames: [wake], dispatches: [], legacy_transcript_coverage: false,
  });
  assert.equal(controller.throughSequence, 1);
  assert.equal(controller.frameLog[0].frame_id, 'wake-frame');
  assert.deepEqual(controller.operations, []);
  assert.deepEqual(controller.messages, []);
  assert.deepEqual(controller.coordinate, coordinate);
});

test('child result preserves delivery coverage without inventing a parent provider turn', () => {
  const result = { ...wake, frame_id: 'child-result-frame', conversation_sequence: 2,
    schema_version: 'gormlin.conversation.child-result.v1',
    payload: { observation: { outcome: 'completed', response: { blocks: [{ type: 'text', text: 'child reply' }] } } } };
  const live = mergeControllerFrames(newController(coordinate, attachment, 'Parent', 'binding'), [wake, result]);
  assert.equal(live.throughSequence, 2);
  assert.equal(live.frameLog.length, 2);
  assert.deepEqual(live.operations, []);
  assert.deepEqual(live.messages, []);
  const reopened = hydrateController(newController(coordinate, attachment, 'Parent', 'binding'), {
    attachment, transcript: coordinate, history: { items: [] }, snapshot_sequence: 2,
    model_choice: { conversation_id: 'parent', route_model: null, effort: '', revision: 0, source: 'none' },
    pending_frames: [wake, result], dispatches: [], legacy_transcript_coverage: false,
  });
  assert.deepEqual(reopened.operations, []);
  assert.deepEqual(reopened.messages, []);
  assert.equal(reopened.throughSequence, 2);
  assert.deepEqual(reopened.coordinate, coordinate);
});

test('cancelled partial result preserves cancellation and advances the saved head', () => {
  const controller = newController(coordinate, attachment, 'Parent', 'binding');
  const partial = { frame_id: 'cancel-partial', conversation_id: 'parent', conversation_sequence: 3,
    operation_id: 'provider-operation', schema_version: 'gormlin.message.stream.v1',
    payload: { event_type: 'content.delta', delta: { text: 'partial reply' } } };
  const result = { frame_id: 'cancel-result', conversation_id: 'parent', conversation_sequence: 4,
    operation_id: 'provider-operation', schema_version: 'gormlin.message.result.v1',
    payload: { outcome: 'cancelled', partial_committed: true, response: { blocks: [{ type: 'text', text: 'partial reply' }] },
      conversation_head_id: 'committed-head', conversation_generation: 2,
      error: { code: 'ERR-CANCELLED', message: 'Cancelled by operator.' } } };
  const cancelled = mergeControllerFrames(controller, [wake, accepted, partial, result]);
  assert.equal(cancelled.coordinate.head_id, 'committed-head');
  assert.equal(cancelled.coordinate.generation, 2);
  assert.equal(cancelled.operations[0].state, 'cancelled');
  assert.match(JSON.stringify(cancelled.messages), /partial reply/);
  assert.match(JSON.stringify(cancelled.messages), /ERR-CANCELLED/);
});

test('hydration joins committed cancellation evidence to its saved entry and ages an older failed turn', () => {
  const failedAccepted = { frame_id: 'failed-accepted', conversation_id: 'parent', conversation_sequence: 8,
    operation_id: 'failed-operation', schema_version: 'gormlin.message.accepted.v1', created_at: '2026-10-15T00:26:00Z',
    payload: { state: 'accepted', command_id: 'failed-send', expected_conversation_generation: 2,
      input: { blocks: [{ type: 'text', text: 'older failed prompt' }] } } };
  const failedResult = { frame_id: 'failed-result', conversation_id: 'parent', conversation_sequence: 9,
    operation_id: 'failed-operation', schema_version: 'gormlin.message.result.v1', created_at: '2026-10-15T00:26:01Z',
    payload: { outcome: 'failed', error: { code: 'ERR-PROVIDER-REJECTED', message: 'rejected' } } };
  const cancelledResult = { frame_id: 'cancel-result', conversation_id: 'parent', conversation_sequence: 10,
    operation_id: 'cancel-operation', schema_version: 'gormlin.message.result.v1', created_at: '2026-10-15T00:25:00Z',
    payload: { outcome: 'cancelled', partial_committed: true, conversation_generation: 3,
      conversation_head_id: 'partial-head', error: { code: 'ERR-CANCELLED', message: 'Cancelled by operator.' } } };
  const restored = hydrateController(newController(coordinate, attachment, 'Parent'), {
    attachment, transcript: { ...coordinate, head_id: 'latest-head', generation: 4 }, history: { items: [
      { entry_id: 'partial', entries: [{ MessageID: 'partial-entry', OperationID: 'cancel-operation', ConversationGeneration: 3,
        CreatedAt: '2026-10-15T00:25:00Z', Outcome: 'completed',
        Input: { blocks: [{ type: 'text', text: 'cancelled prompt' }] },
        Response: { blocks: [{ type: 'text', text: 'saved partial answer' }] } }] },
      { entry_id: 'latest', entries: [{ MessageID: 'latest-entry', OperationID: 'latest-operation', ConversationGeneration: 4,
        CreatedAt: '2026-10-15T12:47:00Z', Outcome: 'completed',
        Input: { blocks: [{ type: 'text', text: 'latest question' }] },
        Response: { blocks: [{ type: 'text', text: 'latest completed answer' }] } }] },
    ] }, snapshot_sequence: 10,
    model_choice: { conversation_id: 'parent', route_model: null, effort: '', revision: 0, source: 'none' },
    pending_frames: [failedAccepted, failedResult, cancelledResult], dispatches: [], legacy_transcript_coverage: false,
  });
  const text = (row) => row.segments.filter((segment) => segment.kind === 'text').map((segment) => segment.text).join('');
  const partialIndex = restored.messages.findIndex((row) => text(row) === 'saved partial answer');
  const cancelIndex = restored.messages.findIndex((row) => row.segments.some((segment) => segment.kind === 'tool-call'
    && segment.toolCall.kind === 'outcome' && segment.toolCall.detail.includes('ERR-CANCELLED')));
  const latestIndex = restored.messages.findIndex((row) => text(row) === 'latest completed answer');
  assert.ok(partialIndex >= 0 && partialIndex < cancelIndex && cancelIndex < latestIndex);
  assert.equal(restored.messages.filter((row) => text(row) === 'saved partial answer').length, 1);
  const failure = restored.messages.find((row) => row.segments.some((segment) => segment.kind === 'tool-call'
    && segment.toolCall.kind === 'typed-error' && segment.toolCall.code === 'ERR-PROVIDER-REJECTED'));
  assert.ok(failure);
  assert.equal(failure.segments[0].toolCall.historical, true);
  assert.ok(restored.messages.findIndex((row) => text(row) === 'older failed prompt') < latestIndex);
});

test('older history preserves current delivery, survives overlapping refresh, and resets on reattachment', () => {
  const entry = (id, generation) => ({ entry_id: id, entries: [{ MessageID: id, ConversationGeneration: generation,
    Outcome: 'completed', Input: { blocks: [{ type: 'text', text: id }] } }] });
  const first = entry('first', 1), second = entry('second', 2);
  const third = entry('third', 3), fourth = entry('fourth', 4);
  const failed = { entry_id: 'first-failure', terminal_frames: [
    { ...accepted, conversation_sequence: 0, frame_id: 'old-accepted', operation_id: 'old-failure',
      payload: { state: 'accepted', input: { blocks: [{ type: 'text', text: 'old failed request' }] } } },
    { ...accepted, conversation_sequence: 0, frame_id: 'old-result', operation_id: 'old-failure',
      schema_version: 'gormlin.message.result.v1',
      payload: { outcome: 'failed', error: { code: 'ERR-PROVIDER-REJECTED', message: 'old refusal' } } },
  ] };
  const reply = (history, generation, target = attachment) => ({ attachment: target,
    transcript: { ...coordinate, generation }, history, snapshot_sequence: 1, pending_frames: [], dispatches: [] });
  const newest = hydrateController(newController(coordinate, attachment, 'Parent'),
    reply({ items: [second, third], older_cursor: 'before-second' }, 3));
  const streaming = mergeControllerFrames(newest, [accepted]);
  const full = prependControllerHistory(streaming, { items: [first, failed, second] });
  const visibleText = (item) => item.messages.flatMap((row) => row.segments.filter((segment) => segment.kind === 'text')
    .map((segment) => segment.text));
  assert.deepEqual(visibleText(full), ['first', 'old failed request', 'second', 'third', 'actual request']);
  assert.equal(full.messages.filter((row) => row.chronology?.operationId === 'old-failure').length, 2);
  assert.equal(full.throughSequence, 2);
  assert.equal(full.snapshotSequence, 1);
  assert.strictEqual(full.coordinate, streaming.coordinate);
  assert.strictEqual(full.frameLog, streaming.frameLog);
  assert.equal(full.history.olderCursor, undefined);

  const refreshed = hydrateController(full, reply({ items: [third, fourth], older_cursor: 'before-third' }, 4));
  assert.deepEqual(visibleText(refreshed), ['first', 'old failed request', 'second', 'third', 'fourth', 'actual request']);
  assert.equal(refreshed.history.olderCursor, undefined);
  const reattached = hydrateController(refreshed,
    reply({ items: [third, fourth], older_cursor: 'before-third' }, 4, { ...attachment, attachment_id: 'new-view' }));
  assert.deepEqual(reattached.history.groups.map((group) => group.id), ['third', 'fourth']);
  assert.equal(reattached.history.olderCursor, 'before-third');

  const expired = { ...full, draft: 'keep editing this', history: { ...full.history,
    olderCursor: 'expired', olderFailure: 'refresh' } };
  const repaired = hydrateController(expired, reply({ items: [third, fourth], older_cursor: 'before-third' }, 4));
  assert.deepEqual(repaired.history.groups.map((group) => group.id), ['third', 'fourth']);
  assert.equal(repaired.history.olderCursor, 'before-third');
  assert.equal(repaired.history.olderFailure, null);
  assert.equal(repaired.draft, expired.draft);
});

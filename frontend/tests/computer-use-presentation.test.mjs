import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/conversationControllerState.ts', import.meta.url)), formats: ['es'], fileName: 'controller' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { newController, mergeControllerFrames, hydrateController } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const coordinate = { conversation_id: 'conversation', standing_agent_id: 'agent', head_id: 'head', generation: 0 };
const attachment = { attachment_id: 'view', attachment_revision: 1, conversation_id: 'conversation', acknowledged_sequence: 0 };
const operation = 'computer-work';
const content = (...blocks) => ({ blocks });
const text = (text) => ({ type: 'text', text });
const call = (id, name) => ({ type: 'tool_use', tool_call: { id, name, arguments: {} } });
const resultBlock = (id, message) => ({ type: 'tool_result', tool_result: { tool_call_id: id, content: content(text(message)) } });
const reportImage = { type: 'image', uri: `gormlin-objects://sha256/aa/aa/${'a'.repeat(64)}`, media_type: 'image/png', filename: 'report.png', size: 12 };
const reportText = 'Stopped. Last verified marker04; marker05 effect remains unverified.';
const steer = { item_id: 'steering', origin: 'operator', state: 'delivered', boundary: 'tool_round', content: content(text('Keep my steering visible.')) };
const working = { turns: [
  { sequence: 0, role: 'user', content: content(text('Perform the marker exercise.')) },
  { sequence: 1, role: 'assistant', content: content(text('prelude'), call('cu-start', 'computer_use'), call('clock-call', 'clock')) },
  { sequence: 2, role: 'user', content: content(resultBlock('cu-start', 'active'), resultBlock('clock-call', 'clock observed')) },
  { sequence: 3, role: 'user', content: steer.content, control_links: [{ inbox_item_id: steer.item_id, inbox_delivery_state: 'delivered' }] },
  { sequence: 4, role: 'assistant', content: content(...[1, 2, 3, 4, 5].map((n) => text(`Marker0${n} entered. Continuing.`)),
    { type: 'reasoning', text: 'computer-use thinking' }, call('cu-inspect', 'computer_use')) },
  { sequence: 5, role: 'user', content: content(text('Legacy control input.')), control_links: [{ command_id: 'old-control', receipt_id: 'old-control-receipt' }] },
  { sequence: 6, role: 'assistant', content: content(text(reportText), reportImage, { type: 'reasoning', text: 'final reasoning stays retained' },
    call('not-report-tool', 'not-a-report'), resultBlock('not-report-tool', 'not report content')) },
] };
const ordinaryReference = { kind: 'working_turn', working_turn_sequence: 6 };
const makeFrames = () => {
  const frames = [];
  const add = (schema, payload, op = operation) => {
    const sequence = frames.length + 1;
    const frame = { frame_id: `frame-${sequence}`, conversation_id: 'conversation', conversation_sequence: sequence,
      operation_id: op, schema_version: `gormlin.message.${schema}.v1`, created_at: '2026-10-17T01:00:00Z', payload };
    frames.push(frame); return frame;
  };
  const stream = (event_type, delta, tool_event, op) => add('stream', { event_type, delta, ...(tool_event ? { tool_event } : {}) }, op);
  add('accepted', { state: 'accepted', command_id: 'send', input: working.turns[0].content });
  stream('content.delta', { text: 'prelude' });
  stream('reasoning.delta', { text: 'computer-use thinking' });
  stream('tool.started', { tool_call_id: 'cu-start', name: 'computer_use', arguments: { action: 'start' } }); // proposal only
  const beforeStart = [...frames];
  stream('tool.started', { tool_call_id: 'cu-start', name: 'computer_use', arguments: { action: 'start' } }, { tool_call_id: 'cu-start', name: 'computer_use' });
  stream('tool.completed', { tool_call_id: 'cu-start', result: content(text('active')) });
  for (let n = 1; n <= 5; n++) stream('content.delta', { text: `Marker0${n} entered. Continuing.` });
  stream('tool.started', { tool_call_id: 'clock-call', name: 'clock', arguments: {} }, { tool_call_id: 'clock-call', name: 'clock' });
  stream('tool.completed', { tool_call_id: 'clock-call', result: content(text('clock observed')) });
  const inbox = add('stream', {}); inbox.schema_version = 'gormlin.conversation.inbox.changed.v1'; inbox.payload = { item: steer };
  // Operator Stop is out-of-band. A denied inspect is observed without a stop call.
  stream('tool.started', { tool_call_id: 'cu-inspect', name: 'computer_use', arguments: { action: 'inspect' } }, { tool_call_id: 'cu-inspect', name: 'computer_use' });
  stream('tool.completed', { tool_call_id: 'cu-inspect', error: { code: 'tool-error', message: 'operator_stopped_operation' } });
  stream('content.delta', { text: reportText }); // still hidden until qualified terminal reference
  add('accepted', { state: 'accepted', command_id: 'other-send', input: content(text('ordinary request')) }, 'ordinary-operation');
  stream('content.delta', { text: 'ordinary answer' }, null, 'ordinary-operation');
  stream('reasoning.delta', { text: 'ordinary thinking' }, null, 'ordinary-operation');
  return { frames, beforeStart, add };
};
const controller = () => newController(coordinate, attachment, 'Test');
const segments = (controller, op = operation) => controller.messages.filter((row) => row.chronology?.operationId === op).flatMap((row) => row.segments);
const assistantText = (controller, op = operation) => controller.messages.filter((row) => row.role === 'assistant' && row.chronology?.operationId === op)
  .flatMap((row) => row.segments).filter((segment) => segment.kind === 'text').map((segment) => segment.text);
const finalResult = (outcome = 'completed', reference = ordinaryReference) => ({ outcome, working_turns: working,
  final_assistant_report: reference, response: content(text('flat fallback progress')), partial_committed: outcome !== 'completed',
  conversation_head_id: 'next-head', conversation_generation: 1,
  ...(outcome !== 'completed' ? { error: { code: 'ERR-STREAM-TERMINAL-LOST', message: 'Real terminal failure.' } } : {}) });
const reopened = (frames, terminal, entry = {}) => hydrateController(controller(), { attachment,
  transcript: { ...coordinate, head_id: 'next-head', generation: 1 },
  history: { items: [{ entry_id: 'saved', entries: [{ MessageID: 'saved', OperationID: operation,
    Input: working.turns[0].content, WorkingTurns: terminal.working_turns, Response: terminal.response, Outcome: terminal.outcome,
    final_assistant_report: terminal.final_assistant_report, ...entry }] }] }, snapshot_sequence: frames.at(-1).conversation_sequence,
  pending_frames: frames, dispatches: [] });

test('operator Stop keeps progress retained but exposes only qualified terminal report, controls and unrelated work', () => {
  const { frames, beforeStart, add } = makeFrames();
  const original = JSON.stringify({ frames, working });
  assert.deepEqual(assistantText(mergeControllerFrames(controller(), beforeStart)), ['prelude']);
  const running = mergeControllerFrames(controller(), frames);
  assert.deepEqual(assistantText(running), []);
  assert.equal(segments(running).filter((segment) => segment.kind === 'thinking').length, 0);
  assert.equal(segments(running).filter((segment) => segment.kind === 'inbox').length, 1);
  assert.deepEqual(assistantText(running, 'ordinary-operation'), ['ordinary answer']);
  assert.equal(segments(running, 'ordinary-operation').filter((segment) => segment.kind === 'thinking').length, 1);
  assert.equal(JSON.stringify({ frames, working }), original);
  const terminal = finalResult(); add('result', terminal);
  for (const projected of [mergeControllerFrames(controller(), frames), reopened(frames, terminal)]) {
    assert.deepEqual(assistantText(projected), ['Legacy control input.' + reportText]);
    const parts = segments(projected);
    assert.equal(parts.filter((segment) => segment.kind === 'inbox' && segment.itemIDs.includes('steering')).length, 1);
    assert.equal(parts.filter((segment) => segment.kind === 'image' && segment.block.uri === reportImage.uri).length, 1);
    assert.equal(parts.filter((segment) => segment.kind === 'thinking').length, 0);
    const tools = parts.filter((segment) => segment.kind === 'tool-call').map((segment) => segment.toolCall);
    assert.deepEqual(tools.map((tool) => tool.toolCallId), ['clock-call']);
    assert.equal(tools[0].status, 'done');
  }
  assert.match(JSON.stringify(working), /Marker05 entered/);
});

test('partial or explicit unavailable results never guess a report and keep real terminal failures', () => {
  for (const [outcome, reference] of [['interrupted', ordinaryReference], ['failed', ordinaryReference], ['cancelled', ordinaryReference], ['completed', { kind: 'unavailable' }]]) {
    const { frames, add } = makeFrames(); const terminal = finalResult(outcome, reference);
    if (reference === undefined) delete terminal.final_assistant_report;
    add('result', terminal);
    for (const projected of [mergeControllerFrames(controller(), frames), reopened(frames, terminal)]) {
      assert.deepEqual(assistantText(projected), ['Legacy control input.']);
      const errors = segments(projected).filter((segment) => segment.kind === 'tool-call' && ['typed-error', 'outcome'].includes(segment.toolCall.kind));
      assert.equal(errors.length, outcome === 'completed' ? 0 : 1);
      if (outcome !== 'completed') assert.match(JSON.stringify(errors), /Real terminal failure/);
    }
  }
});

test('older completed computer-use history without a report reference remains readable without guessed report boundaries', () => {
  const { frames, add } = makeFrames(); const terminal = finalResult(); delete terminal.final_assistant_report;
  add('result', terminal);
  for (const projected of [mergeControllerFrames(controller(), frames), reopened(frames, terminal)]) {
    const retained = assistantText(projected).join('');
    assert.match(retained, /Marker01 entered/);
    assert.match(retained, /Marker05 entered/);
    assert.ok(retained.includes(reportText));
    assert.equal(segments(projected).filter((segment) => segment.kind === 'tool-call' && segment.toolCall.name === 'computer_use').length, 0);
  }
});

test('native provider item references select exact final text/images while commentary and report tools stay hidden', () => {
  const { frames, add } = makeFrames();
  const response = content(call('cu-start', 'computer_use'), resultBlock('cu-start', 'active'),
    { ...text('same words'), provider_item_id: 'commentary' }, { ...text('same words'), provider_item_id: 'final-text' },
    { ...reportImage, provider_item_id: 'final-image' }, { type: 'reasoning', text: 'hidden thought', provider_item_id: 'final-text' },
    { ...call('not-report-tool', 'not-a-report'), provider_item_id: 'final-text' },
    { type: 'gormlin_inbox', item_ids: ['not-report-inbox'], origin: 'operator', content: content(text('not report content')), provider_item_id: 'final-text' },
    call('clock-call', 'clock'), resultBlock('clock-call', 'clock observed'));
  const terminal = { outcome: 'completed', response, final_assistant_report: { kind: 'provider_items', provider_item_ids: ['final-text', 'final-image'] },
    conversation_head_id: 'next-head', conversation_generation: 1 };
  add('result', terminal);
  const live = mergeControllerFrames(controller(), frames); const restored = reopened(frames, terminal);
  const shape = (projected) => projected.messages.filter((row) => row.chronology?.operationId === operation)
    .map((row) => [row.role, ...row.segments.map((segment) => segment.kind)]);
  assert.deepEqual(shape(live), shape(restored));
  for (const projected of [live, restored]) {
    assert.deepEqual(assistantText(projected), ['same words']);
    assert.equal(segments(projected).filter((segment) => segment.kind === 'image').length, 1);
    assert.deepEqual(segments(projected).filter((segment) => segment.kind === 'tool-call').map((segment) => segment.toolCall.toolCallId), ['clock-call']);
    assert.equal(segments(projected).filter((segment) => segment.kind === 'inbox' && segment.itemIDs.includes('steering')).length, 1);
  }
  // A historical response may lack its CU call while retained registered frames
  // still establish scope. Hydration must not reintroduce its old commentary.
  const historical = { ...terminal, response: { blocks: response.blocks.filter((block) => !(block.type === 'tool_use' && block.tool_call.name === 'computer_use')) } };
  const restoredHistory = reopened(frames, historical);
  assert.deepEqual(assistantText(restoredHistory), ['same words']);
  assert.deepEqual(segments(restoredHistory).filter((segment) => segment.kind === 'tool-call').map((segment) => segment.toolCall.toolCallId), ['clock-call']);
  const unqualified = { ...terminal, final_assistant_report: { kind: 'unavailable' } };
  const unqualifiedFrames = frames.map((frame) => frame.schema_version === 'gormlin.message.result.v1' ? { ...frame, payload: unqualified } : frame);
  assert.deepEqual(assistantText(mergeControllerFrames(controller(), unqualifiedFrames)), []);
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/failedTurnPresentation.tsx', import.meta.url)), formats: ['es'], fileName: 'failed-turn' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { projectConversationFrames, entryRows, compactStoppedMessages, toolCallStatus, renderFailureRows } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
// Exact Source92 INVALID92 operation/error shape, with no guessed invalid-model cause.
const operation = 'c5afe32917fc718a83ddee7bd8b9b6ec', model = 'gormlin-probe-invalid-model-20261018-92-focus';
const note = '\n\nThis turn ended with ERR-PROVIDER-REJECTED (dispatch_error). The completed work above is kept.';
const error = { code: 'ERR-PROVIDER-REJECTED', phase: 'provider', message: 'Local Ollama could not find the requested resource (HTTP 404). Check the exact model and route in Admin.',
  underlying_cause: { source: 'seam.ProviderAdapter', type: 'dispatch_error', message: 'ollama: HTTP status 404', provider_status: '404' } };
const input = { blocks: [{ type: 'text', text: 'INVALID92. Reply with the single word hello. Use no tools.' }] };
const response = { blocks: [{ type: 'text', text: note }] };
const result = { operation_id: operation, receipt_id: 'failed-receipt', outcome: 'failed', response, partial_committed: true,
  conversation_head_id: 'head', conversation_generation: 1, actual_binding: { vendor_model_id: model }, error };
const frame = (schema, payload, sequence) => ({ frame_id: 'frame-' + sequence, operation_id: operation, schema_version: schema,
  conversation_sequence: sequence, created_at: '2026-10-18T13:29:58.2582471Z', payload });
const frames = [frame('gormlin.message.accepted.v1', { state: 'accepted', input, message_id: 'human' }, 1),
  frame('gormlin.message.result.v1', result, 2), frame('gormlin.message.error.v1', { operation_id: operation, error }, 3)];

test('confirmed failed turn has one compact truthful error and retains exact details through live/cold projection', () => {
  const before = structuredClone(frames);
  const baseline = entryRows([{ operation_id: operation, message_id: 'human', created_at: frames[0].created_at,
    outcome: 'failed', input, response, conversation_generation: 1 }]);
  for (const base of [[], baseline]) {
    const projected = projectConversationFrames(base, frames);
    assert.equal(projected.operations[0].state, 'failed');
    const presented = compactStoppedMessages(projected.messages).messages;
    assert.equal(presented.length, 2, 'one human and one actual failed outcome; empty host-note row omitted');
    const call = presented.flatMap((message) => message.segments).find((segment) => segment.kind === 'tool-call').toolCall;
    assert.equal(toolCallStatus(call).kind, 'failed');
    const html = renderFailureRows(projected.messages);
    assert.equal((html.match(/Local Ollama could not find the requested resource/g) ?? []).length, 1);
    assert.doesNotMatch(html, /This turn ended|Terminal outcome|>unknown</);
    assert.doesNotMatch(html, /Model ID .* is invalid/);
    assert.match(html, /ERR-PROVIDER-REJECTED/); assert.match(html, /ollama: HTTP status 404/); assert.match(html, /dispatch_error/);
  }
  const invalidError = { ...error, message: `Model ID '${model}' is invalid. Try a different name.`,
    underlying_cause: { source: 'provider.ollama', type: 'model_not_found', message: 'Ollama reports the selected model was not found.', provider_status: '404' } };
  const invalidFrames = frames.map((item) => item.schema_version === 'gormlin.message.accepted.v1' ? item : { ...item,
    payload: { ...item.payload, error: invalidError, ...(item.schema_version === 'gormlin.message.result.v1' ? {
      response: { blocks: [{ type: 'text', text: note.replace('(dispatch_error)', '(model_not_found)') }] },
    } : {}) } });
  const invalidRows = projectConversationFrames([], invalidFrames).messages;
  assert.equal(compactStoppedMessages(invalidRows).messages.length, 2);
  const invalidHTML = renderFailureRows(invalidRows);
  assert.match(invalidHTML, /is invalid\. Try a different name\./);
  assert.doesNotMatch(invalidHTML, /This turn ended|Terminal outcome|>unknown</);
  assert.deepEqual(frames, before, 'canonical errors, response blocks and route model are not rewritten');
  const rows = projectConversationFrames([], frames).messages;
  const actual = rows.find((message) => message.segments.some((segment) => segment.kind === 'text' && segment.text === note));
  const terminal = rows.find((message) => message.segments.some((segment) => segment.kind === 'tool-call'));
  const withProse = { ...actual, segments: [{ ...actual.segments[0], text: 'Actual completed work.' + note }] };
  assert.equal(compactStoppedMessages([withProse, terminal]).messages[0].segments[0].text, 'Actual completed work.');
  const quoted = { ...actual, id: 'quoted', role: 'user' };
  const other = { ...actual, id: 'other', chronology: { ...actual.chronology, operationId: 'another-operation' } };
  assert.equal(compactStoppedMessages([quoted, other, terminal]).messages.length, 3);
  const unmatched = { ...terminal, segments: terminal.segments.map((segment) => ({ ...segment, toolCall: { ...segment.toolCall,
    error: { ...segment.toolCall.error, references: { operationId: 'another-operation' } } } })) };
  assert.equal(compactStoppedMessages([actual, unmatched]).messages.length, 2);
  assert.equal(toolCallStatus({ kind: 'live-tool-call', status: 'unknown' }).kind, 'unknown');
  const stopped = { ...terminal, segments: terminal.segments.map((segment) => ({ ...segment, toolCall: { kind: 'outcome', outcome: 'cancelled' } })) };
  assert.equal(compactStoppedMessages([stopped]).stoppedMessageIDs.size, 1);
});

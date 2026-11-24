import assert from 'node:assert/strict';
import test from 'node:test';
// Node strips the module's types itself; it has no runtime imports.
import { submissionFailure, queuedFirstLine, queuedGlyphState, queuedInChat, queuedPreview, queuedStateWord, QUEUED_LINE_LIMIT } from './pendingInboxLine.ts';

const WAITING_CAUSES = [undefined, 'rollover_settlement_pending', 'rollover_io_unknown'];

test('a waiting item says Queued whatever the host is checking about it', () => {
  for (const state of ['pending', 'preparing']) for (const cause of WAITING_CAUSES) {
    assert.equal(queuedStateWord({ state, cause }), 'Queued', `${state}/${cause}`);
    assert.equal(queuedGlyphState({ state, cause }), 'pending', `${state}/${cause}`);
  }
});

test('a failed item keeps its failure text and never says Delivery uncertain', () => {
  for (const cause of ['host_interrupted_delivery_unknown', 'provider_handoff_unconfirmed', 'model_refused', undefined]) {
    assert.equal(queuedStateWord({ state: 'failed', cause }), 'Delivery failed');
    assert.equal(queuedGlyphState({ state: 'failed', cause }), 'failed');
  }
  for (const cause of ['ERR-CANCELLED', 'cancelled_before_handoff']) {
    assert.equal(queuedStateWord({ state: 'failed', cause }), 'Stopped');
    assert.equal(queuedGlyphState({ state: 'failed', cause }), 'cancelled');
  }
  assert.equal(queuedStateWord({ state: 'removed', cause: 'x' }), 'Removed');
});

test('a missing reply allows retry but keeps the original message out of the draft', () => {
  assert.deepEqual(submissionFailure('reply-timeout', false), {
    refused: false, replyMissing: true, restorable: false, retryable: true,
  });
  assert.equal(submissionFailure('no-host', true).restorable, true);
  assert.equal(submissionFailure('no-host', true, true).restorable, false);
  assert.equal(submissionFailure('ERR-ATTACHMENT-STALE', false, true).restorable, false);
  assert.equal(submissionFailure('ERR-CONVERSATION-MISSING', false).restorable, true);
  assert.equal(submissionFailure('ERR-CONVERSATION-MISSING', false, true).restorable, false);
  assert.equal(submissionFailure('ERR-CONVERSATION-ACTION-CONFLICT', false).refused, true);
  assert.equal(submissionFailure('ERR-CONVERSATION-ACTION-CONFLICT', false).retryable, false);
  assert.equal(submissionFailure('ERR-CONVERSATION-BUSY', false, true).retryable, true);
});

test('only the person\'s own waiting messages are drawn in the chat', () => {
  assert.equal(queuedInChat('operator'), true);
  for (const origin of ['agent', 'job', 'goal', 'wake', '']) assert.equal(queuedInChat(origin), false, origin);
});

test('only the first line is shown, cut with an ellipsis', () => {
  assert.equal(queuedFirstLine('Fix the login bug'), 'Fix the login bug');
  assert.equal(queuedFirstLine('\n\n  Fix the login bug\nThen run it again.'), 'Fix the login bug…');
  assert.equal(queuedFirstLine('## Summary\n\n- item one\n```go\ncode\n```'), 'Summary…');
  assert.equal(queuedFirstLine('```\nconst a = 1;\n```'), 'const a = 1;');
  assert.equal(queuedFirstLine('**Done:** the   report is   ready'), 'Done: the report is ready');
  const long = 'word '.repeat(60).trim();
  const cut = queuedFirstLine(long);
  assert.equal(Array.from(cut).length, QUEUED_LINE_LIMIT);
  assert.ok(cut.endsWith('…') && !cut.includes('\n'));
  assert.equal(queuedFirstLine('a'.repeat(10), 4), 'aaa…');
  assert.equal(queuedFirstLine('   \n\n'), '');
});

test('with no text the line says what is attached', () => {
  assert.equal(queuedPreview('', 1, 0), '1 image attached');
  assert.equal(queuedPreview('', 2, 1), '2 images, 1 file attached');
  assert.equal(queuedPreview('Look at this', 1, 0), 'Look at this');
  assert.equal(queuedPreview('', 0, 0), '');
});

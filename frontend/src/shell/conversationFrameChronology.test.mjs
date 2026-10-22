import assert from 'node:assert/strict';
import test from 'node:test';
import { joinCommittedEvidence } from './conversationFrameChronology.ts';

const chronology = (groupId, operationId = 'cancelled-op') => ({ groupId, operationId, source: 'baseline' });
const outcome = (id, detail, groupId, state = 'cancelled', operationId = 'cancelled-op') => ({ id, role: 'assistant', chronology: chronology(groupId, operationId),
  segments: [{ kind: 'tool-call', id: `${id}-call`, toolCall: { kind: 'outcome', outcome: state, detail } }] });
const terminalError = (id, code, groupId, operationId = 'cancelled-op') => ({ id, role: 'assistant',
  chronology: chronology(groupId, operationId), segments: [{ kind: 'tool-call', id: `${id}-call`,
    toolCall: { kind: 'typed-error', code, message: 'Provider rejected the request.' } }] });

test('terminal frame detail replaces the matching saved outcome but keeps partial assistant text', () => {
  const partial = { id: 'partial', role: 'assistant', chronology: chronology('saved-entry'),
    segments: [{ kind: 'text', id: 'partial-text', text: 'The completed work above is kept.' }] };
  const savedOutcome = outcome('saved-outcome', 'durable outcome: cancelled', 'saved-entry');
  const retainedOutcome = outcome('retained-outcome', 'ERR-CANCELLED: Explicit cancellation.', 'retained-operation');

  const joined = joinCommittedEvidence([partial, savedOutcome], [retainedOutcome]);
  assert.deepEqual(joined.baseline.map((row) => row.id), ['partial', 'retained-outcome']);
  assert.equal(joined.baseline[0].segments[0].text, 'The completed work above is kept.');
  assert.equal(joined.baseline.filter((row) => row.segments[0]?.toolCall?.kind === 'outcome').length, 1);
  assert.deepEqual(joinCommittedEvidence([savedOutcome], []).baseline, [savedOutcome]);
  assert.equal(joinCommittedEvidence([savedOutcome], [outcome('failed', 'Terminal outcome: failed', 'retained-operation', 'failed')])
    .baseline.filter((row) => row.segments[0]?.toolCall?.kind === 'outcome').length, 2);
});

test('terminal error evidence replaces only its operation failure label', () => {
  const partial = { id: 'partial-failure', role: 'assistant', chronology: chronology('saved-failure', 'failed-op'),
    segments: [{ kind: 'text', id: 'partial-failure-text', text: 'Saved partial response.' }] };
  const savedFailure = outcome('saved-failure-label', 'durable outcome: failed', 'saved-failure', 'failed', 'failed-op');
  const retainedFailure = terminalError('retained-failure', 'ERR-PROVIDER-REJECTED', 'retained-failure', 'failed-op');
  const unrelatedFailure = terminalError('other-operation-error', 'ERR-OTHER', 'other-operation', 'other-op');
  const joined = joinCommittedEvidence([partial, savedFailure], [retainedFailure, unrelatedFailure]);

  assert.deepEqual(joined.baseline.map((row) => row.id), ['partial-failure', 'retained-failure']);
  assert.deepEqual(joined.unmatched.map((row) => row.id), ['other-operation-error']);
  assert.equal(joined.baseline[0].segments[0].text, 'Saved partial response.');
});

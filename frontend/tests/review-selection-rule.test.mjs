// The review pane shows a change that needs the person; a finished change leaves it.
//   cd frontend && node --test "tests/review-selection-rule.test.mjs"
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import ts from 'typescript';

const source = await readFile(new URL('../src/review/reviewSelection.ts', import.meta.url), 'utf8');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const { defaultReviewSelection, nextReviewSelection, withObservedReviewStates, REVIEW_SETTLING, REVIEW_FINISHED } =
  await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);

// What the host marks as needing the person when the run's owner is below Full access.
const HOST_NEEDS_PERSON = ['proposed', 'failed', 'interrupted', 'partially_landed', 'partially_reverted', 'revert_interrupted'];
const change = (id, state, needs = HOST_NEEDS_PERSON.includes(state)) => ({ proposal_id: id, run_id: 'run', intent: `change ${id}`, state, needs_person: needs, revision: 1, digest: `digest-${id}`, created_at: '2026-11-15T12:00:00Z' });
// Host order: newest first.
const two = [change('second', 'proposed'), change('first', 'proposed')];

test('the pane\'s settling and finished sets are wire states, and none is in both', async () => {
  const wire = await readFile(new URL('../src/bridge/generated/review.gen.ts', import.meta.url), 'utf8');
  const states = /export type ReviewProposalState = ([^;]+);/.exec(wire)[1].split('|').map((item) => item.trim().replace(/'/g, ''));
  const sorted = [...REVIEW_SETTLING, ...REVIEW_FINISHED];
  assert.equal(new Set(sorted).size, sorted.length, 'a state is in two sets');
  assert.deepEqual(sorted.filter((state) => !states.includes(state)), []);
  assert.match(wire, /readonly needs_person: boolean;/, 'the host marks every change with needs_person');
});

test('a proposed change the host does not mark as needing the person (its run owner has Full access) is never opened by itself', () => {
  const fullAccess = [change('quiet', 'proposed', false), change('older', 'proposed', false)];
  assert.equal(defaultReviewSelection(fullAccess), '');
  assert.deepEqual(nextReviewSelection({ items: fullAccess, selected: '', origin: 'default', sawUnfinished: false }), { kind: 'choose', next: '' });
  assert.equal(defaultReviewSelection([change('quiet', 'proposed', false), change('recover', 'failed')]), 'recover', 'a recovery he started still needs him');
  // Opened on purpose (Review this change) it stays, with its buttons, like any change.
  assert.deepEqual(nextReviewSelection({ items: fullAccess, selected: 'quiet', origin: 'deliberate', observed: 'proposed', observedNeedsPerson: false, sawUnfinished: false }), { kind: 'stay', sawUnfinished: true });
  // One the pane opened by itself before the owner's access became Full leaves quietly.
  assert.deepEqual(nextReviewSelection({ items: fullAccess, selected: 'quiet', origin: 'default', observed: 'proposed', observedNeedsPerson: false, sawUnfinished: true }), { kind: 'leave', cause: 'not_needed', next: '' });
  const board = [change('quiet', 'proposed', true)];
  assert.deepEqual(withObservedReviewStates(board, [change('quiet', 'proposed', false)]).map((item) => item.needs_person), [false], 'the Board list takes the newer needs_person');
});

test('nothing shown: the first change that needs the person, never a finished one', () => {
  assert.deepEqual(nextReviewSelection({ items: two, selected: '', origin: 'default', sawUnfinished: false }), { kind: 'choose', next: 'second' });
  const restart = [change('landed', 'landed'), change('rejected', 'rejected'), change('asks', 'proposed')];
  assert.equal(defaultReviewSelection(restart), 'asks');
  assert.equal(defaultReviewSelection([change('a', 'landed'), change('b', 'reverted'), change('c', 'changes_requested')]), '');
  assert.equal(defaultReviewSelection([change('settling', 'landing'), change('recover', 'failed')]), 'recover', 'a decision comes before a change still settling');
  assert.equal(defaultReviewSelection([change('a', 'landed'), change('settling', 'landing')]), 'settling', 'a change still landing is shown so its landing is seen');
});

test('approve on the first of two: it stays while landing, then leaves for the second; approving that one leaves the pane empty', () => {
  let step = nextReviewSelection({ items: two, selected: 'second', origin: 'default', observed: 'proposed', sawUnfinished: false });
  assert.deepEqual(step, { kind: 'stay', sawUnfinished: true });
  step = nextReviewSelection({ items: two, selected: 'second', origin: 'default', observed: 'landing', sawUnfinished: true });
  assert.deepEqual(step, { kind: 'stay', sawUnfinished: true });
  // The list may still carry the old copy of the change that just landed; it is skipped.
  step = nextReviewSelection({ items: two, selected: 'second', origin: 'default', observed: 'landed', sawUnfinished: true });
  assert.deepEqual(step, { kind: 'leave', cause: 'approved_and_landed', next: 'first' });
  const after = [change('second', 'landed'), change('first', 'proposed')];
  step = nextReviewSelection({ items: after, selected: 'first', origin: 'default', observed: 'landed', sawUnfinished: true });
  assert.deepEqual(step, { kind: 'leave', cause: 'approved_and_landed', next: '' });
});

test('rejected and reverted leave with their own cause', () => {
  assert.deepEqual(nextReviewSelection({ items: two, selected: 'second', origin: 'deliberate', observed: 'rejected', sawUnfinished: true }), { kind: 'leave', cause: 'rejected', next: 'first' });
  assert.deepEqual(nextReviewSelection({ items: [change('x', 'reverted')], selected: 'x', origin: 'deliberate', observed: 'reverted', sawUnfinished: true }), { kind: 'leave', cause: 'reverted', next: '' });
});

test('a landed change opened on purpose stays, with nothing to leave for, until it is reverted', () => {
  const items = [change('landed', 'landed'), change('asks', 'proposed')];
  assert.deepEqual(nextReviewSelection({ items, selected: 'landed', origin: 'deliberate', observed: 'landed', sawUnfinished: false }), { kind: 'stay', sawUnfinished: false });
  assert.deepEqual(nextReviewSelection({ items, selected: 'landed', origin: 'deliberate', observed: 'reverting', sawUnfinished: false }), { kind: 'stay', sawUnfinished: true });
  assert.deepEqual(nextReviewSelection({ items, selected: 'landed', origin: 'deliberate', observed: 'reverted', sawUnfinished: true }), { kind: 'leave', cause: 'reverted', next: 'asks' });
});

test('a change the pane opened by itself that is already finished leaves at once', () => {
  assert.deepEqual(nextReviewSelection({ items: two, selected: 'second', origin: 'default', observed: 'landed', sawUnfinished: false }), { kind: 'leave', cause: 'finished_on_load', next: 'first' });
});

test('a failed landing, a recovery and a requested change stay', () => {
  for (const state of ['failed', 'interrupted', 'partially_landed', 'partially_reverted', 'revert_interrupted', 'changes_requested', 'approved', 'revert_queued']) {
    assert.equal(nextReviewSelection({ items: two, selected: 'second', origin: 'default', observed: state, sawUnfinished: true }).kind, 'stay', state);
  }
  assert.deepEqual(nextReviewSelection({ items: two, selected: 'second', origin: 'default', sawUnfinished: true }), { kind: 'stay', sawUnfinished: true }, 'not read yet');
});

test('the Board list takes each change\'s state from the newer review read, and is unchanged when nothing differs', () => {
  const board = [change('second', 'proposed'), change('first', 'proposed')];
  const merged = withObservedReviewStates(board, [change('second', 'landed')]);
  assert.deepEqual(merged.map((item) => item.state), ['landed', 'proposed']);
  assert.equal(withObservedReviewStates(board, [change('second', 'proposed')]), board);
  assert.equal(withObservedReviewStates(board, []), board);
  assert.equal(withObservedReviewStates(undefined, [change('second', 'landed')]), undefined);
});

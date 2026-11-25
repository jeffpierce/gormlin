import assert from 'node:assert/strict';
import test from 'node:test';
import { events, load, resetEvents, stubs } from './tabTestKit.mjs';

const timings = await load('./conversationOpenTimings.ts');
const resumeUrl = await load('./viewerResume.ts', { './conversationOpenTimings': timings });
const { decideResume, swapAttachment, createRecoveryAttach } = await import(resumeUrl);
const { createConversationTabRecovery } = await import(await load('./conversationTabRecovery.ts', {
  '../bridge/reconnectController': stubs.reconnectController, './attachTimeline': stubs.attachTimeline, './conversationOpenTimings': timings,
  './desktopHostReady': await load('./desktopHostReady.ts'), './viewerResume': resumeUrl,
}));

const ref = (value) => ({ current: value });
const standing = { conversation_id: 'a', head_id: 'h1', generation: 3 };
const oldAttachment = { attachment_id: 'old', attachment_revision: 1, acknowledged_sequence: 40, closed: false };
const newAttachment = { attachment_id: 'new', attachment_revision: 1, acknowledged_sequence: 0, closed: false };
const held = (over = {}) => ({ id: 'a', title: 'Ta', attachment: oldAttachment, hydrated: true, stale: null, scannedSequence: 42,
  coordinate: { ...standing }, messages: [{ id: 'm' }], draft: 'keep me', ...over });
const context = (over = {}) => ({ epoch: 2, signal: { aborted: false }, isCurrent: () => true,
  hostIncarnation: 'i1', previousHostIncarnation: 'i1', resetProcessCursors: false, ...over });

test('same host, hydrated conversation, same head: resume from the cursor', () => {
  assert.deepEqual(decideResume(held(), standing, newAttachment, context()), { resume: true, cause: 'same_incarnation_cursor_ok', cursor: 42 });
});

test('each reason to read everything again has its own cause', () => {
  const why = (item, ctx, att = newAttachment, head = standing) => decideResume(item, head, att, ctx).cause;
  assert.equal(why(held(), context({ hostIncarnation: 'i2', resetProcessCursors: true })), 'incarnation_changed');
  assert.equal(why(held(), context(), newAttachment, { ...standing, generation: 4 }), 'head_changed');
  assert.equal(why(held(), context(), newAttachment, { ...standing, head_id: 'h2' }), 'head_changed');
  assert.equal(why(held({ hydrated: false }), context()), 'not_hydrated');
  assert.equal(why(held({ stale: 'half read' }), context()), 'not_hydrated');
  assert.equal(why(undefined, context()), 'not_hydrated');
  assert.equal(why(held({ attachment: null }), context()), 'not_hydrated');
  assert.equal(why(held(), context({ previousHostIncarnation: undefined })), 'not_hydrated', 'the first connection has no baseline to trust');
  assert.equal(why(held(), context(), { ...newAttachment, closed: true }), 'not_hydrated');
});

test('swapping the attachment keeps everything the page has read', () => {
  const swapped = swapAttachment(held(), newAttachment);
  assert.equal(swapped.attachment, newAttachment);
  assert.equal(swapped.hydrated, true); assert.equal(swapped.scannedSequence, 42);
  assert.equal(swapped.draft, 'keep me'); assert.equal(swapped.messages.length, 1);
});

test('a resumed reconnect reads only the frames after the cursor; a full attach hydrates first; choice and notices wait', async () => {
  const calls = [];
  const guard = { isCurrent: () => true, check() {} };
  const attach = createRecoveryAttach({ client: { lastReady: () => ({ chat_only: false }) },
    hydrate: async (id) => { calls.push(['hydrate', id]); },
    readFrames: async (id, live) => { calls.push(['frames', id, live()]); },
    defer: async (id, parts) => { calls.push(['defer', id, parts]); } });
  await attach('a', guard, true);
  assert.deepEqual(calls, [['frames', 'a', true], ['defer', 'a', { choice: true, notices: true }]]);
  calls.length = 0;
  await attach('a', guard, false);
  assert.deepEqual(calls.map((call) => call[0]), ['hydrate', 'frames', 'defer']);
  calls.length = 0;
  const early = createRecoveryAttach({ client: { lastReady: () => ({ chat_only: true }) }, hydrate: async (id) => { calls.push(['hydrate', id]); },
    readFrames: async () => { calls.push(['frames']); }, defer: async (id, parts) => { calls.push(['defer', id, parts]); } });
  await early('a', guard, false);
  assert.deepEqual(calls, [['hydrate', 'a'], ['defer', 'a', { frames: true, choice: true, notices: true }]], 'a chat-only host reads the rest when it is full');
});

function recoveryFor(item, windowState) {
  const refs = {
    client: { conversationResume: async () => ({ conversation: { ...standing }, attachment: newAttachment }),
      conversationWindowStateSet: async (command) => { windowState.push(command); }, lastReady: () => ({ endpoint: { endpoint_id: 'e1' } }) },
    readyRef: ref({}), alive: ref(true), order: ref(['a']), desiredActive: ref('a'), selectionEpoch: ref(0),
    current: ref({ a: item }), stateAvailable: ref(false),
  };
  return { recovery: createConversationTabRecovery(refs), refs };
}

test('recovery reports the decision it made, and defers the window-state save until finished', async () => {
  resetEvents();
  const windowState = [], decisions = [], completed = [];
  const { recovery, refs } = recoveryFor(held(), windowState);
  const open = async (mutation, title, activate, guard, decision) => { decisions.push(decision); };
  const finish = await recovery.recover(context(), open, (id) => completed.push(id), undefined, true);
  assert.equal(typeof finish, 'function');
  assert.deepEqual(decisions, [{ resume: true, cause: 'same_incarnation_cursor_ok', cursor: 42 }]);
  assert.equal(windowState.length, 0, 'nothing is saved before the chat has painted'); assert.deepEqual(completed, []);
  assert.equal(refs.stateAvailable.current, false); assert.equal(recovery.isRecovering(), true);
  const resumed = events().find((entry) => entry.event === 'viewer.resume');
  assert.deepEqual({ ...resumed.fields, ms: 0 }, { decision: 'resumed', cause: 'same_incarnation_cursor_ok', cursor: 42, ms: 0 });
  await finish();
  assert.equal(windowState.length, 1); assert.deepEqual(completed, ['a']);
  assert.equal(refs.stateAvailable.current, true); assert.equal(recovery.isRecovering(), false);
});

test('a recovery whose connection is gone is no longer recovering, even if finish never ran', async () => {
  const signal = { aborted: false };
  const { recovery } = recoveryFor(held(), []);
  const finish = await recovery.recover(context({ signal }), async () => undefined, () => undefined, undefined, true);
  assert.equal(typeof finish, 'function'); assert.equal(recovery.isRecovering(), true);
  signal.aborted = true;
  assert.equal(recovery.isRecovering(), false);
});

test('a head that moved while the page was away is a full attach with that cause', async () => {
  resetEvents();
  const decisions = [];
  const { recovery } = recoveryFor(held({ coordinate: { ...standing, generation: 2 } }), []);
  await recovery.recover(context(), async (m, t, a, g, decision) => { decisions.push(decision); }, () => undefined);
  assert.equal(decisions[0].cause, 'head_changed'); assert.equal(decisions[0].resume, false);
  assert.equal(events().find((entry) => entry.event === 'viewer.resume').fields.decision, 'full_attach');
});

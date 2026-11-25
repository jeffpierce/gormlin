import assert from 'node:assert/strict';
import test from 'node:test';
import { events, load, resetEvents, stubs } from './tabTestKit.mjs';

const timings = await load('./conversationOpenTimings.ts');
const viewerResume = await load('./viewerResume.ts', { './conversationOpenTimings': timings });
const { createConversationTabRecovery } = await import(await load('./conversationTabRecovery.ts', {
  '../bridge/reconnectController': stubs.reconnectController, './attachTimeline': stubs.attachTimeline, './conversationOpenTimings': timings,
  './desktopHostReady': await load('./desktopHostReady.ts'), './viewerResume': viewerResume,
}));

const ref = (value) => ({ current: value });
const context = () => ({ epoch: 1, signal: { aborted: false }, isCurrent: () => true });

/** One managed (browser / phone) reconnect over three tabs, a open and b, c listed. */
function harness({ order = ['a', 'b', 'c'], active = 'a' } = {}) {
  const calls = { resume: [], open: [], windowState: [], complete: [] };
  const refs = {
    client: {
      conversationResume: async ({ conversation_id: id }) => { calls.resume.push(id);
        return { conversation: { conversation_id: id }, attachment: { attachment_id: `att-${id}`, attachment_revision: 2 } }; },
      conversationWindowStateSet: async (command) => { calls.windowState.push(command); },
      lastReady: () => ({ endpoint: { endpoint_id: 'e1' } }),
    },
    readyRef: ref({}), alive: ref(true), order: ref(order), desiredActive: ref(active), selectionEpoch: ref(0),
    // The window parked b and c before recovering: no attachment, nothing hydrated.
    current: ref(Object.fromEntries(order.map((id) => [id, { id, title: `T${id}`, attachment: null, hydrated: false, messages: [] }]))),
    stateAvailable: ref(false),
  };
  const attach = (mutation) => { const id = mutation.conversation.conversation_id; calls.open.push(id);
    refs.current.current = { ...refs.current.current, [id]: { ...refs.current.current[id], attachment: mutation.attachment, hydrated: true } }; };
  const open = async (mutation, title, activate, guard) => { attach(mutation); guard.check(); };
  return { recovery: createConversationTabRecovery(refs), refs, calls, open, attach };
}

test('a managed reconnect restores the active tab with one resume and one hydrate and only lists the other tabs', async () => {
  resetEvents();
  const { recovery, refs, calls, open } = harness();
  await recovery.recover(context(), open, (id) => calls.complete.push(id));
  assert.deepEqual(calls.resume, ['a']); assert.deepEqual(calls.open, ['a']);
  assert.equal(calls.windowState.length, 1);
  assert.deepEqual(calls.windowState[0].tabs, [{ conversation_id: 'a', attachment_id: 'att-a', attachment_revision: 2 },
    { conversation_id: 'b' }, { conversation_id: 'c' }], 'listed tabs are saved by id alone');
  assert.equal(calls.windowState[0].active_conversation_id, 'a');
  assert.equal(refs.stateAvailable.current, true);
  assert.deepEqual(calls.complete, ['a']);
  const names = events().map((entry) => entry.event);
  assert.deepEqual(names, ['chat.restore.started', 'chat.restore.tabs_listed', 'chat.restore.active_resumed', 'chat.restore.active_hydrated', 'viewer.resume', 'chat.restore.rest_done']);
  const byName = (name) => events().find((entry) => entry.event === name);
  assert.equal(byName('chat.restore.tabs_listed').fields.tabs, 3); assert.equal(byName('chat.restore.tabs_listed').fields.opened, 1);
  for (const key of ['ms', 'ms_resume', 'ms_hydrate', 'ms_parts']) assert.equal(typeof byName('chat.restore.active_hydrated').fields[key], 'number', key);
  assert.deepEqual({ ...byName('viewer.resume').fields, ms: 0 }, { decision: 'full_attach', cause: 'not_hydrated', cursor: 0, ms: 0 }, 'a never-read tab is a full attach, with its cause');
  assert.equal(byName('chat.restore.rest_done').fields.opened, 1);
});

test('a second reconnect issues one more hydrate, not one per tab', async () => {
  resetEvents();
  const { recovery, calls, open } = harness();
  await recovery.recover(context(), open, () => undefined);
  await recovery.recover(context(), open, () => undefined);
  assert.deepEqual(calls.resume, ['a', 'a']); assert.deepEqual(calls.open, ['a', 'a']);
});

test('a tab chosen while recovery runs is restored too, and nothing else', async () => {
  resetEvents();
  const { recovery, refs, calls, attach } = harness();
  const open = async (mutation, title, activate, guard) => {
    const id = mutation.conversation.conversation_id; attach(mutation); guard.check();
    if (id === 'a') { refs.desiredActive.current = 'c'; refs.selectionEpoch.current += 1; } // the person clicked c
  };
  await recovery.recover(context(), open, () => undefined);
  assert.deepEqual(calls.open, ['a', 'c']);
  assert.equal(calls.windowState.at(-1).active_conversation_id, 'c');
});

test('no saved active tab: nothing is resumed, every tab is still listed and the window state is saved', async () => {
  resetEvents();
  const { recovery, calls, open } = harness({ active: null });
  await recovery.recover(context(), open, (id) => calls.complete.push(id));
  assert.deepEqual(calls.resume, []); assert.deepEqual(calls.open, []);
  assert.equal(calls.windowState.length, 1); assert.deepEqual(calls.complete, [null]);
});

import assert from 'node:assert/strict';
import test from 'node:test';
import { events, load, resetEvents, stubs, typed } from './tabTestKit.mjs';

const timings = await load('./conversationOpenTimings.ts');
const { openSavedTab } = await import(await load('./conversationTabOpen.ts', {
  './attachTimeline': stubs.attachTimeline, './transcriptModel': stubs.transcriptModel, './conversationOpenTimings': timings,
}));

const ref = (value) => ({ current: value });
const dormant = (id) => ({ id, title: `Title ${id}`, attachment: null, hydrated: false, messages: [], stale: null });

/** The window tab hook's open dependencies: a dormant tab 'd' next to an open tab 'a' that is the active one. */
function harness({ resume, hydrateFails = false, managed = false } = {}) {
  const calls = { resume: [], hydrate: [], guarded: [], activate: [], forget: [], announce: [], failures: [], opening: [], uiEvents: [] };
  const current = ref({ a: { ...dormant('a'), attachment: { attachment_id: 'att-a' }, hydrated: true }, d: dormant('d') });
  const deps = {
    client: {
      conversationResume: async ({ conversation_id: id }) => {
        calls.resume.push(id);
        if (resume) await resume(id);
        return { conversation: { conversation_id: id }, attachment: { attachment_id: `att-${id}`, attachment_revision: 1 } };
      },
      uiEvent: async (event) => { calls.uiEvents.push(event); },
    },
    readyRef: ref({}), current, order: ref(['a', 'd']), selectionEpoch: ref(0), inflight: new Map(),
    capture: () => ({ check() {}, isCurrent: () => true, selectionEpoch: 0 }),
    hydrate: async (id) => {
      calls.hydrate.push(id);
      current.current = { ...current.current, [id]: hydrateFails ? { ...current.current[id], stale: 'Saved conversation could not be loaded.' }
        : { ...current.current[id], hydrated: true, messages: [{}] } };
    },
    hydrateGuarded: managed ? async (id) => { calls.guarded.push(id); await deps.hydrate(id); } : undefined,
    openMutation: async (mutation, title) => {
      const id = mutation.conversation.conversation_id;
      current.current = { ...current.current, [id]: { ...current.current[id], attachment: mutation.attachment, hydrated: false } };
      await (deps.hydrateGuarded ?? deps.hydrate)(id);
    },
    activate: (id) => { deps.selectionEpoch.current += 1; calls.activate.push(id); },
    setOpening: (id, on) => calls.opening.push(`${id}:${on}`),
    setFailure: (id, message) => calls.failures.push([id, message]),
    forget: (id) => calls.forget.push(id),
    announce: (text) => calls.announce.push(text),
  };
  return { deps, calls, current };
}
const opened = () => events().filter((entry) => entry.event === 'chat.tab.opened');

test('selecting a dormant tab opens it once through resume, open and hydrate, then activates it', async () => {
  resetEvents();
  const { deps, calls, current } = harness();
  await openSavedTab(deps, 'd');
  assert.deepEqual(calls.resume, ['d']); assert.deepEqual(calls.hydrate, ['d']);
  assert.deepEqual(calls.activate, ['d']);
  assert.deepEqual(calls.opening, ['d:true', 'd:false'], 'the strip shows a loading state while it opens');
  assert.equal(current.current.d.hydrated, true);
  assert.deepEqual(calls.failures, [['d', null]], 'an earlier restore failure for this tab is cleared');
  const [event] = opened();
  assert.equal(event.conversationId, 'd'); assert.equal(event.fields.cold, true); assert.equal(event.fields.activated, true);
  for (const key of ['ms', 'ms_resume', 'ms_hydrate', 'ms_parts']) assert.equal(typeof event.fields[key], 'number', key);
});

test('two clicks on a tab that is still opening join one open', async () => {
  resetEvents();
  let release; const gate = new Promise((resolve) => { release = resolve; });
  const { deps, calls } = harness({ resume: () => gate });
  const first = openSavedTab(deps, 'd'), second = openSavedTab(deps, 'd');
  assert.equal(first, second);
  release(); await first;
  assert.deepEqual(calls.resume, ['d']); assert.deepEqual(calls.hydrate, ['d']); assert.deepEqual(calls.activate, ['d']);
  assert.equal(deps.inflight.size, 0);
});

test('a click on another tab while it opens keeps that choice: the opened tab does not take the view', async () => {
  resetEvents();
  let release; const gate = new Promise((resolve) => { release = resolve; });
  const { deps, calls, current } = harness({ resume: () => gate });
  const run = openSavedTab(deps, 'd');
  deps.selectionEpoch.current += 1; // the person chose another tab meanwhile
  release(); await run;
  assert.deepEqual(calls.activate, []);
  assert.equal(current.current.d.hydrated, true, 'it still finished opening and stays in the strip');
  assert.equal(opened()[0].fields.activated, false);
});

test('a tab that is attached but not yet loaded is loaded without a second resume (guarded in managed mode)', async () => {
  resetEvents();
  const { deps, calls, current } = harness({ managed: true });
  current.current = { ...current.current, d: { ...dormant('d'), attachment: { attachment_id: 'att-main' } } };
  await openSavedTab(deps, 'd');
  assert.deepEqual(calls.resume, []); assert.deepEqual(calls.guarded, ['d']); assert.deepEqual(calls.activate, ['d']);
});

test('a failed open keeps the person where they were and hands the tab to the saved-tab retry', async () => {
  resetEvents();
  const { deps, calls } = harness({ resume: async () => { throw typed('ERR-HOST-BUSY', 'The host is busy.'); } });
  await openSavedTab(deps, 'd');
  assert.deepEqual(calls.activate, []); assert.deepEqual(calls.hydrate, []); assert.deepEqual(calls.forget, []);
  assert.deepEqual(calls.failures, [['d', 'The host is busy.']], 'restoreFailures -> unavailableTabs -> useSavedTabRetry');
  assert.equal(calls.announce.length, 1); assert.match(calls.announce[0], /The host is busy\./);
  assert.equal(calls.uiEvents[0].event, 'chat.tab.open_failed'); assert.equal(calls.uiEvents[0].cause, 'ERR-HOST-BUSY');
  assert.deepEqual(calls.opening, ['d:true', 'd:false']);
  assert.equal(deps.inflight.size, 0, 'a later click tries again');
});

test('a hydrate the journal recorded as failed counts as a failed open', async () => {
  resetEvents();
  const { deps, calls } = harness({ hydrateFails: true });
  await openSavedTab(deps, 'd');
  assert.deepEqual(calls.activate, []);
  assert.deepEqual(calls.failures, [['d', 'Saved conversation could not be loaded.']]);
});

test('a conversation the host says is gone is removed from the window, not retried', async () => {
  resetEvents();
  const { deps, calls } = harness({ resume: async () => { throw typed('ERR-CONVERSATION-MISSING', 'gone'); } });
  await openSavedTab(deps, 'd');
  assert.deepEqual(calls.forget, ['d']); assert.deepEqual(calls.failures, []); assert.deepEqual(calls.announce, []);
});

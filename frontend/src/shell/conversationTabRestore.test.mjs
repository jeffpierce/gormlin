import assert from 'node:assert/strict';
import test from 'node:test';
import { events, load, resetEvents, stubs, typed } from './tabTestKit.mjs';

const timings = await load('./conversationOpenTimings.ts');
const { restoreTabs } = await import(await load('./conversationTabRestore.ts', {
  './conversationControllerState': stubs.controllerState, './attachTimeline': stubs.attachTimeline,
  './transcriptModel': stubs.transcriptModel, './conversationOpenTimings': timings,
}));

const ref = (value) => ({ current: value });
const row = (id, title) => ({ conversation_id: id, title, standing_agent_id: 'agent:prime:main', head_id: `head-${id}`, generation: 1 });

/** The window tab hook's restore dependencies, with every host call counted. */
function harness({ ids, active, resume, rows = ids.map((id) => row(id, `Title ${id}`)) }) {
  const calls = { resume: [], hydrate: [], saves: [], catalog: 0 };
  const current = ref({});
  const view = { order: [], failures: {}, settled: false, activeID: null };
  const deps = {
    client: {
      conversationWindowStateRead: async () => ({ initialized: true, tabs: ids.map((id) => ({ conversation_id: id })), active_conversation_id: active }),
      conversationResume: async ({ conversation_id: id }) => {
        calls.resume.push(id);
        if (resume) await resume(id);
        return { conversation: { conversation_id: id }, attachment: { attachment_id: `att-${id}`, attachment_revision: 1 } };
      },
      uiEvent: async () => undefined,
    },
    readyRef: ref({ conversation_id: 'main-id', attachment: null }),
    current,
    write: (update) => { current.current = update(current.current); },
    hydrate: async (id) => {
      calls.hydrate.push(id);
      current.current = { ...current.current, [id]: { ...current.current[id], hydrated: true, messages: [{}, {}, {}] } };
    },
    refresh: async () => { calls.catalog += 1; return rows; },
    capture: () => ({ check() {}, isCurrent: () => true, selectionEpoch: 0 }),
    openMutation: async (mutation, title) => {
      const id = mutation.conversation.conversation_id;
      current.current = { ...current.current, [id]: { id, title, attachment: mutation.attachment, hydrated: false, messages: [] } };
      await deps.hydrate(id);
    },
    save: (saved, activeId) => calls.saves.push({ ids: [...saved], active: activeId }),
    setOrder: (list) => { deps.order.current = [...list]; view.order = [...list]; },
    setSettled: (value) => { view.settled = typeof value === 'function' ? value(view.settled) : value; },
    setStateError: () => undefined,
    setRestoreFailures: (update) => { view.failures = typeof update === 'function' ? update(view.failures) : update; },
    setActiveID: (id) => { view.activeID = id; },
    activeID: ref(null), order: ref([]), selectionEpoch: ref(0), membershipIntents: ref([]),
    desiredActive: ref(null), stateAvailable: ref(false), restoring: ref(false),
  };
  return { deps, calls, view, current };
}
const named = (name) => events().filter((entry) => entry.event === name);

test('restore with four saved tabs lists all four and resumes and hydrates only the active one', async () => {
  resetEvents();
  const { deps, calls, view, current } = harness({ ids: ['a', 'b', 'c', 'd'], active: 'b' });
  await restoreTabs(deps);

  assert.deepEqual(calls.resume, ['b'], 'one conversationResume, for the active tab');
  assert.deepEqual(calls.hydrate, ['b'], 'one hydrate, for the active tab');
  assert.deepEqual(view.order, ['a', 'b', 'c', 'd'], 'every saved tab stays in the strip');
  assert.equal(view.activeID, 'b');
  assert.equal(view.settled, true);
  assert.equal(calls.catalog, 1, 'the catalog is read once, only to name the tabs');
  for (const id of ['a', 'c', 'd']) {
    assert.equal(current.current[id].attachment, null, `${id} is dormant: not attached`);
    assert.equal(current.current[id].hydrated, false, `${id} is dormant: not hydrated`);
    assert.equal(current.current[id].title, `Title ${id}`, `${id} is named from the catalog`);
  }
  assert.equal(current.current.b.hydrated, true);

  const [listed] = named('chat.restore.tabs_listed');
  assert.equal(listed.fields.tabs, 4); assert.equal(listed.fields.opened, 1); assert.equal(typeof listed.fields.ms, 'number');
  const [hydrated] = named('chat.restore.active_hydrated');
  assert.equal(hydrated.conversationId, 'b');
  for (const key of ['ms', 'ms_resume', 'ms_hydrate', 'ms_parts']) assert.equal(typeof hydrated.fields[key], 'number', key);
  assert.equal(hydrated.fields.transcript_messages, 3);
  const [done] = named('chat.restore.rest_done');
  assert.equal(done.fields.tabs, 4); assert.equal(done.fields.opened, 1);
  assert.deepEqual(events().map((entry) => entry.event).filter((name) => name.startsWith('chat.restore.')),
    ['chat.restore.started', 'chat.restore.tabs_listed', 'chat.restore.active_resumed', 'chat.restore.active_hydrated', 'chat.restore.rest_done']);
});

test('restore with no saved active tab opens nothing and still lists every tab', async () => {
  resetEvents();
  const { deps, calls, view } = harness({ ids: ['a', 'b'], active: null });
  await restoreTabs(deps);
  assert.deepEqual(calls.resume, []); assert.deepEqual(calls.hydrate, []);
  assert.deepEqual(view.order, ['a', 'b']); assert.equal(view.activeID, null);
  assert.equal(named('chat.restore.tabs_listed')[0].fields.opened, 0);
});

test('an active tab that fails to open keeps the saved-tab retry state and leaves the other tabs listed', async () => {
  resetEvents();
  const { deps, calls, view, current } = harness({ ids: ['a', 'b', 'c'], active: 'b',
    resume: async () => { throw typed('ERR-HOST-BUSY', 'The host is busy.'); } });
  await restoreTabs(deps);
  assert.deepEqual(calls.resume, ['b']); assert.deepEqual(calls.hydrate, []);
  assert.equal(view.failures.b, 'The host is busy.', 'useSavedTabRetry / unavailableTabs read this');
  assert.equal(view.activeID, null);
  assert.deepEqual(view.order, ['a', 'b', 'c']);
  assert.equal(current.current.a.attachment, null);
  assert.equal(named('chat.restore.active_hydrated')[0].fields.ok, false);
});

test('an active tab the host says is gone leaves the window; the other tabs stay', async () => {
  resetEvents();
  const { deps, calls, view } = harness({ ids: ['a', 'b'], active: 'b',
    resume: async () => { throw typed('ERR-CONVERSATION-MISSING', 'gone'); } });
  await restoreTabs(deps);
  assert.deepEqual(view.order, ['a']);
  assert.deepEqual(calls.saves.at(-1), { ids: ['a'], active: null });
  assert.deepEqual(view.failures, {});
});

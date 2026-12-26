import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { useUsageDialog } = await vite.ssrLoadModule('/src/shell/useUsageDialog.ts');
const { useActiveGoal } = await vite.ssrLoadModule('/src/shell/useActiveGoal.ts');
const { useGlobalWorkObservation } = await vite.ssrLoadModule('/src/shell/useGlobalWorkObservation.ts');
const { GoalPanel } = await vite.ssrLoadModule('/src/shell/GoalPanel.tsx');
const { Composer } = await vite.ssrLoadModule('/src/shell/Composer.tsx');
const { BoardPaneConversation } = await vite.ssrLoadModule('/src/shell/BoardPaneConversation.tsx');
const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
const { useConversationDraftStore } = await vite.ssrLoadModule('/src/shell/useConversationDraftStore.ts');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
let composerRenders = 0;
const composerBody = Composer.type;
Composer.type = (props) => { composerRenders += 1; return composerBody(props); };
let transcriptRenders = 0;
const transcriptBody = Transcript.type;
Transcript.type = (props) => { transcriptRenders += 1; return transcriptBody(props); };
const composerProps = { defaultValue: '', modelLabel: 'Model', effortLevel: null, effortOverride: '', effortSource: 'fallback',
  accessTier: null, noHost: false, onValueChange: () => undefined, onSend: () => true };

const coordinate = { conversation_id: 'chat', standing_agent_id: 'agent', head_id: 'head', generation: 0 };
const counters = { input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
  reasoning_tokens: 0, total_tokens: 0 };
const usage = (stamp, input = 0) => ({ calendar_date: '2026-11-30', calendar_timezone: 'local', providers: [], agents: [], sessions: [], lanes: [],
  live: { as_of: stamp, scope: 'current_host', active_sessions: 0, active_operations: 0, selected_binding: null, selected_metadata: null, reason: 'idle' },
  context_window: { status: 'unavailable', reason: 'no_request_observed', conversation_id: 'chat' },
  revision: 'stable', as_of: stamp, window_start: '2026-11-30T00:00:00Z', window_end: '2026-12-01T00:00:00Z', timezone: 'UTC', filter: {},
  totals: { counters: { ...counters, input_tokens: input }, token_coverage: { input_gap_attempts: 0, output_gap_attempts: 0, pending_attempts: 0 },
    attempts: 0, calls: 0, unmarked_calls: 0, effect_attempts: 0, complete_attempts: 0, partial_attempts: 0, unobserved_attempts: 0 },
  buckets: [], attempts: [], plan_credits: [], allowances: [], next_cursor: '' });
const goal = (state = 'active', updated = '10:00') => ({ goal_id: 'goal', revision: 1, state, updated_at: updated,
  spec: { objective: 'finish the task', steps: [{ text: 'ship', status: 'pending' }] },
  target: { current: coordinate, original: coordinate }, runs: [], created_at: '09:00' });

test('production usage and goal hooks skip timestamp-only replies and commit visible changes', async () => {
  let currentUsage = usage('10:00');
  let currentGoal = goal();
  let currentWork = { running: 0, holds: 0, unobserved: 0, as_of: '2026-11-30T10:00:00Z', scope: 'host-active-work', completeness: 'active-only', operations: [] };
  const subscriptions = new Set();
  const client = {
    subscribeEvents(callback) { subscriptions.add(callback); return () => subscriptions.delete(callback); },
    subscribeHostReady: () => () => undefined,
    uiEvent: async () => undefined,
    readConfig: async () => ({ general: { context_compaction: undefined } }),
    usageSummary: async () => structuredClone(currentUsage),
    readGoals: async () => ({ goals: [structuredClone(currentGoal)] }),
    globalWorkCounts: async () => structuredClone(currentWork),
  };
  const shell = { usageModalOpen: false, setUsageModalOpen: (open) => { shell.usageModalOpen = open; } };
  const ref = React.createRef();
  const ready = { global_work_counts: { running: 0, holds: 0, unobserved: 0, operations: [] } };
  let controllers = {};
  const write = (update) => { const next = update(controllers); if (next !== controllers) controllers = next; };
  let commits = 0;
  function Probe() {
    const [, bump] = React.useState(0);
    const usageState = useUsageDialog({ shell, client, policyClient: client, conversationId: 'chat' });
    const goalState = useActiveGoal(client, true, coordinate, 'stable-transcript', false);
    const workState = useGlobalWorkObservation(client, ready, controllers, write);
    React.useImperativeHandle(ref, () => ({ usageState, goalState, workState, rerender: () => bump((value) => value + 1) }), [usageState, goalState, workState]);
    return React.createElement(React.Fragment, null,
      React.createElement(GoalPanel, { active: goalState, onOpenRun: () => undefined }),
      React.createElement(Composer, composerProps));
  }
  const root = createRoot(document.getElementById('root'));
  const settle = () => new Promise((resolve) => setImmediate(resolve));
  try {
    await act(async () => {
      flushSync(() => root.render(React.createElement(React.Profiler, { id: 'reply-hooks', onRender: () => { commits += 1; } }, React.createElement(Probe))));
      await settle(); await settle();
      await new Promise((resolve) => setTimeout(resolve, 25));
    });
    assert.ok(ref.current.usageState.ambientTodayReply);
    assert.ok(ref.current.goalState.goal);
    assert.equal(ref.current.workState.counts.as_of, '2026-11-30T10:00:00Z');
    const composerRendersAtStart = composerRenders;
    let before = commits;

    currentUsage = usage('10:01'); // Both read clocks move; visible usage is unchanged.
    await act(async () => { await ref.current.usageState.refreshAmbient(); });
    assert.equal(commits, before, 'the production usage hook does not commit a timestamp-only reply');

    currentGoal = goal('active', '10:01'); // Updated-at is not drawn by the chat goal panel.
    await act(async () => { await ref.current.goalState.refresh(); });
    assert.equal(commits, before, 'the production goal hook ignores a changed persistence timestamp');

    currentUsage = usage('10:02', 42);
    await act(async () => { await ref.current.usageState.refreshAmbient(); });
    assert.ok(commits > before, 'visible usage changes commit through the production hook');
    assert.equal(ref.current.usageState.stripProps.todayInput, 42);
    before = commits;

    currentGoal = goal('paused', '10:02');
    await act(async () => { await ref.current.goalState.refresh(); });
    assert.ok(commits > before, 'visible goal state changes commit through the production hook');
    assert.equal(ref.current.goalState.goal.state, 'paused');
    assert.equal(composerRenders, composerRendersAtStart, 'a visible goal update rerenders GoalPanel without rerendering Composer');

    client.applyGoal = async () => ({ follow_up_failure: { cause: 'old child unavailable' } });
    await act(async () => { ref.current.goalState.control('stop'); await settle(); });
    assert.match(ref.current.goalState.error, /old child unavailable/);
    currentGoal = { ...goal(), goal_id: 'replacement' };
    await act(async () => { await ref.current.goalState.refresh(); });
    assert.equal(ref.current.goalState.error, null, 'a new goal must not inherit Stop errors');

    let reply;
    client.applyGoal = () => new Promise((resolve) => { reply = resolve; });
    await act(async () => { ref.current.goalState.control('stop'); });
    assert.equal(ref.current.goalState.busy, true);
    currentGoal = { ...goal(), goal_id: 'another' };
    await act(async () => { await ref.current.goalState.refresh(); });
    assert.equal(ref.current.goalState.busy, false);
    await act(async () => { reply({ follow_up_failure: { cause: 'late failure' } }); await settle(); });
    assert.equal(ref.current.goalState.error, null, 'a late response belongs to its original goal');

    await new Promise((resolve) => setTimeout(resolve, 1050)); // The production topic reader enforces a one-second push gap.
    before = commits;
    currentUsage = usage('10:03', 42); currentWork = { ...currentWork, as_of: '2026-11-30T10:03:00Z' };
    await act(async () => {
      for (const callback of subscriptions) callback({ schema_version: 'gormlin.state.changed.v1',
        payload: { topic: 'global_work', scope: 'host-active-work', sequence: 1 } });
      await new Promise((resolve) => setTimeout(resolve, 25));
    });
    assert.equal(commits, before, 'a timestamp-only global-work push while usage detail is closed commits no state');
    assert.equal(ref.current.usageState.modalProps.usageRefreshKey, 0);

    await act(async () => { shell.usageModalOpen = true; ref.current.rerender(); await settle(); });
    currentUsage = usage('10:04', 42);
    before = commits;
    await act(async () => { await ref.current.usageState.refreshAmbient(); });
    assert.ok(commits > before, 'with the Usage dashboard open, the shown as_of timestamp updates');
    assert.equal(ref.current.usageState.ambientTodayReply.as_of, '10:04');

    const boardRef = React.createRef();
    function BoardProbe() {
      const current = React.useRef({ chat: { id: 'chat', draft: 'typed in chat' } });
      const drafts = useConversationDraftStore(current, (id, update) => { const item = current.current[id]; if (item) current.current[id] = update(item); });
      React.useImperativeHandle(boardRef, () => ({ drafts }), [drafts]);
      const view = { id: 'chat', title: 'Chat', note: null, messages: [], draft: '', draftStore: drafts.storeFor('chat'), images: [],
        modelLabel: 'Model', selectedRouteModel: null, modelChoicePending: true, agentId: 'agent:prime:main', waitingReply: null };
      return React.createElement(BoardPaneConversation, { view, inbox: { chips: [], busy: false }, noHost: false, starting: false,
        onSend: () => undefined, onStop: () => undefined, onDraft: (text) => drafts.setDraft('chat', text), onGiveBack: () => undefined, renderToolCall: () => null });
    }
    await act(async () => { flushSync(() => root.render(React.createElement(BoardProbe))); await settle(); });
    const editor = document.querySelector('#root [contenteditable="true"]');
    assert.equal(editor.textContent, 'typed in chat', 'the mounted Board composer seeds from the current shared draft, not its empty state snapshot');
    const boardTranscriptRenders = transcriptRenders;
    await act(async () => { boardRef.current.drafts.setDraft('chat', 'typed in board'); await settle(); });
    assert.equal(editor.textContent, 'typed in board');
    assert.equal(transcriptRenders, boardTranscriptRenders, 'a Board composer draft update rerenders only its subscribed composer');
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close();
    dom.window.close();
  }
});

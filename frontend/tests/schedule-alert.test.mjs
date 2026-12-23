import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div><div id="page" style="overflow-y: hidden"><div id="panel" style="overflow-y: auto"><section id="agent-heartbeats" tabindex="-1"></section></div></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const { alertDestination, ALERT_DESTINATION_LABEL } = await vite.ssrLoadModule('/src/control-plane/alertDestination.ts');
const { alertPresentation } = await vite.ssrLoadModule('/src/control-plane/alertPresentation.ts');
const { useAgentFocus } = await vite.ssrLoadModule('/src/admin/useAgentFocus.ts');
const { HeartbeatPanel } = await vite.ssrLoadModule('/src/admin/HeartbeatPanel.tsx');
// The panel shows 400 of 2000 px and starts 100 px down a page that is clipped, not scrollable; the heartbeats start 350 px
// down the panel, still inside it. As in a browser, scrollIntoView also moves the clipped page.
const page = document.getElementById('page'); const panel = document.getElementById('panel'); const heartbeats = document.getElementById('agent-heartbeats');
for (const [element, client, full] of [[page, 500, 580], [panel, 400, 2000]]) {
  Object.defineProperties(element, { clientHeight: { value: client }, scrollHeight: { value: full } });
}
panel.getBoundingClientRect = () => ({ top: 100 - page.scrollTop });
heartbeats.getBoundingClientRect = () => ({ top: 450 - page.scrollTop - panel.scrollTop });
heartbeats.scrollIntoView = () => { panel.scrollTop = 350; page.scrollTop = 80; };
const settle = () => new Promise((resolve) => setTimeout(resolve, 40));

const event = {
  id: 'schedule-run:s:o', event_kind: 'schedule:run_failed', source: 'schedules', standing_agent_id: 'agent:b', observed_at: '2026-12-10T16:30:00Z',
  title: 'Sandy: "Morning report"', reason: 'The safety filter stopped this reply. Category: Cyber', notice_title: 'A scheduled run did not finish', notice_body: 'Sandy: "Morning report". The safety filter stopped this reply.',
};

async function mounted(element, check) {
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(element)); await settle(); });
    await check(async (next) => act(async () => { flushSync(() => root.render(next)); await settle(); }));
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
  }
}

test('a scheduled run alert opens its schedule and shows the host words', () => {
  assert.equal(ALERT_DESTINATION_LABEL[alertDestination(event)], 'View schedule');
  const shown = alertPresentation(event);
  assert.equal(shown.title, 'A scheduled run did not finish');
  assert.equal(shown.body, event.notice_body);
  assert.equal(shown.details, event.reason);
});

test('opening the schedule selects its agent once the roster is read, and never over unsaved edits', async () => {
  const agents = [{ standing_agent_id: 'agent:a', display_name: 'A' }, { standing_agent_id: 'agent:b', display_name: 'B' }];
  const chosen = []; const said = []; let handled = 0;
  function Probe({ busy = false, touched = false, focusAgent = 'agent:b' }) {
    const choose = React.useCallback(async (agent) => { chosen.push(agent.standing_agent_id); return true; }, []);
    const done = React.useCallback(() => { handled += 1; }, []);
    const say = React.useCallback((text) => { said.push(text); }, []);
    useAgentFocus({ focusAgent, onAgentFocused: done, agents, busy, touched, selectedId: 'agent:a', choose, setStatus: say });
    return null;
  }
  await mounted(React.createElement(Probe, { busy: true }), async (render) => {
    assert.deepEqual([chosen.length, handled], [0, 0]);
    await render(React.createElement(Probe, {}));
    assert.deepEqual([chosen, handled], [['agent:b'], 1]);
    assert.equal(document.activeElement.id, 'agent-heartbeats');
    assert.deepEqual([panel.scrollTop, page.scrollTop], [350, 0], 'only the panel scrolls, to the heartbeats');
  });
  await mounted(React.createElement(Probe, { touched: true }), async () => {
    assert.deepEqual(chosen, ['agent:b']);
    assert.match(said.join(' '), /Save or reload this agent first, then choose B/);
  });
});

test('the panel keeps the last bad run while a newer run is queued', async () => {
  const schedule = {
    schema_version: 'gormlin.heartbeat.schedule.v1', schedule_id: 's', principal_id: 'p', revision: 1, standing_agent_id: 'agent', destination: { conversation_id: 'c', standing_agent_id: 'agent' },
    expected_config_revision: 1, interval_seconds: 1800, prompt: { blocks: [{ type: 'text', text: 'Morning report' }] }, enabled: true, next_due_at: '2026-12-12T16:30:00Z',
    last_due_sequence: 2, last_occurrence_id: 'newer', last_hold_reason: 'wake_admission_failed: context deadline exceeded',
    bad_run: { first_occurrence_id: 'older', since: '2026-12-10T16:45:00Z', occurrence_id: 'older', resolution: 'held', reason: 'wake_admission_failed: context deadline exceeded' },
    created_at: '2026-12-01T11:00:00Z', updated_at: '2026-12-11T16:30:00Z',
  };
  const client = { heartbeatList: async () => [schedule], heartbeatOccurrences: async () => ({ occurrences: [], has_more: false }), subscribeEvents: () => () => undefined, uiEvent: async () => undefined };
  await mounted(React.createElement(HeartbeatPanel, { client, agentID: 'agent', topology: {} }), async () => {
    assert.match(document.getElementById('root').textContent, /The last bad run was held: wake admission failed: context deadline exceeded/);
  });
});

test.after(async () => { await vite.close(); dom.window.close(); });

import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { HeartbeatPanel } = await vite.ssrLoadModule('/src/admin/HeartbeatPanel.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const schedule = {
  schema_version: 'gormlin.heartbeat.schedule.v1', schedule_id: 'schedule-a', principal_id: 'agent',
  revision: 1, standing_agent_id: 'agent', destination: { conversation_id: 'conversation-a', standing_agent_id: 'agent' },
  expected_config_revision: 1, interval_seconds: 1800, prompt: { blocks: [{ type: 'text', text: 'Check status' }] },
  enabled: true, next_due_at: '2026-12-01T12:00:00Z', last_due_sequence: 1, last_occurrence_id: 'occurrence-a',
  created_at: '2026-12-01T11:00:00Z', updated_at: '2026-12-01T11:00:00Z',
};
const occurrence = {
  schema_version: 'gormlin.heartbeat.occurrence.v1', occurrence_id: 'occurrence-a', principal_id: 'agent',
  schedule_id: 'schedule-a', schedule_revision: 1, due_sequence: 1, due_at: '2026-12-01T11:30:00Z',
  destination: { conversation_id: 'conversation-a', standing_agent_id: 'agent' }, expected_config_revision: 1,
  qualified_config_revision: 1, prompt: { blocks: [{ type: 'text', text: 'Check status' }] }, state: 'held',
  resolution: 'held', resolution_revision: 1, execution: { state: 'held', reason: 'restart_historical_provenance_unavailable' },
  created_at: '2026-12-01T11:30:00Z', updated_at: '2026-12-01T11:31:00Z',
};
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

test('mounted heartbeat panel omits restart provenance hedges and keeps release available', async () => {
  const client = {
    heartbeatList: async () => [schedule],
    heartbeatOccurrences: async () => ({ occurrences: [occurrence], has_more: false }),
    subscribeEvents: () => () => undefined,
    uiEvent: async () => undefined,
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(HeartbeatPanel, { client, agentID: 'agent', topology: {} }))); await settle(); });
    const history = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Read occurrence history');
    await act(async () => { history.click(); await settle(); });
    assert.match(document.getElementById('root').textContent,
      /Held after restart\. It may already have run; releasing it could run it again\./);
    assert.doesNotMatch(document.getElementById('root').textContent, /historical destination unavailable|prior effects unknown/);
    assert.ok([...document.querySelectorAll('button')].some((button) => button.textContent === 'Release occurrence 1'),
      'the occurrence release action remains available');
    const edit = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Edit heartbeat');
    await act(async () => { edit.click(); await settle(); });
    assert.match(document.getElementById('root').textContent, /Editing this heartbeat\./);
    assert.doesNotMatch(document.getElementById('root').textContent, /saved route fields remain historical provenance/);
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
  }
});

test('mounted heartbeat panel uses Held instead of the provenance fallback for an unknown execution state', async () => {
  const unknown = structuredClone(occurrence);
  unknown.execution.state = 'unrecognized';
  const client = {
    heartbeatList: async () => [schedule],
    heartbeatOccurrences: async () => ({ occurrences: [unknown], has_more: false }),
    subscribeEvents: () => () => undefined,
    uiEvent: async () => undefined,
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(HeartbeatPanel, { client, agentID: 'agent', topology: {} }))); await settle(); });
    const history = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Read occurrence history');
    await act(async () => { history.click(); await settle(); });
    const shown = document.getElementById('root').textContent;
    assert.match(shown, /Held/);
    assert.doesNotMatch(shown, /Historical provenance unavailable; prior effects unknown/);
    assert.ok([...document.querySelectorAll('button')].some((button) => button.textContent === 'Release occurrence 1'));
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
  }
});

test.after(async () => { await vite.close(); dom.window.close(); });

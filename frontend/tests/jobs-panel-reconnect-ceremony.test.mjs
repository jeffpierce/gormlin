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
const { JobsPanel } = await vite.ssrLoadModule('/src/jobs/JobsPanel.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const settle = () => new Promise((resolve) => setTimeout(resolve, 150));

test('JobsPanel refreshes on reconnect without pane warnings and uses one disconnected line', async () => {
  const job = { job_id: 'job-3', job_attempt_id: 'attempt-3', state: 'running', outcome: '', control_revision: 1,
    reason_code: '', command: { command: 'long-task' }, producer: {} };
  const makeClient = (host, list) => ({
    hostState: () => host,
    subscribeHostReady: () => () => undefined,
    jobsList: list,
    jobsStatus: async () => ({ job, actions: [], output_unavailable: true }),
    jobsOutput: async () => { throw new Error('output should be unavailable'); },
    jobsActions: async () => ({ actions: [] }),
    jobsGoalChoices: async () => ({ goals: [] }),
    uiEvent: () => undefined,
    subscribeEvents: () => () => undefined,
    jobsHeldResults: async () => ({ results: [] }),
  });
  let listCalls = 0;
  const first = makeClient('connected', async () => { listCalls += 1; return { jobs: [job] }; });
  const root = createRoot(document.getElementById('root'));
  let releaseReconnect;
  const reconnectRead = new Promise((resolve) => { releaseReconnect = resolve; });
  let reconnectCalls = 0;
  const reconnecting = makeClient('connected', () => { reconnectCalls += 1; return reconnectRead; });
  const disconnected = makeClient('no-host', async () => ({ jobs: [job] }));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client: first }))); await settle(); });
    assert.ok(listCalls > 0);
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client: reconnecting }))); });
    assert.ok(reconnectCalls > 0, 'the new host is queried automatically');
    assert.doesNotMatch(document.getElementById('root').textContent, /host connection changed/i);
    releaseReconnect({ jobs: [job] });
    await act(async () => { await reconnectRead; await settle(); });
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client: disconnected }))); await settle(); });
    const text = document.getElementById('root').textContent;
    assert.equal((text.match(/Reconnecting/g) || []).length, 1);
    assert.doesNotMatch(text, /native host is unavailable/i);
  } finally {
    releaseReconnect({ jobs: [] });
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

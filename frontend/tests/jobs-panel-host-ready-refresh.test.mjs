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
const settle = () => new Promise((resolve) => setTimeout(resolve, 200));

test('JobsPanel re-reads list and selected status when the same client becomes host-ready', async () => {
  let host = 'connected';
  let listCalls = 0;
  let statusCalls = 0;
  const readyListeners = new Set();
  const running = { job_id: 'job-4', job_attempt_id: 'attempt-4', state: 'running', outcome: '', control_revision: 1, reason_code: '', command: { command: 'long-task' }, producer: {} };
  const terminal = { ...running, state: 'terminal', outcome: 'succeeded', control_revision: 2 };
  const client = {
    hostState: () => host,
    subscribeHostReady: (listener) => { readyListeners.add(listener); return () => readyListeners.delete(listener); },
    jobsList: async () => ({ jobs: [++listCalls === 1 ? running : terminal] }),
    jobsStatus: async () => ({ job: ++statusCalls === 1 ? running : terminal, actions: [], output_unavailable: true }),
    jobsOutput: async () => { throw new Error('output should be unavailable'); },
    jobsActions: async () => ({ actions: [] }),
    jobsGoalChoices: async () => ({ goals: [] }),
    uiEvent: () => undefined,
    subscribeEvents: () => () => undefined,
    jobsHeldResults: async () => ({ results: [] }),
  };
  const root = createRoot(document.getElementById('root'));
  const text = () => document.getElementById('root').textContent;
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client }))); await settle(); });
    assert.ok(listCalls > 0);
    await act(async () => { [...document.querySelectorAll('button')].find((button) => button.textContent === 'Refresh selected job').click(); await settle(); });
    assert.ok(statusCalls > 0);
    assert.match(text(), /running/);

    host = 'no-host';
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client }))); await settle(); });
    assert.equal((text().match(/Reconnecting/g) || []).length, 1);
    assert.doesNotMatch(text(), /No job status observation is available/);
    const beforeList = listCalls;
    const beforeStatus = statusCalls;

    host = 'connected';
    await act(async () => { for (const listener of readyListeners) listener({}); await settle(); });
    assert.ok(listCalls > beforeList, 'host-ready re-reads the jobs list on the same client');
    assert.ok(statusCalls > beforeStatus, 'host-ready re-reads the selected job status on the same client');
    assert.match(text(), /terminal/);
    assert.doesNotMatch(text(), /No job status observation is available/);
    assert.doesNotMatch(text(), /Reconnecting/);
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

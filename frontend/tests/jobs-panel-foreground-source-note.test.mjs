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

test('foreground result omits source-evidence bookkeeping text', async () => {
  const job = { job_id: 'job-2', job_attempt_id: 'attempt-2', state: 'terminal', outcome: 'succeeded', control_revision: 1,
    reason_code: '', command: { command: 'long-task' }, producer: {} };
  const client = {
    hostState: () => 'connected',
    subscribeHostReady: () => () => undefined,
    jobsList: async () => ({ jobs: [job] }),
    jobsStatus: async () => ({ job, actions: [], result_delivery: { state: 'held', reason_code: 'job_result_source_evidence_unavailable' }, output_unavailable: true }),
    jobsOutput: async () => { throw new Error('output should be unavailable'); },
    jobsActions: async () => ({ actions: [] }),
    jobsGoalChoices: async () => ({ goals: [] }),
    uiEvent: () => undefined,
    subscribeEvents: () => () => undefined,
    jobsHeldResults: async () => ({ results: [] }),
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client }))); await settle(); });
    await act(async () => { document.querySelector('.jobs__row')?.click(); await settle(); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /Not sent yet; retrying/);
    assert.doesNotMatch(text, /Original job source evidence is unavailable/);
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

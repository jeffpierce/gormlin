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

test('saved cancel receipt shows its outcome without replay identity or prior-progress notes', async () => {
  const job = { job_id: 'job-1', job_attempt_id: 'attempt-1', state: 'terminal', outcome: 'cancelled', control_revision: 1,
    reason_code: '', command: { command: 'long-task' }, producer: {} };
  const action = { state: 'observed_stopped', reason_code: '', replay_identity_observation: 'prior_target_identity_unknown',
    progress_observation: 'prior_progress_unknown', receipt: { action: 'cancel', command_id: 'cmd-1', receipt_id: 'receipt-1', waiter: null } };
  const client = {
    hostState: () => 'connected',
    subscribeHostReady: () => () => undefined,
    jobsList: async () => ({ jobs: [job] }),
    jobsStatus: async () => ({ job, actions: [action], output_unavailable: true }),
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
    assert.match(text, /Process stop observed/);
    assert.doesNotMatch(text, /prior use of this command identity cannot be verified|Earlier action progress is unavailable|inspect the earlier control history/);
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

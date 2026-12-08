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

// Dot's pass-4 blocker on PR #59: when both terminate requests fail, the host answers disposition stop_failed with a
// failed action (internal/jobcontrol control_cancel_file_bound_test.go asserts that reply). The panel must say the
// stop failed, never "Stop sent." or "already being stopped", on the first press and on a repeat.
test('a stop whose terminate request failed says it failed, never that it was sent', async () => {
  const job = { job_id: 'job-1', job_attempt_id: 'attempt-1', state: 'running', outcome: '', control_revision: 1,
    reason_code: '', command: { command: 'long-task' }, producer: {} };
  const failed = { state: 'failed', reason_code: 'receipt_not_saved', receipt: { action: 'cancel', command_id: 'cmd-1', receipt_id: '', waiter: null } };
  let presses = 0;
  const client = {
    hostState: () => 'connected',
    subscribeHostReady: () => () => undefined,
    jobsList: async () => ({ jobs: [job] }),
    jobsStatus: async () => ({ job, actions: [], output_unavailable: true }),
    jobsOutput: async () => { throw new Error('output should be unavailable'); },
    jobsActions: async () => ({ actions: [] }),
    jobsGoalChoices: async () => ({ goals: [] }),
    jobsCancel: async () => { presses++; return { job, action: failed, disposition: 'stop_failed' }; },
    uiEvent: async () => undefined,
    subscribeEvents: () => () => undefined,
    jobsHeldResults: async () => ({ results: [] }),
  };
  const root = createRoot(document.getElementById('root'));
  const stopButton = () => document.querySelector('button.jobs__cancel');
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client }))); await settle(); });
    await act(async () => { document.querySelector('.jobs__row')?.click(); await settle(); });
    for (const press of [1, 2]) {
      const button = stopButton();
      assert.ok(button, `no Cancel command button for press ${press}`);
      await act(async () => { button.click(); await settle(); });
      assert.equal(presses, press);
      const text = document.getElementById('root').textContent;
      assert.match(text, /the stop request failed\. Press Cancel command to try again\./);
      assert.ok(document.querySelector('.jobs__notice--error[role="alert"]'), 'the failure is not shown as an alert');
      assert.doesNotMatch(text, /Stop sent\.|already being stopped/);
    }
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

// Jeff, 00:36 PT Tue 2026-12-01: 'there is nothing held in jobs.' while the host held 19 results.
// The Deliver/Dismiss panel was mounted only inside the selected job's detail, and those jobs were
// pages back in the list, so the operator could not reach it. Held results must show on the Jobs
// panel itself, with no job selected and whatever the list page holds.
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
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));
const held = (job, result) => ({ job_id: job, result_id: result, parent_conversation_id: 'conversation', parent_operation_id: 'operation', held_cause: 'job_result_delivery_unknown', parent_status: { state: 'unreadable', cause: 'child_operation_identity_mismatch' } });

test('held results are reachable on the Jobs panel with no job selected and their jobs absent from the list page', async () => {
  const calls = []; let present = [held('ac19fab970d0dfce', 'result-a'), held('ba59ca648a726cc1', 'result-b')];
  const client = {
    hostState: () => 'connected',
    subscribeHostReady: () => () => undefined,
    jobsList: async () => ({ jobs: [] }),
    jobsStatus: async () => { throw new Error('no job is selected in this test'); },
    jobsOutput: async () => { throw new Error('no job is selected in this test'); },
    uiEvent: () => undefined,
    subscribeEvents: () => () => undefined,
    jobsHeldResults: async () => ({ results: present }),
    jobsHeldResultResolve: async (id, choice) => { calls.push([id, choice]); present = present.filter((row) => row.result_id !== id); return {}; },
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(JobsPanel, { client }))); await settle(); });
    const text = () => document.getElementById('root').textContent;
    const buttons = (name) => [...document.querySelectorAll('#root button')].filter((item) => item.getAttribute('aria-label') === name);
    assert.match(text(), /Results needing a choice/);
    assert.match(text(), /Result of job ac19fab9/);
    assert.match(text(), /Result of job ba59ca64/);
    assert.equal(buttons('Deliver to chat').length, 2);
    assert.equal(buttons('Dismiss').length, 2);
    await act(async () => { buttons('Dismiss')[0].click(); await settle(); });
    assert.deepEqual(calls, [['result-a', 'dismiss']]);
    assert.doesNotMatch(text(), /Result of job ac19fab9/, 'host refresh removed the dismissed result');
    assert.match(text(), /Result of job ba59ca64/);
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

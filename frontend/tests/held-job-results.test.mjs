import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { HeldJobResults } = await vite.ssrLoadModule('/src/jobs/HeldJobResults.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const row = { job_id: 'job', result_id: 'result', parent_conversation_id: 'conversation', parent_operation_id: 'operation', held_cause: 'job_result_delivery_unknown', parent_status: { state: 'active' } };
const settle = () => new Promise((resolve) => setTimeout(resolve, 10));

async function mount(client) {
  const root = createRoot(document.getElementById('root'));
  await act(async () => { flushSync(() => root.render(React.createElement(HeldJobResults, { client }))); await settle(); });
  return { root, button: (name) => [...document.querySelectorAll('#root button')].find((item) => item.getAttribute('aria-label') === name), text: () => document.getElementById('root').textContent };
}
async function unmount(root) { await act(async () => { flushSync(() => root.unmount()); }); }

test('deliver warns about duplicates, resolves once, and refreshes held results from the host', async () => {
  const calls = []; let present = true;
  const client = { jobsHeldResults: async () => { calls.push('read'); return { results: present ? [row] : [] }; }, jobsHeldResultResolve: async (id, choice) => { calls.push([id, choice]); present = false; return {}; } };
  const view = await mount(client);
  try {
    assert.match(view.text(), /chat may already have this result/i);
    assert.match(view.text(), /can add a duplicate/i);
    assert.ok(view.button('Deliver to chat')); assert.ok(view.button('Dismiss'));
    await act(async () => { view.button('Deliver to chat').click(); await settle(); });
    assert.deepEqual(calls, ['read', ['result', 'deliver'], 'read']);
    assert.equal(view.button('Deliver to chat'), undefined, 'host refresh removed the resolved result');
  } finally { await unmount(view.root); }
});

test('dismiss resolves through the host and refreshes the row', async () => {
  const calls = []; let present = true;
  const client = { jobsHeldResults: async () => ({ results: present ? [row] : [] }), jobsHeldResultResolve: async (id, choice) => { calls.push([id, choice]); present = false; return {}; } };
  const view = await mount(client);
  try {
    await act(async () => { view.button('Dismiss').click(); await settle(); });
    assert.deepEqual(calls, [['result', 'dismiss']]);
    assert.equal(view.button('Dismiss'), undefined, 'refreshed host state removed the dismissed result');
  } finally { await unmount(view.root); }
});

test('typed refusal shows a plain cause, refreshes, and leaves both choices usable without double sending', async () => {
  const calls = []; let refuse = true;
  const client = { jobsHeldResults: async () => ({ results: [row] }), jobsHeldResultResolve: async (id, choice) => {
    calls.push([id, choice]); if (refuse) { refuse = false; throw { code: 'ERR-JOB-CONFLICT', message: 'The held result cannot be delivered.', cause_detail: 'parent_work_ended' }; } return {};
  } };
  const view = await mount(client);
  try {
    await act(async () => { view.button('Deliver to chat').click(); view.button('Deliver to chat').click(); await settle(); });
    assert.deepEqual(calls, [['result', 'deliver']], 'synchronous double click sends one command');
    assert.match(view.text(), /conversation has ended, so this result can’t be delivered/i);
    assert.ok(view.button('Deliver to chat') && !view.button('Deliver to chat').disabled);
    assert.ok(view.button('Dismiss') && !view.button('Dismiss').disabled);
    await act(async () => { view.button('Dismiss').click(); await settle(); });
    assert.deepEqual(calls, [['result', 'deliver'], ['result', 'dismiss']], 'dismiss remains available after refusal');
  } finally { await unmount(view.root); await vite.close(); dom.window.close(); }
});

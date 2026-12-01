import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { LiveWorkerControls } = await vite.ssrLoadModule('/src/worker-control/LiveWorkerControls.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

test('worker stop shows a plain result without a retained-receipt disclosure or read button', async () => {
  const target = { principal_id: 'p', operation_id: 'op-1', provider: { phase: 'live' },
    host: { phase: 'provider_request', queued_corrections: 0 }, foreground_waiters: [] };
  const client = {
    queryLiveControl: async () => ({ target }),
    liveControlHistory: async () => ({ receipts: [] }),
    readLiveControl: async () => ({ command: undefined }),
    controlLive: async (input) => ({ command: { command_id: input.command_id, operation_id: input.operation_id, action: input.action,
      state: 'acknowledged', receipt_id: 'receipt-1', target, created_at: '', updated_at: '',
      result: { state: 'acknowledged', target, acknowledged: true, request_handed_off: false, local_cancellation_requested: false,
        issued: false, terminal_observed: false, no_effect: false, observed_provider: { phase: 'live' } } } }),
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(LiveWorkerControls, { client, operationId: 'op-1' }))); await settle(); });
    await act(async () => { [...document.querySelectorAll('button')].find((button) => button.textContent === 'Request Stop').click(); await settle(); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /Sent/);
    assert.doesNotMatch(text, /Retained control receipts|Read saved command|terminal outcome is not established|terminal outcome not yet observed|behavior is not verified/);
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
    await vite.close(); dom.window.close();
  }
});

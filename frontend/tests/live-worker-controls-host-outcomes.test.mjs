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

async function mountedOutcome(action, result, commandState, configure) {
  const waiter = { job_id: 'job-1', job_attempt_id: 'attempt-1', waiter_id: 'waiter-1', revision: 1 };
  const target = { principal_id: 'p', operation_id: 'op-1', provider: { phase: 'live' },
    host: { phase: 'provider_request', queued_corrections: 0 }, foreground_waiters: action === 'detach' ? [waiter] : [] };
  const client = {
    queryLiveControl: async () => ({ target }),
    controlLive: async (input) => ({ command: { command_id: input.command_id, operation_id: input.operation_id, action: input.action,
      state: commandState, receipt_id: 'receipt-1', target, created_at: '', updated_at: '', result: { ...result, target } } }),
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(LiveWorkerControls, { client, operationId: 'op-1' }))); await settle(); });
    await act(async () => { await configure?.(); });
    await act(async () => { [...document.querySelectorAll('button')].find((button) => button.textContent === ({ detach: 'Detach selected foreground job', steer: 'Send correction', stop: 'Request Stop' })[action]).click(); await settle(); });
    return document.getElementById('root').textContent;
  } finally {
    await act(async () => { flushSync(() => root.unmount()); });
  }
}

const baseResult = { state: 'acknowledged', request_handed_off: false, local_cancellation_requested: false,
  issued: false, acknowledged: false, terminal_observed: false, no_effect: false, observed_provider: { phase: 'live' } };

test('LiveWorkerControls renders host-shaped control outcomes plainly', async (t) => {
  try {
    await t.test('successful detach says Detached while the foreground job continues', async () => {
      const text = await mountedOutcome('detach', { ...baseResult, state: 'detached', disposition: 'acted', reason: 'transfer_receipt_observed' }, 'detached',
        async () => {
          const select = document.querySelector('select');
          select.value = 'waiter-1';
          select.dispatchEvent(new Event('change', { bubbles: true }));
          await settle();
        });
      assert.match(text, /Detached/);
      assert.doesNotMatch(text, /Failed: transfer_receipt_observed/);
    });

    await t.test('native stop failure with accepted local cancellation says Stopping', async () => {
      const text = await mountedOutcome('stop', { ...baseResult, local_cancellation_requested: true,
        failure: { source: 'native', code: 'native_stop_refused', message: 'native stop refused' } }, 'failed');
      assert.match(text, /Stopping/);
      assert.doesNotMatch(text, /Failed: native stop refused/);
    });

    await t.test('terminal failed status says it ended with a failure', async () => {
      const text = await mountedOutcome('stop', { ...baseResult, terminal_observed: true, terminal_status: 'failed' }, 'failed');
      assert.match(text, /Ended with a failure/);
      assert.doesNotMatch(text, /Stopped/);
    });

    await t.test('handed-off steer interrupted later still says Sent', async () => {
      const text = await mountedOutcome('steer', { ...baseResult, request_handed_off: true }, 'interrupted',
        async () => {
          const textarea = document.querySelector('textarea');
          const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLTextAreaElement.prototype, 'value').set;
          setter.call(textarea, 'Please correct the result');
          textarea.dispatchEvent(new Event('input', { bubbles: true }));
          await settle();
        });
      assert.match(text, /Sent/);
      assert.doesNotMatch(text, /Failed: interrupted/);
    });

    await t.test('no-effect terminal turn says Already ended', async () => {
      const text = await mountedOutcome('stop', { ...baseResult, no_effect: true, reason: 'turn_already_terminal' }, 'refused_no_effect');
      assert.match(text, /Already ended/);
      assert.doesNotMatch(text, /turn_already_terminal/);
    });
  } finally {
    await vite.close();
    dom.window.close();
  }
});

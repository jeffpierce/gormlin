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
const { SubscriptionPeriodComparison } = await vite.ssrLoadModule('/src/usage/SubscriptionPeriodComparison.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));
function setValue(element, value) {
  const prototype = element instanceof dom.window.HTMLSelectElement ? dom.window.HTMLSelectElement.prototype : dom.window.HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(prototype, 'value').set.call(element, value);
  element.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
  element.dispatchEvent(new dom.window.Event('change', { bubbles: true }));
}

const result = {
  account_id: 'account-a', vendor_id: 'VENDOR-OPENAI',
  period_start: '2026-10-01T00:00:00Z', period_end: '2026-11-01T00:00:00Z',
  usage_revision: 'r1', usage_captured_at: '2026-11-01T00:00:00Z',
  local_usage_scan_complete: true, local_observation_limitation: 'Local usage only.',
  observed_attempts: 1, mismatched_account_attempts: 0, mismatched_vendor_attempts: 0,
  complete_attempts: 1, partial_attempts: 0, unreported_attempts: 0,
  counters: { input_tokens: 10, output_tokens: 2, cache_read_tokens: 0, cache_write_tokens: 0, reasoning_tokens: 0, total_tokens: 12 },
  api_equivalent_attempts: 1, api_equivalent_unpriced_attempts: 1, api_equivalent_by_currency: [],
  charge_evidence_reason: 'no_fixed_charge_evidence_for_exact_account_period',
};
const accounts = [{ account_id: 'account-a', account_label: 'Account A', vendor_id: 'VENDOR-OPENAI' }];

test('mounted subscription comparison keeps the read error and retained result without a stale notice', async () => {
  let comparisons = 0;
  const client = {
    subscriptionChargeHistory: async () => ({ evidence: [], next_cursor: '' }),
    compareSubscriptionPeriod: async () => {
      comparisons += 1;
      if (comparisons > 1) throw new Error('Comparison source unavailable');
      return result;
    },
  };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(SubscriptionPeriodComparison, { client, accounts }))); });
    const [account, start, end] = document.querySelectorAll('select, input[type="date"]');
    await act(async () => {
      setValue(account, 'VENDOR-OPENAI\u0000account-a');
      setValue(start, '2026-10-01');
      setValue(end, '2026-11-01');
      await settle();
    });
    const compare = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Compare this period');
    await act(async () => { compare.click(); await settle(); });
    assert.match(document.getElementById('root').textContent, /1 matching local attempt/);
    await act(async () => { compare.click(); await settle(); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /Comparison source unavailable/);
    assert.match(text, /1 matching local attempt/);
    assert.doesNotMatch(text, /Showing the last successful charge history and comparison for this scope/);
  } finally { await act(async () => { flushSync(() => root.unmount()); }); }
});

test.after(async () => { await vite.close(); dom.window.close(); });

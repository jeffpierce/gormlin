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
const { CompatProbeResult } = await vite.ssrLoadModule('/src/admin/CompatProbeResult.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');

test('mounted probe result keeps the save outcome and numeric usage without provenance qualifiers', async () => {
  const counters = { input_tokens: 100, output_tokens: 20, cache_read_tokens: null, cache_write_tokens: null, reasoning_tokens: null, total_tokens: 120 };
  const report = { save_state: 'failed', command_id: 'probe-command', account_id: 'account-a', route_instance_id: 'route-a',
    observed_revision: 2, observed_generation: 1, observed_at: '2026-10-16T20:00:00Z', complete: false, steps_succeeded: false,
    host: 'api.example', model: 'model-a', model_count: 0, steps: [], dialect: [], attempts: [{ attempt_id: 'attempt-a', ordinal: 1,
      token_limit_param: 'max_tokens', http_status: 200, dispatched: true, valid_chunks: 1, usage_chunks: 1, stream_complete: false,
      usage_complete: false, provider_error: false, tool_result: 'unknown', counters, accounting_state: 'recorded', accounting_wait_ms: 0,
      accounting_budget_exceeded: false }] };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(CompatProbeResult, { report }))); await Promise.resolve(); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /Probe observations were not saved\./);
    assert.match(text, /Input: 100; output: 20; total: 120\./);
    assert.doesNotMatch(text, /Request evidence below shows what actually ran|no extra probe was run to repair it|not qualified final totals|does not erase earlier evidence/i);
  } finally { await act(async () => { flushSync(() => root.unmount()); }); }
});

test.after(async () => { await vite.close(); dom.window.close(); });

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
const { UsageHistoryPanel } = await vite.ssrLoadModule('/src/usage/UsageHistoryPanel.tsx');
const { UsageDashboard } = await vite.ssrLoadModule('/src/usage/UsageDashboard.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

const historyReply = {
  as_of: '2026-10-16T22:00:00Z', days: 30, from: '2026-09-16', to: '2026-10-16', timezone: 'UTC',
  points: [{ date: '2026-10-16', requests: 4, input_tokens: 80, output_tokens: 20, cost: {}, cost_coverage: { USD: 'unknown' },
    missing_input_requests: 0, missing_output_requests: 0, partial_cost_requests: 0, unpriced_cost_requests: 1,
    unknown_currency_cost_requests: 1, cost_not_applicable_requests: 0, partial_cost_by_currency: {}, unpriced_cost_by_currency: {}, coverage_complete: true }],
  currencies: ['USD'], requests: 4, unpriced_requests: 1, missing_input_requests: 0, missing_output_requests: 0,
  partial_cost_requests: 0, unknown_currency_cost_requests: 1, cost_not_applicable_requests: 0,
  unknown_date_lines: 0, unreadable_lines: 0, unreadable_files: 0, coverage_complete: true,
  budget_tokens: 100, budget_config_revision: 'r1', budget_as_of: '2026-10-16T21:59:00Z',
  session_replay_coverage: { complete: true, replay_months: 3, omitted_month_files: 0, unreadable_files: 0,
    unreadable_lines: 0, listing_failed: false, conversation_limit_reached: false },
  sessions_total: 1, sessions: [{ conversation_id: 'conversation-a', tokens: 85, percent: 85, observed_tokens: 85,
    estimated_tokens: null, counted_requests: 4, input_gap_requests: 0, output_gap_requests: 0, coverage: 'complete' }],
};

test('mounted usage views omit stale qualifiers but retain current refresh errors and billing evidence counts', async () => {
  const pending = [];
  const client = { usageHistory: () => new Promise((resolve, reject) => pending.push({ resolve, reject })) };
  const root = createRoot(document.getElementById('root'));
  try {
    await act(async () => { flushSync(() => root.render(React.createElement(UsageHistoryPanel, { client, refreshKey: 'first' }))); await settle(); });
    await act(async () => { pending[0].resolve(historyReply); await settle(); });
    await act(async () => { flushSync(() => root.render(React.createElement(UsageHistoryPanel, { client, refreshKey: 'second' }))); await settle(); });
    await act(async () => { pending[1].reject(new Error('source could not be read')); await settle(); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /Usage history failed:/);
    assert.doesNotMatch(text, /stale|Last reading:|retained values are not current|History and session standing are stale/i);
    assert.match(text, /unknown-currency cost evidence/);
    assert.match(text, /requests have unpriced cost evidence/);
  } finally { await act(async () => { flushSync(() => root.unmount()); }); }
});

test('mounted usage dashboard omits model-list staleness wording while showing its measured reading', () => {
  const counters = { input_tokens: 100, output_tokens: 20, cache_read_tokens: null, cache_write_tokens: null, reasoning_tokens: null, total_tokens: 120 };
  const totals = { counters, attempts: 1, calls: 1, unmarked_calls: 0, effect_attempts: 1, complete_attempts: 1, partial_attempts: 0, unobserved_attempts: 0 };
  const reply = {
    calendar_date: '2026-10-16', calendar_timezone: 'UTC', providers: [], agents: [], sessions: [], lanes: [],
    live: { as_of: '2026-10-16T22:00:00Z', scope: 'current_host', active_sessions: 0, active_operations: 0,
      selected_binding: null, selected_metadata: null, reason: 'idle' },
    context_window: { status: 'observed', reason: 'last_provider_request_historical', input_tokens: 100, window_tokens: 1000,
      usable_tokens: 900, reserve_tokens: 100, window_source: 'configured_window', window_source_reason: 'route_inventory_stale',
      model_id: 'model-a', observed_at: '2026-10-16T21:59:00Z' },
    revision: 'r1', as_of: '2026-10-16T22:00:00Z', window_start: '2026-10-16T00:00:00Z', window_end: '2026-10-17T00:00:00Z',
    timezone: 'UTC', filter: {}, totals, buckets: [], attempts: [], next_cursor: '', plan_credits: [], allowances: [],
  };
  const root = createRoot(document.getElementById('root'));
  try {
    act(() => { flushSync(() => root.render(React.createElement(UsageDashboard, { reply, selectedDateLabel: 'Today' }))); });
    const text = document.getElementById('root').textContent;
    assert.match(text, /Last observed request: 100 input tokens/);
    assert.doesNotMatch(text, /model list is stale|Refresh models to read the real limit/i);
  } finally { act(() => { flushSync(() => root.unmount()); }); }
});

test.after(async () => { await vite.close(); dom.window.close(); });

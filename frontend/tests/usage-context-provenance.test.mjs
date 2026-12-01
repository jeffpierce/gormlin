import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function importEntry(path, fileName) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName } } });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const [{ usageRequests }, { contextMatchesCurrentSelection }, { contextMeasurementText, contextWindowNotice }] = await Promise.all([
  importEntry('../src/usage/usageClient.ts', 'usage-requests'),
  importEntry('../src/usage/contextScope.ts', 'context-scope'),
  importEntry('../src/usage/contextMeasurementText.ts', 'context-text'),
]);

const selection = { account_id: 'account-a', route_instance_id: 'route-a', route_type_id: 'anthropic.subscription',
  route_generation: 3, credential_reference_id: 'credential-a', credential_generation: 2,
  configuration_revision: 8, billing_lane_id: 'payer-a', vendor_model_id: 'claude-haiku-5-5',
  execution_mode: 'ordinary', observation_id: 'fresh-inventory' };
const payload = { calendar_date: 'today', calendar_timezone: 'local', context_conversation_id: 'conversation-a',
  selected_route_model: selection, filter: {}, limit: 25 };
const counters = { input_tokens: null, output_tokens: null, cache_read_tokens: null,
  cache_write_tokens: null, reasoning_tokens: null, total_tokens: null };
const totals = { counters, attempts: 0, calls: 0, unmarked_calls: 0, effect_attempts: 0,
  complete_attempts: 0, partial_attempts: 0, unobserved_attempts: 0 };
const reply = {
  calendar_date: '2026-10-16', calendar_timezone: 'local', providers: [], agents: [], sessions: [],
  live: { as_of: '2026-10-16T22:00:00Z', scope: 'current_host', active_sessions: 0,
    active_operations: 0, selected_binding: null, selected_metadata: null, reason: 'idle' },
  context_window: { status: 'observed', reason: 'last_provider_request_historical', conversation_id: 'conversation-a',
    input_tokens: 47852, window_tokens: 1000000, usable_tokens: 900000, reserve_tokens: 100000,
    observation_id: 'request-inventory', request_observation_id: 'request-inventory',
    model_id: selection.vendor_model_id, selected_binding_id: '' },
  revision: '1', as_of: '2026-10-16T22:00:00Z', window_start: '2026-10-16T07:00:00Z',
  window_end: '2026-10-17T07:00:00Z', timezone: 'America/Los_Angeles', filter: {}, totals,
  buckets: [], attempts: [], next_cursor: '',
};

test('historical usage keeps its exact target through picker refresh and rejects wrong model evidence', async () => {
  let currentReply = structuredClone(reply);
  const client = usageRequests(async () => currentReply);
  const measured = await client.usageSummary(payload);
  assert.equal(measured.context_window.observation_id, 'request-inventory');
  assert.equal(measured.validated_context_scope.selected_route_model.observation_id, 'fresh-inventory');
  assert.equal(contextMatchesCurrentSelection(measured, 'conversation-a',
    { ...selection, observation_id: 'newer-inventory' }), true);
  assert.equal(contextMatchesCurrentSelection(measured, 'conversation-a',
    { ...selection, route_instance_id: 'route-b' }), false);

  currentReply = structuredClone(reply);
  currentReply.context_window.model_id = 'different-model';
  const mismatchedModel = await usageRequests(async () => currentReply).usageSummary(payload);
  assert.equal(mismatchedModel.context_window.input_tokens, 47852);
});

test('host-qualified independent window provenance survives refreshed picker and request IDs', async () => {
  const currentReply = structuredClone(reply);
  currentReply.context_window.reason = 'last_provider_request_retained_window';
  currentReply.context_window.observation_id = 'window-inventory';
  currentReply.context_window.attempt_id = 'latest-round';
  currentReply.context_window.window_attempt_id = 'earlier-round';
  currentReply.context_window.window_observed_at = '2026-10-16T21:58:00Z';
  currentReply.context_window.observed_at = '2026-10-16T22:00:00Z';
  const measured = await usageRequests(async () => currentReply).usageSummary(payload);
  assert.equal(measured.context_window.observation_id, 'window-inventory');
  assert.equal(measured.context_window.request_observation_id, 'request-inventory');
  assert.equal(measured.context_window.window_attempt_id, 'earlier-round');
  assert.match(contextMeasurementText(measured.context_window), /earlier request in this same operation \(earlier-round\)/);
  assert.match(contextMeasurementText(measured.context_window), /input usage is from the latest request/);
  delete currentReply.context_window.window_attempt_id;
  const withoutWindowAttempt = await usageRequests(async () => currentReply).usageSummary(payload);
  assert.equal(withoutWindowAttempt.context_window.input_tokens, 47852);
  currentReply.context_window.reason = 'last_provider_request_inventory_window';
  const current = await usageRequests(async () => currentReply).usageSummary(payload);
  assert.match(contextMeasurementText(current.context_window), /model limit is from the last successful inventory observation/);
});

test('native provider measurements use exact provider-turn provenance when inventory is unavailable', async () => {
  const nativeReply = structuredClone(reply);
  nativeReply.context_window = { status: 'observed', reason: 'last_native_turn', measurement_source: 'native_provider',
    conversation_id: 'conversation-a', input_tokens: 34841, window_tokens: 475000, usable_tokens: 327000,
    reserve_tokens: 148000, attempt_id: 'attempt-a', provider_observation_id: 'provider-event-a',
    provider_session_id: 'thread-a', provider_turn_id: 'turn-a', model_id: selection.vendor_model_id,
    observed_at: '2026-10-16T23:44:32Z' };
  const measured = await usageRequests(async () => nativeReply).usageSummary(payload);
  assert.equal(measured.context_window.measurement_source, 'native_provider');
  assert.equal(measured.context_window.provider_observation_id, 'provider-event-a');
  assert.equal(measured.context_window.observation_id, undefined);
  assert.equal(measured.context_window.request_observation_id, undefined);

  const missingProviderIdentity = structuredClone(nativeReply);
  delete missingProviderIdentity.context_window.provider_turn_id;
  const withoutProviderTurn = await usageRequests(async () => missingProviderIdentity).usageSummary(payload);
  assert.equal(withoutProviderTurn.context_window.input_tokens, 34841);
});

test('a mounted usage dashboard still shows an observed reading when optional inventory provenance is absent', async () => {
  const { JSDOM } = await import('jsdom');
  const { createServer } = await import('vite');
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
  for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
    Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
  const React = await import('react');
  const { UsageDashboard } = await vite.ssrLoadModule('/src/usage/UsageDashboard.tsx');
  const { UsageStrip } = await vite.ssrLoadModule('/src/shell/UsageStrip.tsx');
  const { createRoot } = await import('react-dom/client');
  const { flushSync } = await import('react-dom');
  const missingReceipt = structuredClone(reply);
  delete missingReceipt.context_window.observation_id;
  missingReceipt.allowances = [];
  let visible;
  try {
    visible = await usageRequests(async () => missingReceipt).usageSummary(payload);
    const root = createRoot(document.getElementById('root'));
    const noticeHost = document.createElement('div');
    document.body.appendChild(noticeHost);
    const noticeRoot = createRoot(noticeHost);
    try {
      flushSync(() => root.render(React.createElement(UsageDashboard, { reply: visible, selectedDateLabel: 'Today' })));
      assert.match(document.getElementById('root').textContent, /Last observed request: 47,852 input tokens/);
      for (const reason of ['estimate_coordinate_changed', 'route_inventory_stale', 'binding_inventory_stale']) {
        const unmeasured = structuredClone(visible);
        unmeasured.context_window = { ...unmeasured.context_window, status: 'unmeasured', reason,
          input_tokens: null, window_tokens: null, usable_tokens: null, reserve_tokens: null };
        flushSync(() => root.render(React.createElement(UsageDashboard, { reply: unmeasured, selectedDateLabel: 'Today' })));
        assert.doesNotMatch(document.getElementById('root').textContent, /host recorded|estimate_coordinate_changed|route_inventory_stale|binding_inventory_stale/);
        const shown = contextMeasurementText(unmeasured.context_window);
        assert.match(shown, /Context unmeasured\. Until the provider reports usage/);
        assert.doesNotMatch(shown, /Context unmeasured:\s+Until/);
        assert.doesNotMatch(shown, /host recorded|estimate_coordinate_changed|route_inventory_stale|binding_inventory_stale/);

        const noticeMeasurement = { ...unmeasured.context_window, window_source: 'gormlin_default', window_tokens: 50000,
          model_id: selection.vendor_model_id,
          window_source_reason: reason === 'estimate_coordinate_changed' ? 'model_input_limit_unavailable' : reason };
        const notice = contextWindowNotice(noticeMeasurement);
        flushSync(() => noticeRoot.render(React.createElement(UsageStrip, { windowNotice: notice?.text,
          contextWindowSource: 'gormlin_default', onUsageDetail: () => undefined })));
        const noticeRow = noticeHost.querySelector('.usage-strip__notice');
        if (reason === 'route_inventory_stale' || reason === 'binding_inventory_stale') {
          assert.equal(noticeRow?.textContent,
            `${selection.vendor_model_id}: compacting at Gormlin's default (50,000 tokens) until its limit is read.`,
            `${reason} shows the window used while inventory refreshes`);
        } else if (notice === undefined) assert.equal(noticeRow, null, `${reason} has no notice`);
        else {
          assert.equal(noticeRow?.textContent, notice.text, `${reason} notice is complete`);
          assert.match(notice.text, /[.!?]$/);
          assert.doesNotMatch(notice.text, /:\s*;/);
        }
      }
    } finally { flushSync(() => root.unmount()); flushSync(() => noticeRoot.unmount()); }
  } finally {
    await vite.close(); dom.window.close();
  }
});

test('Source77 cancelled Ollama counter gaps reach the page unchanged in every scope', async () => {
  // Packaged Stop observation: three completed requests measured 37954/1314;
  // the fourth request streamed, was cancelled, and returned no token counts.
  const currentReply = structuredClone(reply);
  const coverage = { input_gap_attempts: 1, output_gap_attempts: 1, pending_attempts: 0 };
  const measuredTotals = { ...totals, counters: { ...counters, input_tokens: 37954, output_tokens: 1314, total_tokens: 39268 },
    attempts: 4, calls: 4, effect_attempts: 4, complete_attempts: 3, unobserved_attempts: 1,
    token_coverage: coverage };
  const measuredBucket = { vendor_id: 'VENDOR-OLLAMA', account_id: 'account', account_label: 'Local Ollama',
    route_instance_id: 'route', route_generation: 1, route_type_id: 'ollama', model_binding_id: '', vendor_model_id: 'qwen3:4b',
    billing_lane_id: 'lane', intended_class: 'local', observed_billing_classification: null,
    billing_evidence_class: 'unavailable', money_amount: null, money_currency: null, totals: measuredTotals };
  currentReply.totals = measuredTotals;
  currentReply.buckets = [measuredBucket];
  for (const kind of ['providers', 'agents', 'sessions', 'lanes']) {
    currentReply[kind] = [{ id: kind, totals: measuredTotals, buckets: [measuredBucket] }];
  }
  const parsed = await usageRequests(async () => currentReply).usageSummary(payload);
  assert.deepEqual(parsed.totals.token_coverage, coverage);
  assert.equal(parsed.totals.counters.input_tokens, 37954);
  assert.equal(parsed.totals.counters.output_tokens, 1314);
  assert.deepEqual(parsed.buckets[0].totals.token_coverage, coverage);
  for (const kind of ['providers', 'agents', 'sessions', 'lanes']) {
    assert.deepEqual(parsed[kind][0].totals.token_coverage, coverage);
    assert.deepEqual(parsed[kind][0].buckets[0].totals.token_coverage, coverage);
  }
  // Billing remains unknown without creating a counter gap after counts arrive.
  currentReply.totals = { ...measuredTotals, token_coverage: { input_gap_attempts: 0, output_gap_attempts: 0, pending_attempts: 0 } };
  const complete = await usageRequests(async () => currentReply).usageSummary(payload);
  assert.equal(complete.totals.token_coverage.input_gap_attempts, 0);
  assert.equal(complete.totals.token_coverage.output_gap_attempts, 0);
});

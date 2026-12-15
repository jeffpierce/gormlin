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
const { useComposerModelOptions } = await vite.ssrLoadModule('/src/shell/useComposerModelOptions.ts');
const { ComposerModelChoiceRow } = await vite.ssrLoadModule('/src/shell/ComposerModelChoiceRow.tsx');
const { createRoot } = await import('react-dom/client');
const { act } = React;
const route = { account_id: 'account-a', route_instance_id: 'route-a', route_type_id: 'openai.api',
  generation: 2, credential_reference_id: 'credential-a', billing_lane_id: 'payer-a',
  label: 'Primary route', enabled: true, availability: 'available', execution_modes: ['ordinary'] };
const view = { config_revision: 8, runtime_state: 'active', accounts: [{ account_id: 'account-a', enabled: true, label: 'OpenAI' }],
  routes: [route], resources: [] };
const topology = { view, busy: false, error: null, stale: false, observedAt: '2026-10-16T20:00:00Z', refresh: async () => view };
let causeDetail = 'revision_stale';
const client = {
  subscribeEvents: () => () => undefined,
  uiEvent: async () => undefined,
  readConfig: async () => ({ revision: 8, accounts: [{ account_id: 'account-a', shortname: 'OpenAI' }], standing_agents: [], debug_modules: [] }),
  listSourceModels: async () => ({ account_id: 'account-a', route_instance_id: 'route-a', route_type_id: 'openai.api',
    route_generation: 2, credential_reference_id: 'credential-a', credential_generation: 3, config_revision: 8,
    source_id: 'source-a', observation_id: 'observation-a', observed_at: '2026-10-16T20:00:00Z',
    inventory_observed: false, cause_type: 'provider-unavailable', cause_detail: causeDetail, models: [] }),
};

function PickerHarness({ host = client, source = topology, refresh }) {
  const picker = useComposerModelOptions(host, source, async () => source.view, null, async () => undefined, null, null, false);
  React.useImperativeHandle(refresh, () => picker.load, [picker.load]);
  return React.createElement('div', null, picker.options.map((option) => React.createElement(ComposerModelChoiceRow, {
    key: option.key, option, selected: false, onNavigate: () => undefined, onSelect: () => undefined,
  })));
}

test('mounted composer shows a neutral placeholder while the host refreshes a quiet model inventory', async () => {
  const root = createRoot(document.getElementById('root'));
  try {
    for (const detail of ['revision_stale', 'binding_mismatch', 'route_identity_mismatch', 'lease_unavailable', 'resource_unavailable', 'runtime_unconfirmed']) {
      causeDetail = detail;
      await act(async () => {
        root.render(React.createElement(PickerHarness, { key: detail }));
        await new Promise((resolve) => setTimeout(resolve, 30));
      });
      const text = document.getElementById('root').textContent;
      assert.match(text, /Refreshing models…/, detail);
      assert.doesNotMatch(text, /route_inventory_stale|host recorded|No models observed/, detail);
    }
  } finally {
    await act(async () => root.unmount());
  }
});

test('cold Ollama picker offers the qualified saved list while live discovery is pending', async () => {
  const local = { ...route, route_type_id: 'RT-OLLAMA-LOCAL-PROXY' };
  const source = { ...topology, view: { ...view, routes: [local],
    credentials: [{ account_id: 'account-a', credential_reference_id: 'credential-a', source_id: 'source-a' }],
    resources: [{ route_instance_id: 'route-a', generation: 2, active: true, credential_generation: 3 }] } };
  const coordinate = { account_id: 'account-a', route_instance_id: 'route-a', route_type_id: local.route_type_id,
    route_generation: 2, credential_reference_id: 'credential-a' };
  const root = createRoot(document.getElementById('root'));
  try {
    for (const generation of [3, 4]) {
      let finish;
      const live = new Promise(resolve => { finish = resolve; });
      let requested = false;
      const host = { ...client, listSourceModels: () => { requested = true; return live; },
        readSourceModels: async () => ({ inventory_observed: true, snapshot: {
          requested_route: coordinate, stale: true, current: false, last_success: {
            route: coordinate, configuration_revision: 8, credential_generation: generation,
            outcome: 'success', observation_id: 'saved', finished_at: '2026-10-16T19:00:00Z',
            model_count: 1, models: [{ id: 'saved:latest' }] } } }) };
      await act(async () => root.render(React.createElement(PickerHarness, { key: generation, host, source })));
      assert.equal(requested, true);
      const saved = [...document.querySelectorAll('#root button')].find(row => row.textContent.includes('saved:latest'));
      if (generation === 3) {
        assert.ok(saved, 'saved row must be visible before the live listing resolves');
        assert.equal(saved.disabled, false);
        assert.match(saved.textContent, /stale/i);
      } else assert.equal(saved, undefined);
      await act(async () => finish({ ...coordinate, config_revision: 8, credential_generation: 3,
        source_id: 'source-a', observation_id: 'fresh', observed_at: '2026-10-16T20:00:00Z',
        inventory_observed: true, models: [{ id: 'fresh:latest' }] }));
      assert.match(document.getElementById('root').textContent, /fresh:latest/);
      assert.doesNotMatch(document.getElementById('root').textContent, /saved:latest/);
    }
  } finally {
    await act(async () => root.unmount());
  }
});

test('an unrelated slow route cannot hide Ollama rows after discovery fails or succeeds', async () => {
  const local = { ...route, route_type_id: 'RT-OLLAMA-LOCAL-PROXY' };
  const other = { ...route, route_instance_id: 'route-b' };
  const source = { ...topology, view: { ...view, routes: [local, other],
    credentials: [{ account_id: 'account-a', credential_reference_id: 'credential-a', source_id: 'source-a' }],
    resources: [{ route_instance_id: 'route-a', generation: 2, active: true, credential_generation: 3 }] } };
  const coordinate = { account_id: 'account-a', route_instance_id: 'route-a', route_type_id: local.route_type_id,
    route_generation: 2, credential_reference_id: 'credential-a' };
  const root = createRoot(document.getElementById('root'));
  try {
    for (const success of [false, true]) {
      let releaseSaved, releaseOther;
      const saved = new Promise(resolve => { releaseSaved = resolve; });
      const sibling = new Promise(resolve => { releaseOther = resolve; });
      const host = { ...client, readSourceModels: () => saved, listSourceModels: async request => {
        if (request.route_instance_id === other.route_instance_id) return sibling;
        if (!success) throw new Error('Ollama offline');
        return { ...coordinate, config_revision: 8, credential_generation: 3,
          source_id: 'source-a', observation_id: 'live', observed_at: '2026-10-16T20:00:00Z',
          inventory_observed: true, models: [{ id: 'live:latest' }] };
      } };
      await act(async () => root.render(React.createElement(PickerHarness, { key: String(success), host, source })));
      await act(async () => releaseSaved({ inventory_observed: true, snapshot: {
        requested_route: coordinate, stale: true, current: false, last_success: {
          route: coordinate, configuration_revision: 8, credential_generation: 3,
          outcome: 'success', observation_id: 'saved', finished_at: '2026-10-16T19:00:00Z',
          model_count: 1, models: [{ id: 'saved:latest' }] } } }));
      const rows = document.getElementById('root').textContent;
      assert.match(rows, success ? /live:latest/ : /saved:latest/);
      assert.doesNotMatch(rows, success ? /saved:latest/ : /live:latest/);
      await act(async () => releaseOther({ ...await client.listSourceModels(), route_instance_id: other.route_instance_id }));
    }
  } finally {
    await act(async () => root.unmount());
  }
});

for (const type of ['RT-OLLAMA-LOCAL-PROXY', route.route_type_id])
test(`a warm ${type} refresh publishes the newer list before a slow sibling returns`, async () => {
  const local = { ...route, route_type_id: type };
  const other = { ...route, route_instance_id: 'route-b', route_type_id:
    type === route.route_type_id ? 'RT-OLLAMA-LOCAL-PROXY' : route.route_type_id };
  const source = { ...topology, view: { ...view, routes: [local, other] } };
  const listing = async (r, id, minute) => ({ ...await client.listSourceModels(),
    route_instance_id: r.route_instance_id, route_type_id: r.route_type_id,
    observation_id: id, observed_at: `2026-10-16T20:0${minute}:00Z`,
    inventory_observed: true, models: [{ id }] });
  let release, pending;
  const sibling = new Promise(resolve => { release = resolve; });
  const host = { ...client, listSourceModels: request => {
    if (request.route_instance_id === other.route_instance_id)
      return request.force ? sibling : listing(other, 'other', 1);
    return request.force ? listing(local, 'warm:latest', 2) : listing(local, 'initial:latest', 1);
  } };
  const root = createRoot(document.getElementById('root'));
  const refresh = React.createRef();
  try {
    await act(async () => root.render(React.createElement(PickerHarness, { host, source, refresh })));
    assert.match(document.getElementById('root').textContent, /initial:latest/);
    await act(async () => { pending = refresh.current(); });
    assert.match(document.getElementById('root').textContent, /warm:latest/);
    assert.doesNotMatch(document.getElementById('root').textContent, /initial:latest/);
  } finally {
    await act(async () => { release(await listing(other, 'other', 2)); await pending; root.unmount(); });
  }
});

test.after(async () => { await vite.close(); dom.window.close(); });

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

function PickerHarness() {
  const picker = useComposerModelOptions(client, topology, async () => view, null, async () => undefined, null, null, false);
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

test.after(async () => { await vite.close(); dom.window.close(); });

import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { ProviderAccountModels } = await vite.ssrLoadModule('/src/admin/ProviderAccountModels.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const route = { account_id: 'account-a', route_instance_id: 'route-a', route_type_id: 'openai.api', credential_reference_id: 'credential-a',
  generation: 3, label: 'Primary route', enabled: true, availability: 'available', readiness: 'ready', evidence: {} };
const row = { account: { account_id: 'account-a', enabled: true }, provider: 'OpenAI', kind: 'api', payer: '', models: [],
  routes: [{ route, credentialGeneration: 2, accountEnabled: true, payer: '', active: true, state: { word: 'Ready', state: 'healthy' } }] };
const oldCauseText = {
  revision_stale: 'Provider settings changed while the listing ran; it will list again under the new settings.',
  binding_mismatch: 'This route’s runtime coordinates changed while the listing ran.',
  route_identity_mismatch: 'This route’s identity changed while the listing ran.',
  lease_unavailable: 'This route’s runtime resource is not available.', resource_unavailable: 'This route’s runtime resource is not available.',
  runtime_unconfirmed: 'Gormlin’s provider runtime has not confirmed this route yet.',
};
const pause = () => new Promise((resolve) => setTimeout(resolve, 15));

async function mountedText(detail) {
  const client = { listSourceModels: async () => ({ account_id: 'account-a', route_instance_id: 'route-a', route_type_id: 'openai.api',
    credential_reference_id: 'credential-a', credential_generation: 2, route_generation: 3, config_revision: 9,
    inventory_observed: false, cause_type: 'provider-unavailable', cause_detail: detail }) };
  const root = createRoot(document.getElementById('root'));
  try {
    flushSync(() => root.render(React.createElement(ProviderAccountModels, { client, row, revision: 9, refreshTopology: async () => undefined })));
    await pause();
    return document.getElementById('root').textContent;
  } finally { flushSync(() => root.unmount()); }
}

test('mounted provider model status stays quiet for refresh races and retains actionable failures', async () => {
  for (const [cause, text] of Object.entries(oldCauseText)) {
    const shown = await mountedText(cause);
    assert.equal(shown.includes(text), false, `${cause} should not add operator-facing reason text`);
  }
  assert.doesNotMatch(await mountedText('revision_stale'), /failed/i, 'quiet automatic refresh must not leave a failed status');
  assert.match(await mountedText('invalid_route'), /missing an account, route type, credential or configuration revision/);
  assert.match(await mountedText('persistence_failed'), /read but could not be saved locally/);
  assert.match(await mountedText('credential_rejected'), /rejected this account’s credential/);
});

test('manual model refresh reports a plain failure when the host returns a quiet cause', async () => {
  const requests = [];
  const client = { listSourceModels: async (request) => {
    requests.push(request);
    return { account_id: 'account-a', route_instance_id: 'route-a', route_type_id: 'openai.api',
      credential_reference_id: 'credential-a', credential_generation: 2, route_generation: 3, config_revision: 9,
      inventory_observed: false, cause_type: 'provider-unavailable', cause_detail: 'revision_stale' };
  } };
  const root = createRoot(document.getElementById('root'));
  try {
    flushSync(() => root.render(React.createElement(ProviderAccountModels, { client, row, revision: 9, refreshTopology: async () => undefined })));
    await pause();
    assert.equal(document.querySelector('[role="alert"]'), null, 'the automatic refresh stays quiet');
    const refresh = [...document.querySelectorAll('button')].find((button) => button.textContent === 'Refresh models');
    refresh.click();
    await pause();
    assert.equal(requests.length, 2);
    assert.equal(requests[1].force, true);
    const alertText = document.querySelector('[role="alert"]')?.textContent ?? '';
    assert.ok(alertText.endsWith('Could not refresh models; see the provider log for details.'));
    assert.equal((alertText.match(/\./g) ?? []).length, 1, 'the requested listing has one plain failure sentence');
  } finally { flushSync(() => root.unmount()); }
});

test.after(async () => { await vite.close(); dom.window.close(); });

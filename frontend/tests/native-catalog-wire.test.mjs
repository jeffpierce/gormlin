import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const bundle = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/nativeCatalogRequests.ts', import.meta.url)), formats: ['es'] } } });
const outputs = Array.isArray(bundle) ? bundle : [bundle];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { nativeCatalogRequests } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const conversation = { conversation_id: 'conversation', standing_agent_id: 'agent', head_id: 'head', generation: 4 };
const offer = { conversation, available: false, pending_stale: false, reason: 'Provider unavailable', provider_effect: false };
const zero = { config_revision: 0, binding: { model_binding_id: '', account_id: '', route_instance_id: '',
  route_type_id: '', route_generation: 0, vendor_model_id: '', execution_mode: '' },
native_home: { layout_version: 0, home_id: '', account_id: '', namespace: '' }, tools: { digest: '', count: 0 } };
const route = { account_id: 'account', route_instance_id: 'route', route_type_id: 'codex.app_server', route_generation: 1,
  credential_reference_id: 'credential', credential_generation: 2, configuration_revision: 7,
  billing_lane_id: 'payer', vendor_model_id: 'gpt-6.1-sol', execution_mode: 'native_agent', observation_id: '',
  observation_at: '0001-01-01T00:00:00Z', observation_provenance: 'unavailable' };
const snapshot = { config_revision: 7, binding: { model_binding_id: '', account_id: 'account', route_instance_id: 'route',
  route_type_id: 'codex.app_server', route_generation: 1, vendor_model_id: 'gpt-6.1-sol', execution_mode: 'native_agent' },
route_model: route, native_home: { layout_version: 2, home_id: 'account-home', account_id: 'account',
  namespace: 'openai.chatgpt.account' }, tools: { digest: 'catalog-digest', count: 30 } };
const read = (reply) => nativeCatalogRequests(async () => reply).inspectNativeCatalog({});

test('unavailable Go snapshot omits zero pin fields and remains an ordinary unavailable offer', async () => {
  const decoded = await read({ ...offer, snapshot: zero });
  assert.equal(decoded.snapshot, null);
  assert.equal(decoded.reason, 'Provider unavailable');
  await assert.rejects(() => read({ ...offer, available: true, snapshot: zero }), /Malformed native catalog/);
});

test('account home and explicitly unavailable inventory decode without invented subject pins or inventory IDs', async () => {
  const decoded = await read({ ...offer, available: true, snapshot });
  assert.equal(decoded.snapshot.native_home.pin_id, undefined);
  assert.equal(decoded.snapshot.route_model.observation_id, '');
  assert.equal(decoded.snapshot.route_model.observation_provenance, 'unavailable');
  const legacyHome = { layout_version: 1, home_id: 'historical-home', account_id: 'account', namespace: 'openai.chatgpt.account',
    pin_id: 'historical-pin', pin_revision: 3 };
  assert.equal((await read({ ...offer, snapshot: { ...snapshot, native_home: legacyHome } })).snapshot.native_home.pin_id, 'historical-pin');
  await assert.rejects(() => read({ ...offer, snapshot: { ...snapshot, native_home: { ...legacyHome, pin_id: '' } } }), /native_home/);
  await assert.rejects(() => read({ ...offer, snapshot: { ...snapshot, native_home: { ...legacyHome, layout_version: 2 } } }), /native_home/);
});

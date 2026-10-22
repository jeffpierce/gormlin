import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/agentModelPreference.ts', import.meta.url)),
    formats: ['es'], fileName: 'agent-model-preference' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { resolveAgentModelPreference } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const choice = (account, route, mode = 'ordinary', model = 'model-a') => ({
  account_id: account, route_instance_id: route, route_type_id: 'route-type', route_generation: 2,
  credential_reference_id: 'credential', credential_generation: 3, configuration_revision: 7,
  billing_lane_id: 'payer', vendor_model_id: model, execution_mode: mode, observation_id: 'observed',
});
const route = (account, id, modes = ['ordinary']) => ({ account_id: account, route_instance_id: id,
  route_type_id: 'route-type', generation: 2, credential_reference_id: 'credential',
  billing_lane_id: 'payer', execution_modes: modes, enabled: true });
const view = (routes) => ({ config_revision: 7, runtime_revision: 7, runtime_state: 'active',
  routes, accounts: routes.map((item) => ({ account_id: item.account_id, enabled: true })),
  resources: routes.map((item) => ({ route_instance_id: item.route_instance_id, generation: 2,
    credential_generation: 3, active: true })) });
const option = (target) => ({ key: JSON.stringify([target.account_id, target.route_instance_id,
  target.vendor_model_id, target.execution_mode]), accountId: target.account_id, routeId: target.route_instance_id,
  modelId: target.vendor_model_id, routeModel: target });
const preference = { agentId: 'agent:prime:main', modelId: 'model-a', configRevision: 7 };
const resolve = (options, topology, change = {}) => resolveAgentModelPreference(options, topology,
  change.preference ?? preference, change.conversationId ?? 'conversation-1',
  change.agentId ?? 'agent:prime:main', change.ready ?? true, change.stale ?? false);

test('unique active Chat option yields a visible exact preference coordinate', () => {
  const selected = choice('account-1', 'route-1');
  const result = resolve([option(selected)], view([route('account-1', 'route-1')]));
  assert.deepEqual(result.choice, { conversationId: 'conversation-1', agentId: 'agent:prime:main', choice: selected });
  assert.equal(result.reason, '');
});

test('duplicate model names across accounts or modes never select a payer or mode', () => {
  const options = [option(choice('account-1', 'route-1')), option(choice('account-2', 'route-2'))];
  const result = resolve(options, view([route('account-1', 'route-1'), route('account-2', 'route-2')]));
  assert.equal(result.choice, null);
  assert.match(result.reason, /several accounts/);
  const modes = [option(choice('account-1', 'route-1')), option(choice('account-1', 'route-1', 'native_agent'))];
  assert.equal(resolve(modes, view([route('account-1', 'route-1', ['ordinary', 'native_agent'])])).choice, null);
});

test('stale, unavailable, or unmatched options leave the model for a human to choose', () => {
  const selected = choice('account-1', 'route-1');
  const topology = view([route('account-1', 'route-1')]);
  assert.equal(resolve([option(selected)], topology, { stale: true }).choice, null);
  assert.equal(resolve([option(selected)], topology, { ready: false }).choice, null);
  assert.equal(resolve([{ ...option(selected), unavailableReason: 'route unavailable' }], topology).choice, null);
  assert.equal(resolve([option(selected)], { ...topology, resources: [] }).choice, null);
  assert.equal(resolve([option(selected)], topology, { agentId: 'agent:other' }).choice, null);
  assert.match(resolve([], topology).reason, /not in a current active route/);
});

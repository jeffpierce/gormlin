import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/admin/providerAddAccount.ts', import.meta.url)),
    formats: ['es'], fileName: 'provider-add' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { observedRouteEnrollment } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const request = { execution_mode: 'ordinary', route_type_id: 'ollama.local.proxy', account_id: 'account',
  billing_lane_id: 'payer', route_instance_id: 'route', credential_source_id: 'source',
  credential_reference_id: 'reference' };
const topology = { config_revision: 4, runtime_revision: 4, runtime_state: 'active',
  accounts: [{ account_id: 'account', enabled: true }], billing_lanes: [{ billing_lane_id: 'payer' }],
  credentials: [{ credential_reference_id: 'reference', account_id: 'account', source_id: 'source', enabled: true }],
  routes: [{ route_instance_id: 'route', account_id: 'account', route_type_id: 'ollama.local.proxy',
    billing_lane_id: 'payer', credential_reference_id: 'reference', generation: 3, enabled: true, execution_modes: ['ordinary'] }],
  resources: [{ route_instance_id: 'route', generation: 3, active: true }], bindings: [] };

test('a lost enrollment reply recognizes its committed desired identity without an active resource', () => {
  assert.equal(observedRouteEnrollment(topology, request), true);
  assert.equal(observedRouteEnrollment({ ...topology, runtime_state: 'held' }, request), true);
  assert.equal(observedRouteEnrollment({ ...topology, runtime_revision: 3 }, request), true);
  assert.equal(observedRouteEnrollment({ ...topology, routes: [{ ...topology.routes[0], billing_lane_id: 'other' }] }, request), false);
  assert.equal(observedRouteEnrollment({ ...topology, credentials: [{ ...topology.credentials[0], source_id: 'other' }] }, request), false);
  assert.equal(observedRouteEnrollment({ ...topology, resources: [], routes: [{ ...topology.routes[0], availability: 'unavailable', unavailable_cause: 'source_observation_failed' }] }, request), true);
  assert.equal(observedRouteEnrollment({ ...topology, routes: [{ ...topology.routes[0], route_type_id: 'RT-OLLAMA-LOCAL-PROXY' }] }, request), true);
  assert.equal(observedRouteEnrollment({ ...topology, routes: [{ ...topology.routes[0], execution_modes: ['native_agent'] }] }, request), false);
  assert.equal(observedRouteEnrollment({ ...topology, routes: [{ ...topology.routes[0], credential_reference_id: 'other' }] }, request), false);
  assert.equal(observedRouteEnrollment({ ...topology, routes: [{ ...topology.routes[0], route_type_id: 'RT-OPENAI-API-HTTP' }] }, request), false);
});

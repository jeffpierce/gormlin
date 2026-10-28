import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/providerEnrollmentRequests.ts', import.meta.url)), formats: ['es'], fileName: 'enrollment' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { providerEnrollmentRequests, validEnrollment } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const request = { command_id: 'command', expected_revision: 10, route_type_id: 'ollama.local.proxy',
  account_id: 'account', account_label: 'Local account', account_purpose: 'Local work', billing_lane_id: 'payer',
  billing_lane_label: 'Local machine', route_instance_id: 'route', route_label: 'Loopback', credential_source_id: 'source',
  credential_reference_id: 'reference', base_url: 'http://127.0.0.1:11434', environment_name: '', local_only: true,
  model_binding_id: 'binding', vendor_model_id: 'installed-model', binding_label: 'Local model' };
const receipt = { schema_version: 'gormlin.provider.enroll.v1', command_id: 'command', receipt_id: 'receipt',
  resulting_revision: 11, account_id: 'account', route_instance_id: 'route', model_binding_id: 'binding', credential_reference_id: 'reference',
  topology: { schema_version: 'gormlin.provider.topology.read.v2', config_revision: 20, runtime_revision: 20, runtime_state: 'active',
    vendors: [], accounts: [], billing_lanes: [], credentials: [], routes: [], bindings: [], runtime_bindings: [], resources: [], holds: [] } };

test('local policy requires explicit local-only and no environment or auth-bearing URL', () => {
  assert.equal(validEnrollment(request), true);
  for (const change of [{ local_only: false }, { environment_name: 'API_KEY' }, { base_url: 'http://127.0.0.1:0' },
    { base_url: 'http://key@127.0.0.1:11434' }, { base_url: 'http://127.0.0.1:11434?key=value' },
    { base_url: 'http://example.com:11434' }, { unexpected: 'field' }, { account_label: ' leading-space' },
    { binding_label: 'é'.repeat(129) }]) assert.equal(validEnrollment({ ...request, ...change }), false);
});

test('cloud routes require a variable name and the corresponding direct HTTPS origin', () => {
  const cloud = { ...request, route_type_id: 'ollama.subscription.cloud-http', local_only: false,
    environment_name: 'OLLAMA_API_KEY', base_url: 'https://ollama.com' };
  assert.equal(validEnrollment(cloud), true);
  assert.equal(validEnrollment({ ...cloud, environment_name: 'OLLAMA_API_KEY=value' }), false);
  assert.equal(validEnrollment({ ...cloud, base_url: 'http://127.0.0.1:11434' }), false);
  assert.equal(validEnrollment({ ...cloud, route_type_id: 'gemini.api.generate-content', base_url: 'https://generativelanguage.googleapis.com' }), true);
});

test('request retains caller identity and deadline; historical receipt remains separate from current topology', async () => {
  const calls = [];
  const client = providerEnrollmentRequests(async (...args) => { calls.push(args); return receipt; });
  const original = structuredClone(request);
  const result = await client.enrollProvider(request);
  await client.enrollProvider(request);
  assert.deepEqual(request, original);
  assert.deepEqual(calls[0], ['command', 'gormlin.provider.enroll.v1', original, ['gormlin.provider.enroll.v1'], 130000]);
  assert.deepEqual(calls[1], calls[0]);
  assert.equal(result.resulting_revision, 11);
  assert.equal(result.topology.config_revision, 20);
  for (const field of ['command_id', 'account_id', 'route_instance_id', 'model_binding_id', 'credential_reference_id']) {
    const changed = providerEnrollmentRequests(async () => ({ ...receipt, [field]: 'other' }));
    await assert.rejects(changed.enrollProvider(request), /could not be verified/);
  }
});

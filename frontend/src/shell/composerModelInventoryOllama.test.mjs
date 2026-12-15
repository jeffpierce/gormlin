import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

// PR #97 composer half: a failed loopback Ollama listing falls back to the
// host's retained inventory for the exact same account/route/credential, and a
// later successful listing replaces it. A retained snapshot for any other
// identity is refused, never shown as this route's models.
async function moduleURL(path, imports = {}) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
}
const stateTopic = await moduleURL('../bridge/stateTopic.ts', {
  './generated/stateChanged.gen': await moduleURL('../bridge/generated/stateChanged.gen.ts'),
});
const { observeComposerModels, pushedInventory, inventoryMatches } = await import(await moduleURL('./composerModelInventory.ts', {
  '../bridge/modelInventoryText': await moduleURL('../bridge/modelInventoryText.ts'),
  '../bridge/stateTopic': stateTopic,
}));

const type = 'RT-OLLAMA-LOCAL-PROXY';
const route = { account_id: 'account', route_instance_id: 'route', route_type_id: type, generation: 1,
  credential_reference_id: 'credential', enabled: true, availability: 'available' };
const view = { config_revision: 1, runtime_revision: 1, routes: [route],
  accounts: [{ account_id: 'account', enabled: true }],
  credentials: [{ credential_reference_id: 'credential', account_id: 'account', source_id: 'endpoint:ollama:local' }],
  resources: [{ route_instance_id: 'route', generation: 1, active: true, credential_generation: 2 }] };
const coordinate = { account_id: 'account', route_instance_id: 'route', route_type_id: type,
  route_generation: 1, credential_reference_id: 'credential' };
const identity = { schema_version: 'gormlin.source-models.v1', command_id: 'list', source_id: 'account:account',
  account_id: 'account', route_type_id: type, route_instance_id: 'route', route_generation: 1,
  config_revision: 1, credential_reference_id: 'credential', credential_generation: 2 };
const timedOut = { ...identity, observation_id: 'attempt-hung', observed_at: new Date().toISOString(),
  models: [], inventory_observed: false, cause_type: 'provider-unavailable', cause_detail: 'refresh_timeout' };
const fresh = { ...identity, observation_id: 'success-2', observed_at: new Date().toISOString(),
  models: [{ id: 'test:latest' }, { id: 'new:latest' }], inventory_observed: true };
function retained(success = {}) {
  const last = { observation_id: 'success-1', started_at: '2026-12-15T08:00:00Z', finished_at: '2026-12-15T08:00:05Z',
    configuration_revision: 1, route: coordinate, credential_generation: 2, outcome: 'success', cause: 'inventory_observed',
    models: [{ id: 'test:latest' }], model_count: 1, ...success };
  return { schema_version: 'gormlin.source-models-read.v1', inventory_observed: true,
    snapshot: { requested_route: coordinate, requested_configuration_revision: 1, observed_configuration_revision: 1,
      current: true, refreshing: false, stale: true, last_success: last } };
}
function client(listings, snapshot) {
  const calls = { list: 0, read: 0 };
  return { calls, client: { readConfig: async () => ({ revision: 1 }),
    listSourceModels: async () => listings[calls.list++],
    readSourceModels: async (request) => { calls.read++; assert.deepEqual(request.route, coordinate); return snapshot; } } };
}
const refresh = async () => view;

test('failed pushes keep only models observed for the same credential generation', () => {
  const old = { reply: fresh };
  const stale = pushedInventory(old, timedOut, route, view);
  assert.equal(stale.retainedStatus, 'stale');
  assert.equal(stale.reply, fresh);
  assert.equal(pushedInventory(stale, fresh, route, view).retry, undefined);
  const changed = { ...view, resources: [{ ...view.resources[0], credential_generation: 3 }] };
  assert.equal(inventoryMatches(timedOut, route, changed), false);
  const failed = { ...timedOut, credential_generation: 3 };
  const current = pushedInventory(old, failed, route, changed);
  assert.equal(current.retainedStatus, 'unavailable');
  assert.equal(current.reply, failed);
  assert.deepEqual(current.reply.models, []);
});

test('hung Ollama listing keeps the host-retained models for the same route, then a listing recovers', async () => {
  const scripted = client([timedOut, fresh], retained());
  const failed = (await observeComposerModels(scripted.client, refresh, new Map(), true)).inventories.get('route');
  assert.equal(scripted.calls.read, 1, 'an empty renderer cache asks the host for its retained inventory');
  assert.deepEqual(failed.reply.models.map(row => row.id), ['test:latest']);
  assert.equal(failed.reply.observation_id, 'success-1');
  assert.equal(failed.reply.served_from, 'retained');
  assert.equal(failed.reply.account_id, 'account');
  assert.equal(failed.reply.credential_generation, 2);
  assert.equal(failed.retainedStatus, 'stale');
  assert.equal(failed.retry, true);
  assert.match(failed.unavailableReason, /timed out/i);
  assert.doesNotMatch(failed.unavailableReason, /\d+\s*s\b/, 'refresh_timeout does not identify which deadline expired');

  const recovered = (await observeComposerModels(scripted.client, refresh, new Map([['route', failed]]), true)).inventories.get('route');
  assert.equal(scripted.calls.read, 1, 'a successful listing does not read the retained inventory');
  assert.deepEqual(recovered.reply.models.map(row => row.id), ['test:latest', 'new:latest']);
  assert.equal(recovered.reply.observation_id, 'success-2');
  assert.equal(recovered.retry, undefined);
  assert.equal(recovered.retainedStatus, undefined);
});

test('a retained inventory from another account or credential generation is never this route\'s models', async () => {
  for (const other of [{ route: { ...coordinate, account_id: 'other' } }, { credential_generation: 3 }]) {
    const scripted = client([timedOut], retained(other));
    const failed = (await observeComposerModels(scripted.client, refresh, new Map(), true)).inventories.get('route');
    assert.equal(scripted.calls.read, 1);
    assert.equal(failed.reply.inventory_observed, false, JSON.stringify(other));
    assert.deepEqual(failed.reply.models, []);
    assert.equal(failed.retainedStatus, undefined);
    assert.equal(failed.retry, true);
  }
});

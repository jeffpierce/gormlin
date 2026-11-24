import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

async function moduleURL(path, imports = {}) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
}
const stateTopic = await moduleURL('../bridge/stateTopic.ts', {
  './generated/stateChanged.gen': await moduleURL('../bridge/generated/stateChanged.gen.ts'),
});
const { observeComposerModels, successfulModelRefreshIntervalMs } = await import(await moduleURL('./composerModelInventory.ts', {
  '../bridge/modelInventoryText': await moduleURL('../bridge/modelInventoryText.ts'),
  '../bridge/stateTopic': stateTopic,
}));

const route = { account_id: 'account', route_instance_id: 'route', route_type_id: 'provider', generation: 1,
  credential_reference_id: 'credential', enabled: true, availability: 'available' };
const view = { config_revision: 1, runtime_revision: 1, routes: [route],
  accounts: [{ account_id: 'account', enabled: true }],
  resources: [{ route_instance_id: 'route', generation: 1, active: true, credential_generation: 2 }] };
function listing(ids, observedAt = new Date().toISOString()) {
  return { schema_version: 'gormlin.source-models.v1', command_id: 'list', source_id: 'account:account',
    account_id: 'account', route_type_id: 'provider', route_instance_id: 'route', route_generation: 1,
    config_revision: 1, credential_reference_id: 'credential', credential_generation: 2,
    observation_id: `observation-${ids.join('-')}`, observed_at: observedAt,
    models: ids.map((id) => ({ id })), inventory_observed: true };
}
function clientWith(...results) {
  let calls = 0;
  return { client: { readConfig: async () => ({ revision: 1 }), listSourceModels: async () => {
    const result = results[calls++];
    if (result instanceof Error) throw result;
    return result;
  } }, calls: () => calls };
}

test('mounted observer cadence eventually re-lists and preserves the last good inventory on failure', async () => {
  const scripted = clientWith(listing(['old']), listing(['old', 'new']), new Error('temporary listing failure'));
  const refresh = async () => view;
  const first = await observeComposerModels(scripted.client, refresh, new Map());
  assert.equal(scripted.calls(), 1);

  const cached = await observeComposerModels(scripted.client, refresh, first.inventories, false);
  assert.equal(scripted.calls(), 1, 'a scheduled two-second observer tick reuses a recent successful listing');

  const aged = new Map(cached.inventories);
  aged.set('route', { ...aged.get('route'), lastListedAt: Date.now() - successfulModelRefreshIntervalMs - 1 });
  const refreshed = await observeComposerModels(scripted.client, refresh, aged, false);
  assert.equal(scripted.calls(), 2, 'a later scheduled tick re-lists after the successful cadence');
  assert.deepEqual(refreshed.inventories.get('route').reply.models.map((row) => row.id), ['old', 'new']);

  const stale = new Map(refreshed.inventories);
  stale.set('route', { ...stale.get('route'), lastListedAt: Date.now() - successfulModelRefreshIntervalMs - 1 });
  const failed = await observeComposerModels(scripted.client, refresh, stale, false);
  assert.equal(scripted.calls(), 3);
  assert.deepEqual(failed.inventories.get('route').reply.models.map((row) => row.id), ['old', 'new']);
  assert.equal(failed.inventories.get('route').retry, true);
  assert.equal(failed.inventories.get('route').unavailableReason, 'temporary listing failure');
});

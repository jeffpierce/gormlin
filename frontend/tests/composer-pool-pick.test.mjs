import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build, normalizePath } from 'vite';

// Drives the real picker hook and the real chip/menu/row components through the
// chat model menu's click path, with React's hooks served by tests/fixtures/hookHarness.ts.
const harness = normalizePath(fileURLToPath(new URL('./fixtures/hookHarness.ts', import.meta.url)));
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  plugins: [{ name: 'hook-harness', enforce: 'pre',
    resolveId: (id, importer) => id === 'react' && importer && !importer.includes('node_modules') ? harness : null }],
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/composerPoolPick.ts', import.meta.url)), formats: ['es'], fileName: 'composer-pool-pick' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
globalThis.window ??= new EventTarget();
const { renderHook, useComposerModelPicker, poolOptionKey, BindingChipSelect, ModelPickerList, ComposerModelChoiceRow } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const pool = { pool_id: 'pool-fc4d', name: 'zz-pool-b',
  members: [{ route_model: { vendor_model_id: 'claude-haiku-5-5' }, effort: 'auto' }] };
const route = { account_id: 'acct-claude', route_instance_id: 'route-sub', route_type_id: 'RT-CLAUDE-SUB', generation: 3,
  credential_reference_id: 'cred-1', billing_lane_id: 'lane-sub', label: 'subscription', enabled: true, execution_modes: ['ordinary'] };
const view = { accounts: [{ account_id: route.account_id, label: 'Claude', enabled: true }], routes: [route], resources: [],
  config_revision: 7, runtime_state: 'active' };
const never = () => new Promise(() => undefined);

function harnessClient(events, pools) {
  const known = { routePoolsList: pools ? async () => pools : never, uiEvent: async (event) => { events.push(event); return {}; } };
  return new Proxy(known, { get: (target, name) => name === 'then' || typeof name === 'symbol' ? undefined : target[name] ?? never });
}

async function picker({ selected = null, refusal = null, pools = [pool] } = {}) {
  const events = [], chosen = [];
  const topology = { view, busy: false, error: null, stale: false, observedAt: null, refresh: never };
  const select = (choice) => { chosen.push(choice); return Promise.resolve(refusal); };
  const client = harnessClient(events, pools);
  const hook = await renderHook(() => useComposerModelPicker(client, topology, never, selected, select, 'conv-1', 'agent:prime', false));
  return { hook, events, chosen };
}

function* walk(node) {
  if (Array.isArray(node)) { for (const item of node) yield* walk(item); return; }
  if (!node || typeof node !== 'object' || !('props' in node)) return;
  yield node;
  yield* walk(node.props.children);
}
const find = (tree, match) => [...walk(tree)].find(match);
const className = (name) => (node) => typeof node.props.className === 'string' && node.props.className.split(' ').includes(name);

async function chip(props) {
  return renderHook(() => BindingChipSelect({ bindings: [], disabled: false, ...props }));
}

test('choosing a pool row in the open chat menu selects the pool reference and stores no recent', async () => {
  const { hook, chosen } = await picker();
  const options = hook.current.options;
  assert.ok(options.some((option) => option.key === poolOptionKey(pool.pool_id)), 'the menu lists the pool');
  const used = [];
  const prefs = { pins: new Set(), recents: new Map(), error: '', use: (...ref) => used.push(ref), pin: () => undefined };
  const menu = await chip({ options, selectedRouteModel: null, onChange: hook.current.choose, prefs });
  find(menu.current, className('gormlinComposer__bindingChipSelect')).props.onClick();
  await menu.settle();
  const list = find(menu.current, (node) => node.type === ModelPickerList);
  assert.ok(list, 'the menu opened');
  const rows = ModelPickerList(list.props);
  const row = find(rows, (node) => node.type === ComposerModelChoiceRow && node.props.option.key === poolOptionKey(pool.pool_id));
  ComposerModelChoiceRow(row.props).props.onClick();
  await hook.settle();
  assert.deepEqual(chosen.map((choice) => choice.pool_id), [pool.pool_id], 'the conversation choice is set to the pool');
  assert.equal(chosen[0].account_id, '');
  assert.equal(hook.current.error, '');
  assert.equal(hook.current.choiceError, '');
  assert.deepEqual(used, [], 'a pool pick is not written to recents');
  assert.equal(find(rows, (node) => node.props['aria-label'] === `Pin ${pool.name}`), undefined, 'a pool row offers no pin');
});

test('the chip names the selected pool, and a saved pool reads as reading before the pool list lands', async () => {
  const { hook } = await picker({ selected: poolChoice() });
  const face = await chip({ options: hook.current.options, selectedRouteModel: poolChoice() });
  const trigger = find(face.current, className('gormlinComposer__bindingChipSelect'));
  assert.match(trigger.props['aria-label'], /Pool · zz-pool-b/);
  assert.doesNotMatch(trigger.props['aria-label'], /Choose model/);
  assert.equal(find(trigger, className('gormlinComposer__modelChoiceName')).props.children, pool.name);
  const reading = await picker({ selected: poolChoice(), pools: null });
  const saved = reading.hook.current.options.find((option) => option.routeModel?.pool_id === pool.pool_id);
  assert.ok(saved, 'the saved pool keeps a row while the pool list is read');
  assert.notEqual(saved.label, 'Deleted pool');
  assert.equal(saved.unavailableReason, undefined);
});

test('a refused pick says why: a row no longer listed, and a host refusal of the pool choice', async () => {
  const gone = await picker();
  gone.hook.current.choose(poolOptionKey('pool-deleted-meanwhile'));
  await gone.hook.settle();
  // A pick that was not applied is the person's own action, shown as choiceError; error is only a failed model listing.
  assert.notEqual(gone.hook.current.choiceError, '', 'an unlisted row shows a cause');
  assert.equal(gone.hook.current.error, '', 'a refused pick is not drawn as a listing failure');
  assert.deepEqual(gone.chosen, [], 'an unlisted row sends nothing');
  assert.ok(gone.events.some((event) => event.level === 'warn' && event.event === 'composer.model_choice.refused'), 'the refusal reaches the host log');
  const refused = await picker({ refusal: 'ERR-CONFIG-INVALID: pool "zz-pool-b" is not configured' });
  refused.hook.current.choose(poolOptionKey(pool.pool_id));
  await refused.hook.settle();
  assert.equal(refused.chosen.length, 1);
  assert.equal(refused.hook.current.choiceError, 'ERR-CONFIG-INVALID: pool "zz-pool-b" is not configured');
  assert.equal(refused.hook.current.error, '');
});

function poolChoice() {
  return { pool_id: pool.pool_id, account_id: '', route_instance_id: '', route_type_id: '', route_generation: 0,
    credential_reference_id: '', credential_generation: 0, configuration_revision: 0, billing_lane_id: '',
    vendor_model_id: '', execution_mode: 'ordinary', observation_id: '' };
}

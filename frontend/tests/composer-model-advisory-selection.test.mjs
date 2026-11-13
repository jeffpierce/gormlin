import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/composerModelChoice.tsx', import.meta.url)), formats: ['es'], fileName: 'composer-model-choice' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { composerModelOption, activateComposerModelOption, ComposerModelChoiceRow, renderChoice, renderSelectedChoice } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const route = { account_id: 'account-local-2', route_instance_id: 'route-local-2', route_type_id: 'RT-OLLAMA-LOCAL',
  generation: 10, credential_reference_id: 'credential-local-2', billing_lane_id: 'payer-local-2', label: 'Ollama local 2' };
const reply = { account_id: route.account_id, route_instance_id: route.route_instance_id, route_type_id: route.route_type_id,
  route_generation: route.generation, credential_reference_id: route.credential_reference_id, credential_generation: 10,
  config_revision: 42, observation_id: 'actual-route-observation' };

test('provider model notes stay advisory in the actual mouse/keyboard row; missing route stays blocked and account prefix stays visible', () => {
  const notes = [
    ['ollama: remote_model_prohibited_on_local_route', 'Cloud model · choose cloud connection'],
    ['ollama: local_model_unavailable_on_cloud_relay', 'Local model · choose local connection'],
    ['ollama: chat_completion_unsupported', 'Chat not advertised'],
    ['ollama: relay_account_mismatch', 'Ollama app signed into another account · see Admin › Providers'],
    ['ollama: relay_account_unavailable', 'Ollama sign-in not confirmed · sign in to the Ollama app'],
    ['ollama: unknown_model_diagnostic', 'Model note · see Admin › Providers'],
    ['Provider observed a preview model', 'Provider observed a preview model'],
  ];
  for (const [note, caption] of notes) {
    const model = { id: 'deepseek-v4-flash:preview-cloud', display_name: 'DeepSeek V4 Flash', unavailable_reason: note };
    const original = structuredClone(model);
    const option = composerModelOption(model, route, 'Ollama · local 2', reply, 'ordinary');
    assert.equal(option.unavailableReason, undefined); assert.equal(option.modelNote, note);
    assert.deepEqual(model, original);
    const chosen = [], navigated = [];
    const row = ComposerModelChoiceRow({ option, selected: false, onNavigate: (event) => navigated.push(event.key),
      onSelect: (choice, key) => chosen.push({ choice, key }) });
    assert.equal(row.props['aria-disabled'], false);
    row.props.onClick();
    // The row is a native button: Enter and Space activate it through the browser's click, so onKeyDown only navigates.
    for (const key of ['Enter', ' ']) row.props.onKeyDown({ key, preventDefault() {} });
    assert.deepEqual(navigated, ['Enter', ' ']); navigated.length = 0;
    assert.equal(chosen.length, 1);
    for (const selected of chosen) { assert.strictEqual(selected.choice, option.routeModel); assert.equal(selected.key, option.key); }
    assert.deepEqual(option.routeModel, { account_id: route.account_id, route_instance_id: route.route_instance_id,
      route_type_id: route.route_type_id, route_generation: 10, credential_reference_id: route.credential_reference_id,
      credential_generation: 10, configuration_revision: 42, billing_lane_id: route.billing_lane_id,
      vendor_model_id: model.id, execution_mode: 'ordinary', observation_id: reply.observation_id });
    row.props.onKeyDown({ key: 'ArrowDown' }); assert.deepEqual(navigated, ['ArrowDown']);
    const html = renderChoice(option);
    assert.match(html, /Ollama · local 2 ·<\/span> <wbr\/><span[^>]*>DeepSeek V4 Flash/);
    // The caption names the model ID; the ordinary mode is not named (ComposerModelChoiceRow.tsx).
    assert.match(html, /gormlinComposer__modelOptionMeta">[^<]*deepseek-v4-flash:preview-cloud/);
    if (caption) assert.ok(html.includes(caption));
    assert.ok(!html.includes(note) || caption.includes(note), 'a diagnostic code stays in the option and Admin, never on the picker row');
    const chip = renderSelectedChoice(option);
    assert.match(chip, /bindingChipText[^>]*><span[^>]*>Ollama · local 2 ·[ \u00a0]<\/span><wbr\/><span[^>]*>DeepSeek V4 Flash/);
    assert.ok(chip.includes(`model ID ${model.id}`));
  }
  const noRoute = composerModelOption({ id: 'model', unavailable_reason: notes[0][0] }, { ...route, billing_lane_id: '' }, 'Ollama · local 2', reply, 'ordinary');
  const causeRow = { ...noRoute, modelId: '', label: 'Account route is disabled.', unavailableReason: 'Account route is disabled.' };
  for (const option of [noRoute, causeRow]) {
    let selected = 0;
    const onSelect = () => { selected++; };
    const row = ComposerModelChoiceRow({ option, selected: false, onNavigate: () => undefined, onSelect });
    assert.equal(row.props['aria-disabled'], true);
    row.props.onClick();
    for (const key of ['Enter', ' ']) row.props.onKeyDown({ key, preventDefault() {} });
    assert.equal(activateComposerModelOption(option, onSelect), false);
    assert.equal(selected, 0);
  }
});

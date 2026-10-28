import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function loadSource(name) {
  const built = await build({ configFile: false, logLevel: 'silent',
    build: { write: false, minify: false, lib: {
      entry: fileURLToPath(new URL(`../src/shell/${name}.ts`, import.meta.url)), formats: ['es'], fileName: name,
    } },
  });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { newController, hydrateController } = await loadSource('conversationControllerState');
const { restoredBindingHold } = await loadSource('conversationBindingSelection');
const coordinate = { conversation_id: 'conversation', standing_agent_id: 'agent', head_id: 'head', generation: 1 };
const attachment = { attachment_id: 'view', attachment_revision: 1, endpoint_id: 'endpoint',
  conversation_id: 'conversation', acknowledged_sequence: 0, closed: false };
const recorded = { model_binding_id: 'native-luna', account_id: 'account', route_instance_id: 'native-route',
  route_type_id: 'native', route_generation: 4, vendor_model_id: 'luna', execution_mode: 'native_agent' };
const currentBinding = { ...recorded, label: 'Luna', route_generation: 9 };
const fresh = () => newController(coordinate, attachment, 'Saved conversation', 'anthropic-default');
const reply = (binding = recorded) => ({ attachment, transcript: { ...coordinate, messages: [] },
  snapshot_sequence: 12, pending_frames: [], dispatches: [], legacy_transcript_coverage: false,
  last_accepted_binding: binding === null ? null : { binding, conversation_sequence: 8 } });

test('fresh hydration restores exact accepted choice and sequence, including an absent catalog ID', () => {
  const restored = hydrateController(fresh(), reply());
  assert.equal(restored.selectedBindingId, 'native-luna');
  assert.equal(restored.modelChoiceInitialized, true);
  assert.deepEqual(restored.restoredBinding, recorded);
  assert.equal(restored.restoredBindingSequence, 8);
  assert.ok(restoredBindingHold(restored, []));
  assert.equal(restoredBindingHold(restored, [currentBinding]), null);
});

test('an explicit choice in the latest controller wins over the in-flight hydration', () => {
  for (const selectedBindingId of ['explicit-other', 'anthropic-default']) {
    const latest = { ...fresh(), selectedBindingId, modelChoiceInitialized: true };
    const restored = hydrateController(latest, reply());
    assert.equal(restored.selectedBindingId, selectedBindingId);
    assert.equal(restored.restoredBinding, null);
    assert.equal(restored.restoredBindingSequence, null);
  }
});

test('reattachment and subsequent hydration retain initialized choice and draft', () => {
  const initialized = hydrateController(fresh(), reply());
  const reattached = { ...initialized, draft: 'retained draft', hydrated: false };
  const hydrated = hydrateController(reattached, reply({ ...recorded, model_binding_id: 'different-history' }));
  assert.equal(hydrated.selectedBindingId, recorded.model_binding_id);
  assert.deepEqual(hydrated.restoredBinding, recorded);
  assert.equal(hydrated.draft, 'retained draft');
});

test('no-history hydration leaves the choice to the host projection; an explicit choice stays explicit', () => {
  // The client no longer carries a default binding: with no accepted history and no
  // host model_choice projection nothing is selected or initialized.
  const empty = hydrateController(fresh(), reply(null));
  assert.equal(empty.selectedBindingId, '');
  assert.equal(empty.modelChoiceInitialized, false);
  assert.equal(empty.restoredBinding, null);
  const explicit = { ...fresh(), selectedBindingId: 'agent-default', modelChoiceInitialized: true };
  assert.equal(hydrateController(explicit, reply()).selectedBindingId, 'agent-default');
});

test('same-ID semantic replacements remain held while route generation may advance', () => {
  const restored = hydrateController(fresh(), reply());
  for (const field of ['account_id', 'route_instance_id', 'route_type_id', 'vendor_model_id', 'execution_mode']) {
    const changed = { ...currentBinding, [field]: `different-${field}` };
    const hold = restoredBindingHold(restored, [changed]);
    assert.ok(hold, field);
    assert.deepEqual(hold.current, changed);
  }
  assert.ok(restoredBindingHold(restored, [{ ...currentBinding, route_instance_id: undefined }]));
  assert.equal(restoredBindingHold(restored, [currentBinding]), null);
  const explicit = { ...restored, modelChoiceInitialized: true, restoredBinding: null, restoredBindingSequence: null };
  assert.equal(restoredBindingHold(explicit, [{ ...currentBinding, account_id: 'explicit-new-account' }]), null);
});

test('snapshot qualification rejects future observations but does not impose model-add ID bounds on history', () => {
  const future = reply(); future.last_accepted_binding.conversation_sequence = 13;
  assert.throws(() => hydrateController(fresh(), future), /not qualified/);
  const longID = 'historical-id-'.repeat(100);
  assert.equal(hydrateController(fresh(), reply({ ...recorded, model_binding_id: longID })).selectedBindingId, longID);
});

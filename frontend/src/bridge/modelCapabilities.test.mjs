import assert from 'node:assert/strict';
import test from 'node:test';
import { advertisedEffort, effortChoices, imageInputSupport, parseModelFactFields, resolveConcreteEffort } from './modelCapabilities.ts';

// Wire contract with seam.ModelCapabilities.InputModalities, which the host's image hydrator also reads.
test('input modalities give the composer accepted, not accepted, or unknown image input', () => {
  const support = (capabilities) => imageInputSupport(parseModelFactFields({ capabilities }).capabilities);
  assert.equal(support({ input_modalities: ['text', 'image'] }), 'accepted');
  assert.equal(support({ input_modalities: ['text'] }), 'not_accepted');
  assert.equal(support({ effort: { supported: true } }), 'not_reported');
  assert.equal(support({ input_modalities: 'image' }), 'not_reported');
  assert.equal(support(undefined), 'not_reported');
});

test('only advertised, supported levels are offered; no default entries; saved/Admin tokens are not injected', () => {
  const facts = parseModelFactFields({ capabilities: { effort: {
    supported: true, default: 'high', levels: { low: { supported: true }, high: {}, xhigh: { supported: false } },
  } } });
  assert.deepEqual(effortChoices(facts.capabilities), [{ value: 'low' }, { value: 'high' }]);
  assert.deepEqual(advertisedEffort(facts.capabilities), { levels: ['low', 'high'], default: 'high' });
});

test('known native efforts use intensity order; unknown tokens follow alphabetically', () => {
  const facts = parseModelFactFields({ capabilities: { effort: { supported: true, default: 'vendor-fast', levels: {
    'vendor-z': {}, max: { supported: true }, high: { supported: true }, minimal: { supported: true },
    xhigh: { supported: true }, none: { supported: true }, 'vendor-a': {}, low: { supported: true }, medium: { supported: true },
  } } } });
  assert.deepEqual(effortChoices(facts.capabilities).map((choice) => choice.value), [
    'none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'vendor-a', 'vendor-z',
  ]);
  assert.equal(advertisedEffort(facts.capabilities).default, undefined, 'a default that is not a level is ignored');
});

test('a model that reports effort unsupported, or nothing, has no effort choices', () => {
  const off = parseModelFactFields({ capabilities: { effort: { supported: false, levels: { low: { supported: false } } } } });
  assert.deepEqual(effortChoices(off.capabilities), []);
  assert.deepEqual(effortChoices(undefined), []);
});

test('concrete effort: valid chat override, then agent/Admin default, then model default, medium, first level', () => {
  const luna = advertisedEffort(parseModelFactFields({ capabilities: { effort: { default: 'medium', levels: {
    none: { supported: true }, low: { supported: true }, medium: { supported: true }, high: { supported: true } } } } }).capabilities);
  assert.deepEqual(resolveConcreteEffort(luna, 'high', 'low', 'admin'), { value: 'high', source: 'chat' });
  assert.deepEqual(resolveConcreteEffort(luna, 'provider_default', 'low', 'agent'), { value: 'low', source: 'agent' });
  assert.deepEqual(resolveConcreteEffort(luna, '', 'xhigh', 'admin'), { value: 'medium', source: 'model' });
  const noDefault = { levels: ['low', 'medium', 'high'] };
  assert.deepEqual(resolveConcreteEffort(noDefault, '', 'provider_default', 'admin'), { value: 'medium', source: 'fallback' });
  assert.deepEqual(resolveConcreteEffort({ levels: ['low', 'high'] }, '', '', 'admin'), { value: 'low', source: 'fallback' });
  assert.deepEqual(resolveConcreteEffort({ levels: [] }, 'high', 'medium', 'admin'), { value: '', source: 'none' });
});

test('provider creation time remains distinct from release metadata', () => {
  assert.deepEqual(parseModelFactFields({ released_at: '2026-06-01T00:00:00Z', created_at: '2026-10-01T00:00:00Z' }), {
    released_at: '2026-06-01T00:00:00Z', created_at: '2026-10-01T00:00:00Z',
  });
  assert.deepEqual(parseModelFactFields({ created_at: 'not a date' }), {});
});

test('invalid optional facts stay unknown without discarding a valid model row', () => {
  const facts = parseModelFactFields({ capabilities: { effort: { levels: { xhigh: 'bad' } }, line: 42,
    released_at: 'not a date', lifecycle: ['bad'] } });
  assert.deepEqual(facts, {});
  assert.deepEqual(effortChoices(undefined), []);
});

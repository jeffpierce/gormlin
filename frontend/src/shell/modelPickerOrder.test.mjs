import assert from 'node:assert/strict';
import test from 'node:test';
import { arrangeModels, DEFAULT_PICKER_FILTERS, formatContext, formatPrice, MODEL_PICKER_ORDER_RULE, NO_TOOL_CALLING_REASON, pinKey } from './modelPickerOrder.ts';
import { EMPTY_PICKER_PREFS, fromWire, recordUse, toWire, togglePin } from './modelPickerPrefs.ts';

const m = (modelId, extra = {}) => ({ key: `acct|${modelId}`, accountId: 'acct', shortname: 'Acme', modelId, label: extra.label ?? modelId, ...extra });
const ctx = (over = {}) => ({ pins: new Set(), recents: new Map(), filters: { ...DEFAULT_PICKER_FILTERS, toolCalling: false }, query: '', ...over });
const ids = (arr) => arr.entries.map((e) => e.model.modelId);

const catalog = [
  m('zeta/new', { createdAt: '2026-05-01T00:00:00Z' }), m('zeta/old', { createdAt: '2024-01-01T00:00:00Z' }),
  m('Alpha/b'), m('alpha/a'), m('zeta/undated-b'), m('zeta/undated-a'), m('plain-model'),
  m('beta/x', { releasedAt: '2025-01-01T00:00:00Z', createdAt: '2020-01-01T00:00:00Z' }),
];

test('the exported rule sentence is stable', () => {
  assert.equal(MODEL_PICKER_ORDER_RULE, 'Auto first, then pinned, then recently used, then A-Z by vendor with the newest releases first.');
});

test('vendors sort alphabetically case-insensitively; no-slash ids sort under the account vendor', () => {
  const out = arrangeModels(catalog, ctx());
  assert.deepEqual(out.entries.map((e) => e.vendor), ['Acme', 'alpha', 'Alpha', 'beta', 'zeta', 'zeta', 'zeta', 'zeta']);
  assert.equal(ids(out)[0], 'plain-model');
});

test('within a vendor: dated newest first, dated before undated, undated by id ascending', () => {
  const zeta = ids(arrangeModels(catalog, ctx())).filter((id) => id.startsWith('zeta/'));
  assert.deepEqual(zeta, ['zeta/new', 'zeta/old', 'zeta/undated-a', 'zeta/undated-b']);
});

test('pinned beats recent beats the grouped rest, and each model appears once', () => {
  const context = ctx({
    pins: new Set([pinKey('acct', 'zeta/old'), pinKey('acct', 'beta/x')]),
    recents: new Map([[pinKey('acct', 'beta/x'), 5], [pinKey('acct', 'alpha/a'), 10], [pinKey('acct', 'plain-model'), 20]]),
  });
  const out = arrangeModels([...catalog, catalog[0]], context);
  assert.deepEqual(out.entries.slice(0, 5).map((e) => [e.model.modelId, e.tier]),
    [['beta/x', 'pinned'], ['zeta/old', 'pinned'], ['plain-model', 'recent'], ['alpha/a', 'recent'], ['Alpha/b', 'rest']]);
  assert.equal(new Set(ids(out)).size, ids(out).length);
  assert.equal(ids(out).length, catalog.length);
});

test('output is identical for every input permutation', () => {
  const context = ctx({ recents: new Map([[pinKey('acct', 'alpha/a'), 3]]) });
  const expected = ids(arrangeModels(catalog, context));
  for (let seed = 1; seed <= 25; seed++) {
    const shuffled = [...catalog].sort((a, b) => ((a.modelId.length * seed) % 7) - ((b.modelId.length * seed) % 7) || (seed % 2 ? 1 : -1));
    assert.deepEqual(ids(arrangeModels(shuffled, context)), expected);
  }
  assert.deepEqual(ids(arrangeModels([...catalog].reverse(), context)), expected);
});

test('tool calling chip: known-false is shown disabled with the reason, unknown and true stay enabled', () => {
  const models = [m('v/no', { capabilities: { tool_calling: false } }), m('v/yes', { capabilities: { tool_calling: true } }), m('v/unknown')];
  const out = arrangeModels(models, ctx({ filters: { ...DEFAULT_PICKER_FILTERS } }));
  assert.equal(out.hiddenByFilters, 0);
  assert.deepEqual(out.entries.map((e) => [e.model.modelId, e.disabledReason]),
    [['v/no', NO_TOOL_CALLING_REASON], ['v/unknown', undefined], ['v/yes', undefined]]);
  assert.equal(NO_TOOL_CALLING_REASON, 'No tool calling - agents need tools');
  const off = arrangeModels(models, ctx());
  assert.ok(off.entries.every((e) => e.disabledReason === undefined));
});

test('reasoning, vision and min-context exclude only known failures and are counted', () => {
  const models = [
    m('v/r-no', { capabilities: { reasoning: false } }), m('v/r-yes', { capabilities: { reasoning: true } }), m('v/r-unk'),
    m('v/img', { capabilities: { input_modalities: ['text', 'image'] } }), m('v/txt', { capabilities: { input_modalities: ['text'] } }),
    m('v/big', { inputTokenLimit: 200000 }), m('v/small', { inputTokenLimit: 8000 }),
  ];
  const base = { ...DEFAULT_PICKER_FILTERS, toolCalling: false };
  let out = arrangeModels(models, ctx({ filters: { ...base, reasoning: true } }));
  assert.ok(!ids(out).includes('v/r-no') && ids(out).includes('v/r-unk') && ids(out).includes('v/r-yes'));
  assert.equal(out.hiddenByFilters, 1);
  out = arrangeModels(models, ctx({ filters: { ...base, vision: true } }));
  assert.ok(!ids(out).includes('v/txt') && ids(out).includes('v/img') && ids(out).includes('v/r-unk'));
  out = arrangeModels(models, ctx({ filters: { ...base, minContext: 128000 } }));
  assert.ok(!ids(out).includes('v/small') && ids(out).includes('v/big') && ids(out).includes('v/r-unk'));
  assert.equal(out.hiddenByFilters, 1);
});

test('search is a case-insensitive substring match on id and display name', () => {
  const models = [m('acme/model-one', { label: 'Fancy Name' }), m('acme/other', { label: 'Plain' })];
  assert.deepEqual(ids(arrangeModels(models, ctx({ query: 'MODEL-ON' }))), ['acme/model-one']);
  assert.deepEqual(ids(arrangeModels(models, ctx({ query: 'fancy' }))), ['acme/model-one']);
  assert.deepEqual(ids(arrangeModels(models, ctx({ query: 'zzz' }))), []);
});

test('context and price formatting', () => {
  assert.equal(formatContext(128000), '128K');
  assert.equal(formatContext(1000000), '1M');
  assert.equal(formatContext(undefined), 'context unknown');
  assert.equal(formatPrice({ input_per_million: '0.15', output_per_million: '0.60' }), '$0.15 in / $0.60 out per 1M');
  assert.equal(formatPrice(undefined), 'unpriced');
});

test('prefs: pin toggle, bounded recents, host wire round trip', () => {
  let prefs = togglePin(EMPTY_PICKER_PREFS, pinKey('a', 'x/y'));
  assert.deepEqual(prefs.pins, [pinKey('a', 'x/y')]);
  assert.deepEqual(togglePin(prefs, pinKey('a', 'x/y')).pins, []);
  prefs = recordUse(prefs, pinKey('a', 'x/z'), 99);
  assert.equal(prefs.recents[pinKey('a', 'x/z')], 99);
  const wire = toWire(prefs);
  assert.deepEqual(wire.pinned, [{ account_id: 'a', model_id: 'x/y' }]);
  assert.deepEqual(wire.recent, [{ account_id: 'a', model_id: 'x/z' }]);
  assert.deepEqual(toWire(fromWire(wire)), wire);
  let many = EMPTY_PICKER_PREFS;
  for (let i = 0; i < 30; i += 1) many = recordUse(many, pinKey('a', `m${i}`), 1000 + i);
  assert.equal(toWire(many).recent.length, 20);
  assert.equal(toWire(many).recent[0].model_id, 'm29');
});

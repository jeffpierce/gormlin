import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function importEntry(path, fileName) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName } } });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const [{ windowSourceText }, { ContextWindowChoice, renderToStaticMarkup, createElement }] = await Promise.all([
  importEntry('../src/usage/contextMeasurementText.ts', 'text'),
  importEntry('./fixtures/contextWindowChoiceEntry.tsx', 'choice'),
]);

const base = { status: 'observed', reason: '', input_tokens: 10, window_tokens: 100000, usable_tokens: 90000, reserve_tokens: 10000,
  window_source_vendor: 'Anthropic', window_model_limit_tokens: 200000, window_price_tier_tokens: 100000 };
const cap = { ...base, window_capped: 'long_context_pricing_tier' };

test('default cap, following the account', () => {
  const text = windowSourceText({ ...cap, window_choice: '', window_full_source: 'none' });
  assert.match(text, /Window capped at 100,000 tokens/);
  assert.match(text, /Following this account’s setting; change it for this conversation under Context window above/);
});
test('conversation chose the price line', () => {
  assert.match(windowSourceText({ ...cap, window_choice: 'price_line' }), /Chosen for this conversation; change it under Context window above/);
});
test('full window chosen by the conversation', () => {
  const text = windowSourceText({ ...base, window_choice: 'full', window_full_source: 'conversation', window_long_context_opt_in: true });
  assert.match(text, /^This conversation uses the model’s full 200,000-token window; past 100,000 input tokens/);
  assert.match(text, /Chosen for this conversation/);
});
test('full window from the account', () => {
  const text = windowSourceText({ ...base, window_choice: '', window_full_source: 'account', window_long_context_opt_in: true });
  assert.match(text, /^This account uses the model’s full 200,000-token window/);
  assert.match(text, /Following this account’s setting/);
});
test('model without a price line says nothing about one, and shows no control', () => {
  const none = { status: 'observed', reason: '', input_tokens: 10, window_tokens: 100000, usable_tokens: 90000, reserve_tokens: 10000, window_model_limit_tokens: 200000 };
  assert.doesNotMatch(windowSourceText(none), /price|Admin/);
  assert.equal(renderToStaticMarkup(createElement(ContextWindowChoice, { measurement: none, choice: '', busy: false, error: null, onChange() {} })), '');
});
test('control markup in each situation', () => {
  const html = (measurement, choice, extra = {}) => renderToStaticMarkup(createElement(ContextWindowChoice, { measurement, choice, busy: false, error: null, onChange() {}, ...extra }));
  const account = html({ ...base, window_long_context_opt_in: true }, '');
  assert.match(account, /<legend>Context window<\/legend>/);
  assert.match(account, /Compact at 100,000 tokens \(standard price\)/);
  assert.match(account, /Use the full 200,000 tokens \(higher price past 100,000\)/);
  assert.match(account, /checked="" value="full"/);
  assert.match(account, /Following this account’s setting\./);
  assert.match(html(cap, 'price_line'), /checked="" value="price_line"/);
  assert.match(html(cap, 'price_line'), /Chosen for this conversation\./);
  assert.match(html(cap, '', { busy: true }), /<fieldset[^>]*disabled/);
  assert.match(html(cap, '', { error: 'host said no' }), /role="alert">host said no/);
});

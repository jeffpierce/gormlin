import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, lib: { entry: fileURLToPath(new URL('./fixtures/compatPriceRender.tsx', import.meta.url)), formats: ['es'], fileName: 'compat-price-render' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((i) => i.type === 'chunk' && i.isEntry);
const { renderAddForm, renderPriceSetting, renderPanel } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const SENTENCE = 'A host that is not on this computer needs a price. Enter one, or 0 if it is free.';
const radios = (markup) => [...markup.matchAll(/<input type="radio"[^>]*value="([a-z]+)"[^>]*>/g)].map((m) => m[1]);
const checked = (markup) => [...markup.matchAll(/<input type="radio"[^>]*>/g)].map((m) => m[0])
  .filter((input) => input.includes('checked=""')).map((input) => /value="([a-z]+)"/.exec(input)[1]);
const connect = (markup) => /<button type="submit"[^>]*aria-disabled="(true|false)"[^>]*>Connect<\/button>/.exec(markup)?.[1];
const plain = (markup) => markup.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ');

test('the add form on this computer offers No price and starts on it', () => {
  const markup = renderAddForm('custom', [{ displayName: 'LM Studio' }, { baseURL: 'http://localhost:1234/v1' }]);
  assert.deepEqual(radios(markup), ['operator', 'unpriced']);
  assert.deepEqual(checked(markup), ['unpriced']);
  assert.match(plain(markup), /No price: runs on this computer/);
  assert.equal(connect(markup), 'false');
  assert.doesNotMatch(markup, /<button type="submit"[^>]* disabled=""/);
});

test('moved off this computer: a typed price with empty fields, the reason, and Connect unavailable but focusable', () => {
  const markup = renderAddForm('custom', [{ displayName: 'Example host' }, { baseURL: 'http://localhost:1234/v1' }, { baseURL: 'https://llm.example.com/v1' }]);
  assert.deepEqual(radios(markup), ['operator']);
  assert.deepEqual(checked(markup), ['operator']);
  assert.match(markup, /placeholder="0.25"[^>]*value=""/);
  assert.ok(plain(markup).includes(SENTENCE));
  assert.equal(connect(markup), 'true');
  assert.doesNotMatch(markup, /<button type="submit"[^>]* disabled=""/);
  const fresh = renderAddForm('fireworks', []);
  assert.deepEqual(checked(fresh), ['operator']);
  assert.ok(plain(fresh).includes('Enter the input and output prices, or 0 for a host that is free.'));
});

test('0 and 0 typed for a host elsewhere is a price: Connect is available', () => {
  const markup = renderAddForm('custom', [{ displayName: 'Example host' }, { baseURL: 'https://llm.example.com/v1' }, { inputPrice: '0' }, { outputPrice: '0' }]);
  assert.equal(connect(markup), 'false');
  assert.doesNotMatch(plain(markup), /Enter the|needs a price/);
  const openrouter = renderAddForm('openrouter', []);
  assert.deepEqual(radios(openrouter), ['listing', 'operator']);
  assert.deepEqual(checked(openrouter), ['listing']);
});

test('a saved account elsewhere with no price warns on its row, and Set price opens on a typed price', () => {
  const panel = renderPanel('unpriced');
  assert.ok(plain(panel).includes('This host has no price, so its spending is not measured and a money ceiling holds its requests.'));
  assert.match(panel, /<summary>[\s\S]*Set price<\/button>[\s\S]*<\/summary>/);
  const priced = renderPanel('operator', '0', '0');
  assert.doesNotMatch(plain(priced), /has no price/);
  assert.ok(plain(priced).includes('Typed price: 0 in, 0 out (dollars per million tokens)'));
  const setting = renderPriceSetting('unpriced', false);
  assert.deepEqual(radios(setting), ['operator']);
  assert.ok(plain(setting).includes(SENTENCE));
  assert.match(setting, /<button type="submit"[^>]*aria-disabled="true"[^>]*>Save<\/button>/);
  const local = renderPriceSetting('unpriced', true);
  assert.deepEqual(radios(local), ['operator', 'unpriced']);
  assert.deepEqual(checked(local), ['unpriced']);
  assert.match(local, /aria-disabled="false"[^>]*>Save<\/button>/);
});

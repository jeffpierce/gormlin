// The expression web_search runs in DuckDuckGo's page (internal/tools/websearch/duckduckgo.js), against shortened pages.
// duckduckgo_read.json is what it returns for the results page; the Go tests continue from that file.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';

const file = (name) => readFileSync(new URL(`../../internal/tools/websearch/${name}`, import.meta.url), 'utf8');
const read = (page) => {
  const { window } = new JSDOM(file(`testdata/duckduckgo_${page}.html`), { runScripts: 'outside-only' });
  return JSON.parse(window.eval(`JSON.stringify((\n${file('duckduckgo.js')}\n))`));
};

test('the results page gives its results without the ad', () => {
  assert.deepEqual(read('results'), JSON.parse(file('testdata/duckduckgo_read.json')));
});

test('the no-results page and the challenge page are told apart', () => {
  assert.deepEqual(read('none'), { results: [], none: true, challenge: false });
  assert.deepEqual(read('challenge'), { results: [], none: false, challenge: true });
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('search failure row keeps the reset date and browser alternative, with a plain fallback for code-only errors', () => {
  const call = { kind: 'live-tool-call', toolCallId: 'search', name: 'web_search', arguments: { query: 'test' }, status: 'error' };
  const code = 'ERR-WEB-SEARCH-QUOTA';
  const message = "Brave's monthly search quota is used up. Retrying won't help until it resets on 2027-01-01 UTC. You can still use the browser tool's fetch_page on a search engine's results page.";
  const show = errorMessage => toolResultPresentation({ ...call, errorMessage }).summary;
  assert.match(show(JSON.stringify({ code, message })), /monthly search quota.*2027-01-01 UTC.*fetch_page.*results page/);
  assert.match(show(code), /quota or credit.*browser/);
  assert.match(show('ERR-WEB-SEARCH-RATE-LIMIT'), /try again shortly/);
});

test('a search DuckDuckGo answered says so and why, and a double failure shows both causes', () => {
  const call = { kind: 'live-tool-call', toolCallId: 'search', name: 'web_search', arguments: { query: 'test' } };
  const reply = { query: 'test', count: 2, results: [{}, {}], provider: 'duckduckgo', fallback_reason: "Brave's monthly search quota is used up." };
  const done = (result) => toolResultPresentation({ ...call, status: 'done', blocks: [{ kind: 'json', text: JSON.stringify(result) }] }).summary;
  assert.match(done(reply), /2 results returned from DuckDuckGo\. Brave's monthly search quota is used up\./);
  assert.doesNotMatch(done({ ...reply, provider: 'brave', fallback_reason: undefined }), /DuckDuckGo/);
  const message = 'No Brave API key is saved. DuckDuckGo gave no results either: ERR-WEB-FETCH-EGRESS: Blocked by your site rules: html.duckduckgo.com is denied.';
  assert.match(toolResultPresentation({ ...call, status: 'error', errorMessage: JSON.stringify({ code: 'ERR-WEB-SEARCH-CREDENTIAL', message }) }).summary,
    /No Brave API key.*DuckDuckGo.*site rules: html\.duckduckgo\.com is denied/);
});

test('a site rule that stopped the DuckDuckGo search reads as refused, as fetch_page does, with both causes', () => {
  const call = { kind: 'live-tool-call', toolCallId: 'search', name: 'web_search', arguments: { query: 'test' }, status: 'error' };
  const message = "Brave reported an account limit or billing problem. Retrying won't help until the account's billing or limits change. DuckDuckGo gave no results either: egress denied: html.duckduckgo.com is not on the allowlist (policy allowlist, agent agent:prime:main).";
  const show = (fields) => toolResultPresentation({ ...call, errorMessage: JSON.stringify({ code: 'ERR-WEB-SEARCH-QUOTA', message, ...fields }) }).summary;
  assert.match(show({ fallback_code: 'ERR-WEB-FETCH-EGRESS', cause_type: 'policy-hold' }), /refused: Brave reported an account limit.*DuckDuckGo.*html\.duckduckgo\.com is not on the allowlist/);
  assert.match(show({ fallback_code: 'ERR-WEB-FETCH-LOAD' }), /failed: Brave/);
});

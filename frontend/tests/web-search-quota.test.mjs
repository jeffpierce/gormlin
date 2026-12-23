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

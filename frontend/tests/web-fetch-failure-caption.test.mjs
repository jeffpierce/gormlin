import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const fetchCall = { kind: 'live-tool-call', toolCallId: 'toolu_fetch', name: 'web_fetch', arguments: { url: 'https://example.com/' }, status: 'error' };

test('a refused web_fetch does not claim a fetch happened', () => {
  const refused = toolResultPresentation({ ...fetchCall, result: 'ERR-WEB-FETCH-EGRESS: egress denied: 10.0.0.1 is private' }).summary;
  assert.match(refused, /^Could not fetch a page · refused: /);
  const failed = toolResultPresentation({ ...fetchCall, result: 'ERR-WEB-FETCH-TIMEOUT: timed out' }).summary;
  assert.match(failed, /^Could not fetch a page · failed: /);
});

test('the same refusal reads the same when fetch_page arrives as a browser action', () => {
  const folded = { ...fetchCall, name: 'browser', arguments: { action: 'fetch_page', url: 'https://example.com/' } };
  const refused = toolResultPresentation({ ...folded, result: 'ERR-WEB-FETCH-EGRESS: egress denied: 10.0.0.1 is private' }).summary;
  assert.match(refused, /^Could not fetch a page · refused: /);
});

test('only the whole refusal code reads refused, as text or as the JSON reply', () => {
  const word = (result) => / · (refused|failed): /.exec(toolResultPresentation({ ...fetchCall, result }).summary)?.[1];
  for (const [code, want] of [['ERR-WEB-FETCH-EGRESS', 'refused'], ['ERR-TOOL-DENIED', 'refused'], ['ERR-WEB-FETCH-EGRESS-CHECK', 'failed']]) {
    assert.equal(word(`${code}: lookup example.com: no such host`), want, `${code} as text`);
    assert.equal(word(JSON.stringify({ code, message: 'lookup example.com: no such host' })), want, `${code} as JSON`);
  }
});

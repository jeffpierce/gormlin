import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/dagCreateHoldRender.tsx', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderCreateHold } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('unconfirmed creation names the hold and provides no duplicate submission', () => {
  const html = renderCreateHold();
  assert.match(html, /role="status"[^>]*>Run creation needs attention/);
  assert.match(html, /Run run-123 could not be confirmed/);
  assert.match(html, /<button[^>]*disabled[^>]*>Create run<\/button>/);
  assert.doesNotMatch(html, /Retry last action/);
  assert.match(html, /parent.*head.*attachment/);
});

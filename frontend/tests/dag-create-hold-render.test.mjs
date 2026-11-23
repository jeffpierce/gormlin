import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/dagCreateHoldRender.tsx', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderCreateHold } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('an unconfirmed creation says it can be sent again and offers exactly that, not a second create', () => {
  const html = renderCreateHold();
  assert.match(html, /role="status"[^>]*>Run creation was not confirmed\. Send it again/);
  assert.match(html, /cannot create the run twice/);
  assert.match(html, /<button[^>]*disabled[^>]*>Create run<\/button>/);
  assert.match(html, /<button[^>]*>Send again<\/button>/);
  assert.doesNotMatch(html, /saved run state|on hold/);
  assert.match(html, /parent.*head.*attachment/);
});

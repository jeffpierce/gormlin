import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/thinkingSummaryRender.tsx', import.meta.url)), formats: ['es'], fileName: 'thinking-summary' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderThinkingSummary } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('reopened reasoning without displayable summary has an explicit provider state', () => {
  for (const text of [undefined, '', '  ']) {
    const html = renderThinkingSummary(text);
    assert.match(html, /No readable thinking text was supplied by the provider\./);
    assert.doesNotMatch(html, /opaque-continuation-never-display|summary_text/);
  }
});

test('provider supplied summary remains exact and visible', () => {
  const html = renderThinkingSummary('Provider supplied summary.');
  assert.match(html, /Provider supplied summary\./);
  assert.doesNotMatch(html, /No readable thinking|opaque-continuation-never-display/);
});

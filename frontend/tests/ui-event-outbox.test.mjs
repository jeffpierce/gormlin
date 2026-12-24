import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// The WARN/ERROR outbox (src/diagnostic/uiEvent.ts) sends errors that arrive one after another without dropping any.
const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/diagnostic/uiEvent.ts', import.meta.url)), formats: ['es'], fileName: 'u' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const load = () => import('data:text/javascript;base64,' + Buffer.from(chunk.code + `\n//${Math.random()}`).toString('base64'));
const settle = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

test('paced errors drop nothing and send no drop note', async () => {
  const { createUIEventReporter } = await load();
  const sent = [];
  const reporter = createUIEventReporter((event) => { sent.push(event); return Promise.resolve({}); });
  for (let i = 0; i < 40; i += 1) { reporter.report({ level: 'error', event: 'test.paced', cause: `c${i}` }); await settle(2); }
  await settle(100);
  assert.equal(sent.filter((e) => e.event === 'test.paced').length, 40);
  assert.equal(sent.filter((e) => e.event === 'ui.events_dropped').length, 0);
  reporter.dispose();
});

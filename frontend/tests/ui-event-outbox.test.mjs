import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// The WARN/ERROR outbox (src/diagnostic/uiEvent.ts) holds OUTBOX_MAX records; what it drops is reported once as
// ui.events_dropped as soon as there is room, even if no further record ever arrives (uifix3 a5 review item b).
const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/diagnostic/uiEvent.ts', import.meta.url)), formats: ['es'], fileName: 'u' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const load = () => import('data:text/javascript;base64,' + Buffer.from(chunk.code + `\n//${Math.random()}`).toString('base64'));
const settle = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
// Wait until nothing more has been sent for 1 s (each send is one flush, one timer turn apart), at most 30 s.
const quiet = async (sent) => { const end = Date.now() + 30_000; let seen = -1; while (seen !== sent.length && Date.now() < end) { seen = sent.length; await settle(1000); } };

test('300 distinct errors in one tick: 256 sent, then one ui.events_dropped {dropped: 44} with nothing else arriving', async () => {
  const { createUIEventReporter, OUTBOX_MAX } = await load();
  const sent = [];
  const at = [];
  const reporter = createUIEventReporter((event) => { sent.push(event); at.push(performance.now()); return Promise.resolve({}); });
  for (let i = 0; i < 300; i += 1) reporter.report({ level: 'error', event: 'test.distinct', cause: `c${i}` });
  await quiet(sent);
  const drops = sent.filter((e) => e.event === 'ui.events_dropped');
  assert.equal(sent.filter((e) => e.event === 'test.distinct').length, OUTBOX_MAX);
  assert.equal(drops.length, 1, `drop notes sent: ${drops.length}`);
  assert.equal(drops[0].fields.dropped, 300 - OUTBOX_MAX);
  assert.equal(drops[0].level, 'warn');
  assert.equal(sent.at(-1).event, 'ui.events_dropped');
  assert.equal(sent.length, OUTBOX_MAX + 1);
  // The note follows the last record within one flush interval (no slower than the slowest gap between two records).
  const gaps = at.slice(1, OUTBOX_MAX).map((t, i) => t - at[i]);
  const noteGap = at[OUTBOX_MAX] - at[OUTBOX_MAX - 1];
  console.log(`records ${OUTBOX_MAX} in ${Math.round(at[OUTBOX_MAX - 1] - at[0])} ms, max gap ${Math.max(...gaps).toFixed(1)} ms, note after ${noteGap.toFixed(1)} ms`);
  assert.ok(noteGap <= Math.max(...gaps) + 1, `note ${noteGap} ms after the last record`);
  reporter.dispose();
});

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

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/idleBackoff.ts', import.meta.url)), formats: ['es'], fileName: 'idle' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { IdleBackoff } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('dag, review and inbox reads back off while their revision repeats and reset on change', () => {
  const idle = new IdleBackoff(2000, 10_000);
  assert.equal(idle.delayMs(), 2000);
  const delays = [];
  for (let i = 0; i < 5; i += 1) { idle.observe(7); delays.push(idle.delayMs()); }
  assert.deepEqual(delays, [2000, 4000, 8000, 10_000, 10_000]);
  idle.observe(8);
  assert.equal(idle.delayMs(), 2000);
  idle.observe(8); idle.reset();
  assert.equal(idle.delayMs(), 2000);
});

test('a read-time stamp alone does not count as a change', async () => {
  const { observeReply } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
  const idle = new IdleBackoff(2000, 10_000);
  observeReply(idle, { items: [1], observed_at: 'a' });
  observeReply(idle, { items: [1], observed_at: 'b' });
  assert.equal(idle.delayMs(), 4000);
  observeReply(idle, { items: [2], observed_at: 'b' });
  assert.equal(idle.delayMs(), 2000);
});

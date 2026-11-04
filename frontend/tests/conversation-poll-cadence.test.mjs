import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/conversationPollCadence.ts', import.meta.url)), formats: ['es'], fileName: 'cadence' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { ConversationPollCadence, SELECTED_POLL_MAX_MS, BACKGROUND_POLL_MAX_MS } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

// Count how many sweeps (three host reads each) an idle minute costs, ticking every 1.5 s like the journal does.
function idleSweeps(selected) {
  const cadence = new ConversationPollCadence(); let sweeps = 0;
  for (let now = 0; now < 60_000; now += 1500) {
    if (cadence.due('c', selected, now)) { sweeps += 1; cadence.record('c', false, now); }
  }
  return sweeps;
}

test('an idle selected conversation backs off to the stated ceiling', () => {
  assert.ok(idleSweeps(true) <= 9, `selected idle sweeps/min = ${idleSweeps(true)}`);
  assert.equal(new ConversationPollCadence().intervalMs(99, true), SELECTED_POLL_MAX_MS);
});

test('an idle background conversation polls rarely', () => {
  assert.ok(idleSweeps(false) <= 5, `background idle sweeps/min = ${idleSweeps(false)}`);
  assert.equal(new ConversationPollCadence().intervalMs(99, false), BACKGROUND_POLL_MAX_MS);
});

test('an observed change returns to the base interval', () => {
  const cadence = new ConversationPollCadence();
  for (let i = 0; i < 6; i += 1) cadence.record('c', false, i * 1000);
  assert.equal(cadence.due('c', true, 6_000 + 2000), false);
  cadence.record('c', true, 10_000);
  assert.equal(cadence.due('c', true, 11_600), true);
});

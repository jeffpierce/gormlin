import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/parkedWaitingReply.ts', import.meta.url)), formats: ['es'], fileName: 'parked' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { withParkedRuling } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const waiting = { operationId: 'op-1', modelName: 'Claude Haiku 5.5' };
const park = (over) => ({ park_id: 'park-1', conversation_id: 'c-1', operation_id: 'op-1', state: 'parked', ...over });

test('a waiting reply is marked parked only by a parked park for the same operation and conversation', () => {
  assert.equal(withParkedRuling(waiting, 'c-1', [park({})]).parkId, 'park-1');
  assert.equal(withParkedRuling(waiting, 'c-1', [park({ operation_id: 'op-2' })]).parkId, undefined);
  assert.equal(withParkedRuling(waiting, 'c-1', [park({ conversation_id: 'c-2' })]).parkId, undefined);
  assert.equal(withParkedRuling(waiting, 'c-1', [park({ state: 'resuming' })]).parkId, undefined);
  assert.equal(withParkedRuling(waiting, 'c-1', undefined).parkId, undefined);
  assert.equal(withParkedRuling(null, 'c-1', [park({})]), null);
});

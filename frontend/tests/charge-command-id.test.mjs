import assert from 'node:assert/strict';
import { test } from 'node:test';
import { build } from 'vite';
import { fileURLToPath } from 'node:url';

async function loadCommands() {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL('../src/usage/chargeCommandID.ts', import.meta.url)), formats: ['es'], fileName: 'charge-command-id' } } });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}

test('pending charge command survives a dialog remount and clears only on a definite outcome', async () => {
  const { chargeCommandID, finishChargeCommand } = await loadCommands();
  const input = { account_id: 'acct', vendor_id: 'VENDOR-OPENAI', period_start: '2026-11-01T00:00:00.000Z',
    period_end: '2026-12-01T00:00:00.000Z', amount: '20', currency: 'USD', evidence_source: 'receipt' };
  const first = chargeCommandID(input, () => 'command-1');
  // The first component is unmounted; its local state is gone, but module state remains.
  const reopened = chargeCommandID(structuredClone(input), () => 'unexpected-new-command');
  assert.equal(reopened.key, first.key);
  assert.equal(reopened.id, first.id);
  finishChargeCommand(reopened.key, 'uncertain');
  assert.equal(chargeCommandID(input, () => 'unexpected-after-uncertain').id, first.id);
  finishChargeCommand(reopened.key, 'not_written');
  assert.equal(chargeCommandID(input, () => 'command-2').id, 'command-2');
});

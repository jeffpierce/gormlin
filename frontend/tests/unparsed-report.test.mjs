import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/unparsedReport.ts', import.meta.url)), formats: ['es'], fileName: 'u' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createUnparsedReporter } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('an unparsed host message is one structured record per schema and reason per minute, with a count', () => {
  const sent = []; let clock = 0;
  const report = createUnparsedReporter((event) => sent.push(event), 60_000, () => clock);
  for (let i = 0; i < 5; i += 1) report({ reason: 'unknown-schema-version', schema_version: 'gormlin.x.v1', kind: 'event', pending: false, payload_type: 'object' });
  report({ reason: 'missing-payload', schema_version: 'gormlin.x.v1', kind: 'event', pending: false, payload_type: 'object' });
  assert.equal(sent.length, 2);
  assert.deepEqual(sent[0].fields, { reason: 'unknown-schema-version', schema_version: 'gormlin.x.v1', kind: 'event', pending: false, payload_type: 'object', count: 1 });
  clock = 61_000;
  report({ reason: 'unknown-schema-version', schema_version: 'gormlin.x.v1', kind: 'event', pending: false, payload_type: 'object' });
  assert.equal(sent.length, 3);
  assert.equal(sent[2].fields.count, 5, 'the next record carries the 4 suppressed plus this one');
});

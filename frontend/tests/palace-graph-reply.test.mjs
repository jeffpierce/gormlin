import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({
  configFile: false, logLevel: 'silent',
  build: { write: false, minify: false, lib: {
    entry: fileURLToPath(new URL('../src/bridge/schemas.ts', import.meta.url)),
    formats: ['es'], fileName: 'bridge-schemas',
  } },
});
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output)
  .find((item) => item.type === 'chunk' && item.isEntry);
const { parseInbound, Schema } = await import(
  'data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

for (const schema of [Schema.PalaceGraphQuery, Schema.PalaceGraphMutate]) {
  test(`graph reply schema ${schema} is accepted by the inbound parser`, () => {
    const parsed = parseInbound({
      kind: 'reply', schema_version: schema, correlation_id: 'graph-correlation',
      payload: {},
    });
    assert.equal('ok' in parsed, false);
    assert.equal(parsed.schema_version, schema);
    assert.equal(parsed.correlation_id, 'graph-correlation');
  });
}

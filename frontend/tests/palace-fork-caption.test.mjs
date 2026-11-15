import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/palaceToolResultFacts.ts', import.meta.url)), formats: ['es'] } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { describePalaceResult } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const describe = (audit) => describePalaceResult('maintenance', 'audit', JSON.stringify({ audit }));

test('partial fork findings and embedding coverage are both disclosed', () => {
  const text = describe({ coverage_unavailable: 'missing', authority: { fork_heads_complete: false, fork_head_cycles: 2, fork_head_skipped_source_rows: 1 } });
  assert.match(text, /embedding coverage unavailable/);
  assert.match(text, /fork-head findings incomplete \(1 skipped source row, 2 supersession cycles\)/);
});

test('old output does not assert complete findings; explicit completion is distinct', () => {
  assert.match(describe({ authority: {} }), /fork-head completeness not reported/);
  assert.doesNotMatch(describe({ authority: { fork_heads_complete: true } }), /fork-head (findings incomplete|completeness not reported)/);
});

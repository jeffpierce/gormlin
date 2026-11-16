import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./runArtifactsReadPolicy.ts', import.meta.url)), formats: ['es'], fileName: 'runartifactsreadpolicy' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const policy = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);

test('only a pushed read answers without observing the working tree again', { timeout: 30000 }, () => {
  assert.equal(policy.observesWorkingTree('pushed'), false);
  for (const reason of ['opened', 'focus', 'refresh', 'command']) assert.equal(policy.observesWorkingTree(reason), true, reason);
});

test('the catalog follows the dag and jobs change markers', { timeout: 30000 }, () => {
  assert.deepEqual([...policy.ARTIFACT_TOPICS], ['dag', 'jobs']);
});

test('a window focus reads only while the catalog shows and no working-tree read ran within the gap', { timeout: 30000 }, () => {
  const gap = policy.FOCUS_READ_GAP_MS;
  assert.equal(policy.focusReadDue(false, 0, 10_000), false, 'not showing');
  assert.equal(policy.focusReadDue(true, 0, 10_000), true, 'never read');
  assert.equal(policy.focusReadDue(true, 10_000, 10_000 + gap - 1), false, 'inside the gap');
  assert.equal(policy.focusReadDue(true, 10_000, 10_000 + gap), true, 'gap elapsed');
});

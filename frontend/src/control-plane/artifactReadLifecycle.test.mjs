import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./artifactReadLifecycle.ts', import.meta.url)), formats: ['es'], fileName: 'artifact-read-lifecycle' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { noteArtifactReadFailed, noteArtifactReadSucceeded } = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);

test('the artifact reader applies the lifecycle latch at both decision points', () => {
  const source = readFileSync(new URL('./useDAGJobsArtifacts.ts', import.meta.url), 'utf8');
  assert.match(source, /noteArtifactReadSucceeded\(hostClosing\)/);
  assert.match(source, /noteArtifactReadFailed\(hostClosing, hostShutdown\)/);
});

test('artifact reads leave host-closing mode after a successful observation', () => {
  const hostClosing = { current: false };
  noteArtifactReadFailed(hostClosing, true);
  assert.equal(hostClosing.current, true, 'typed host shutdown blocks stale retries');
  noteArtifactReadSucceeded(hostClosing);
  assert.equal(hostClosing.current, false, 'a successful catalog read reopens later reads');
  noteArtifactReadFailed(hostClosing, false);
  assert.equal(hostClosing.current, false, 'an ordinary read failure is not a host shutdown');
});

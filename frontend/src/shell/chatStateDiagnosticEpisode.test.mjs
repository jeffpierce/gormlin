import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./chatStateDiagnosticEpisode.ts', import.meta.url)), formats: ['es'], fileName: 'chat-state-episode' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { reconcileChatStateEpisode } = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);

test('chat diagnostics use the tested continuous-episode transition', () => {
  const source = readFileSync(new URL('./useChatStateDiagnostics.ts', import.meta.url), 'utf8');
  assert.match(source, /reconcileChatStateEpisode\(episode, values\[event\] \|\| '', now, persistenceWindowMs\)/);
});

test('cause changes do not restart or recover a continuous chat-state failure', () => {
  const episode = { cause: 'context deadline exceeded', since: 0, warned: false };
  assert.deepEqual(reconcileChatStateEpisode(episode, 'connection refused', 29_000, 30_000), { active: true });
  assert.equal(episode.since, 0);
  assert.equal(episode.cause, 'connection refused');
  assert.deepEqual(reconcileChatStateEpisode(episode, 'context deadline exceeded', 30_000, 30_000),
    { active: true, warningCause: 'context deadline exceeded' });
  assert.deepEqual(reconcileChatStateEpisode(episode, 'connection refused', 31_000, 30_000), { active: true });
  assert.deepEqual(reconcileChatStateEpisode(episode, '', 32_000, 30_000),
    { active: false, recoveredCause: 'connection refused' });
});

test('a changed transient cause that clears has no false recovery', () => {
  const episode = { cause: 'first read failed', since: 10, warned: false };
  assert.deepEqual(reconcileChatStateEpisode(episode, 'second read failed', 20, 30_000), { active: true });
  assert.deepEqual(reconcileChatStateEpisode(episode, '', 30, 30_000), { active: false });
});

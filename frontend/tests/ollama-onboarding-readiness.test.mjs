import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/ollamaSetupRender.tsx', import.meta.url)), formats: ['es'], fileName: 'ollama-setup' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady, renderOllamaSetup } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const state = (overrides = {}) => ({ platform: 'linux', endpoint_scope: 'local', install_state: 'missing', daemon_state: 'unreachable',
  embedding_state: 'pending', configured_model: 'qwen3-embedding:0.6b', install_available: true,
  install_effects: ['Install only for this user.'], ...overrides });
const controller = (setupState, operation) => ({ reply: { setup_state: setupState, ...(operation ? { operation } : {}) },
  reading: false, error: '', version: 1, start() {}, cancel() {} });

test('absent Ollama presents user-scoped install consent and the vector-storage requirement', () => {
  const observed = state();
  assert.equal(ollamaSetupAction(observed), 'install');
  const markup = renderOllamaSetup(controller(observed));
  assert.match(markup, /Vector storage will not work until Ollama is running and the configured embedding model is ready\./);
  assert.match(markup, /Allow Gormlin to install Ollama and pull this embedding model\?/);
  assert.match(markup, /Install Ollama and pull model/);
});

test('an installed but offline local daemon offers start, not installation or readiness', () => {
  const observed = state({ install_state: 'installed', daemon_state: 'unreachable' });
  assert.equal(ollamaSetupAction(observed), 'start');
  assert.equal(ollamaSetupReady(observed), false);
});

test('reachable Ollama with the embedding missing offers a pull; a verified present model is ready', () => {
  const missing = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  assert.equal(ollamaSetupAction(missing), 'pull');
  const ready = { ...missing, embedding_state: 'present', digest: 'sha256:verified' };
  assert.equal(ollamaSetupAction(ready), undefined);
  assert.equal(ollamaSetupReady(ready), true);
  assert.equal(ollamaSetupReady({ ...ready, digest: undefined }), false);
});

test('external or unsupported install targets never receive a local-install action', () => {
  assert.equal(ollamaSetupAction(state({ endpoint_scope: 'external' })), undefined);
  assert.equal(ollamaSetupAction(state({ install_state: 'unsupported' })), undefined);
  assert.equal(ollamaSetupContinueLabel(ollamaSetupAction(state())), 'Decline and continue');
  assert.equal(ollamaSetupContinueLabel(undefined), 'Continue');
});

test('a failed setup remains visible as a failure with its bounded cause', () => {
  const operation = { operation_id: 'setup-1', kind: 'embedding_setup', status: 'failed', cause: 'endpoint_unavailable',
    model: 'qwen3-embedding:0.6b', endpoint: 'http://127.0.0.1:11434', config_revision: 1, observed_at: '2026-10-20T00:00:00Z' };
  const markup = renderOllamaSetup(controller(state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' }), operation));
  assert.match(markup, /Embedding setup failed/);
  assert.match(markup, /endpoint_unavailable/);
});

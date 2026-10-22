import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({
  configFile: false, logLevel: 'silent',
  build: { write: false, minify: false, lib: {
    entry: fileURLToPath(new URL('../src/startup/startupClient.ts', import.meta.url)),
    formats: ['es'], fileName: 'startup-client',
  } },
});
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createStartupClient } = await import(
  'data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const snapshot = {
  schema_version: 'gormlin.startup.read.v1', startup_id: 'held-startup',
  phase: 'held', config_revision: 18, hold_code: 'ERR-POLICY-UNAVAILABLE',
  hold_cause: 'fingerprint_key_unavailable', message: 'Restore the original fingerprint key and restart.',
  requalify_available: false, reconcile_available: false, targets: [],
};

function nativeEchoHost(reply) {
  const listeners = [];
  globalThis.window = { chrome: { webview: {
    addEventListener(type, listener) { assert.equal(type, 'message'); listeners.push(listener); },
    postMessage(message) {
      const request = JSON.parse(message);
      // go-webview2 v1.0.23 Chromium.MessageReceived echoes this exact string.
      for (const listener of listeners) listener({ data: message });
      queueMicrotask(() => {
        const response = JSON.stringify({ kind: 'reply', payload: {
          schema_version: request.payload.schema_version,
          correlation_id: request.payload.correlation_id, payload: reply,
        } });
        for (const listener of listeners) listener({ data: response });
      });
    },
  } } };
}

test('startup read ignores the native query echo and resolves the real reply', async () => {
  nativeEchoHost(snapshot);
  const client = createStartupClient({ readMs: 250 });
  try { assert.deepEqual(await client.read(), { ...snapshot,
    last_command_id: undefined, pending_expected_revision: undefined }); }
  finally { client.dispose(); delete globalThis.window; }
});

test('repair command echo cannot consume its pending response', async () => {
  nativeEchoHost(snapshot);
  const client = createStartupClient({ repairMs: 250 });
  try {
    assert.equal((await client.repair({
      startup_id: 'held-startup', command_id: 'repair-1',
      expected_revision: 18, action: 'reconcile',
    })).startup_id, 'held-startup');
  } finally { client.dispose(); delete globalThis.window; }
});

test('a malformed real reply remains rejected after ignoring the request echo', async () => {
  nativeEchoHost({ ...snapshot, schema_version: undefined });
  const client = createStartupClient({ readMs: 250 });
  try { await assert.rejects(client.read(), (error) =>
    error.code === 'malformed' && error.message.includes('schema_version')); }
  finally { client.dispose(); delete globalThis.window; }
});

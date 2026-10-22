import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/client.ts', import.meta.url)), formats: ['es'], fileName: 'client' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createHostClient } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const tick = () => new Promise((resolve) => setImmediate(resolve));
const transcript = { conversation_id: 'fixture', standing_agent_id: 'agent', head_id: 'head', generation: 0, messages: [] };

test('simultaneous UI diagnostics stay below the host lane bound', async () => {
  const sent = [];
  let receive;
  const transport = {
    state: () => ({ state: 'host', post: () => {} }),
    subscribe: (fn) => { receive = fn; return () => {}; },
    send: (envelope) => { sent.push(envelope); return { ok: true }; },
  };
  const client = createHostClient({ transport, timeoutMs: 1000 });
  const pending = Array.from({ length: 8 }, () => client.loadTranscript(null));
  await tick();
  assert.equal(sent.length, 2, 'only two direct reads may enter the native lane together');
  for (let index = 0; index < 8; index += 1) {
    receive({ kind: 'reply', schema_version: sent[index].schema_version,
      correlation_id: sent[index].correlation_id, payload: transcript });
    await tick();
    assert.equal(sent.length, Math.min(8, index + 3));
  }
  assert.equal((await Promise.all(pending)).length, 8);
});

test('starting-model read progresses while another foreground read remains active', async () => {
  const sent = [];
  let receive;
  const transport = {
    state: () => ({ state: 'host', post: () => {} }),
    subscribe: (fn) => { receive = fn; return () => {}; },
    send: (envelope) => { sent.push(envelope); return { ok: true }; },
  };
  const client = createHostClient({ transport, timeoutMs: 1000 });
  const first = client.loadTranscript(null);
  const second = client.loadTranscript(null);
  const startingModel = client.conversationModelDefaultRead();
  await tick();
  assert.equal(sent.length, 2);
  const reply = (index, payload) => receive({ kind: 'reply', schema_version: sent[index].schema_version,
    correlation_id: sent[index].correlation_id, payload });
  reply(0, transcript);
  await tick();
  assert.equal(sent.length, 3, 'one-shot default read gets the free foreground slot');
  assert.equal(sent[2].payload.action, 'read_default');
  reply(2, { model_default: { principal_id: 'fixture', route_model: null, revision: 0, source: 'none' } });
  assert.equal((await startingModel).principal_id, 'fixture');
  reply(1, transcript);
  await Promise.all([first, second]);
});

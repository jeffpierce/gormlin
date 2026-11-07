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
  reply(2, { model_default: { route_model: null, revision: 0, source: 'none' } });
  assert.equal((await startingModel).revision, 0);
  reply(1, transcript);
  await Promise.all([first, second]);
});

const hostClient = () => {
  const sent = [];
  let receive;
  const transport = {
    state: () => ({ state: 'host', post: () => {} }),
    subscribe: (fn) => { receive = fn; return () => {}; },
    send: (envelope) => { sent.push(envelope); return { ok: true }; },
  };
  return { sent, reply: (i, payload) => receive({ kind: 'reply', schema_version: sent[i].schema_version, correlation_id: sent[i].correlation_id, payload }),
    make: (timeoutMs) => createHostClient({ transport, timeoutMs }) };
};

test('a read burst past the queue bound is parked and answered, never refused', async () => {
  const host = hostClient();
  const client = host.make(5000);
  const pending = Array.from({ length: 80 }, () => client.loadTranscript(null));
  await tick();
  assert.equal(host.sent.length, 2, 'the native lane bound is unchanged');
  for (let index = 0; index < 80; index += 1) {
    host.reply(index, transcript);
    await tick();
  }
  assert.equal((await Promise.all(pending)).length, 80, 'every read of the burst resolves');
});

test('a read parked past its bound fails as the UI being busy, not as a host failure', async () => {
  const host = hostClient();
  const client = host.make(150);
  const outcomes = await Promise.allSettled(Array.from({ length: 40 }, () => client.loadTranscript(null)));
  const busy = outcomes.filter((o) => o.status === 'rejected' && o.reason.code === 'ERR-ADMISSION-QUEUE-FULL');
  assert.equal(busy.length, 6, 'the six reads past 2 in flight + 32 waiting were parked, then refused as busy');
  assert.match(busy[0].reason.message, /The interface was busy/);
});

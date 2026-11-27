import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Gate finding 1 on 751fbd85f (embed round 2): an omitted deadline still armed a
// 2_147_000_000 ms timer that rejected with reply-timeout. Palace recall and
// semantic search/embed arm no timer at all; a delayed fake host proves they
// outlive a deadline that fails every other request, and disconnect still ends them.
const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/client.ts', import.meta.url)), formats: ['es'], fileName: 'client' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createHostClient } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

const PALACE = ['gormlin.palace.recall.query.v1', 'gormlin.palace.semantic.search.v1', 'gormlin.palace.semantic.embed.v1'];

// A host that answers only when told to, after any delay the test chooses.
const delayedHost = (timeoutMs) => {
  const sent = [];
  let receive;
  let connectionChanged;
  const transport = {
    state: () => ({ state: 'host', post: () => {} }),
    subscribe: (fn) => { receive = fn; return () => {}; },
    subscribeConnection: (fn) => { connectionChanged = fn; return () => {}; },
    send: (envelope) => { sent.push(envelope); return { ok: true }; },
  };
  const client = createHostClient(timeoutMs === undefined ? { transport } : { transport, timeoutMs });
  return { client, sent,
    reply: (envelope, payload) => receive({ kind: 'reply', schema_version: envelope.schema_version, correlation_id: envelope.correlation_id, payload }),
    disconnect: () => connectionChanged({ epoch: 1, phase: 'closed', cause: 'Socket closed.' }) };
};

const palaceCalls = (client) => [
  client.palaceRecallSingle({ database: 'main', query: 'q' }),
  client.palaceRecallMany({ databases: ['main'], query: 'q' }),
  client.palaceSemanticSearch({ database: 'main', text: 'q' }),
  client.palaceSemanticEmbed({ command_id: 'embed-1', database: 'main', memory_id: 1 }),
];
const settledState = (promise) => Promise.race([promise.then(() => 'resolved', () => 'rejected'), sleep(0).then(() => 'pending')]);

test('Palace recall and semantic calls outlive a client deadline that fails every other request', async () => {
  const host = delayedHost(20);
  const calls = palaceCalls(host.client);
  const control = host.client.loadTranscript(null).then(() => 'resolved', (cause) => cause.code);
  await sleep(120); // six times the client deadline
  assert.equal(await control, 'reply-timeout', 'the fixture does fire a deadline on an ordinary request');
  for (const call of calls) assert.equal(await settledState(call), 'pending', 'a Palace call was cut off by a reply timer');
  const palaceSent = host.sent.filter((envelope) => PALACE.includes(envelope.schema_version));
  assert.equal(palaceSent.length, 4);
  palaceSent.forEach((envelope, index) => host.reply(envelope, { index }));
  assert.deepEqual((await Promise.all(calls)).map((reply) => reply.index), [0, 1, 2, 3]);
});

test('with no deadline anywhere, no timer is armed, not even a huge default', async () => {
  const armed = [];
  const real = globalThis.setTimeout;
  globalThis.setTimeout = (fn, ms, ...rest) => { armed.push(ms); return real(fn, ms, ...rest); };
  let host;
  let calls;
  let transcript;
  try {
    host = delayedHost(undefined);
    calls = palaceCalls(host.client);
    transcript = host.client.loadTranscript(null);
  } finally {
    globalThis.setTimeout = real;
  }
  assert.deepEqual(armed, [], `timers armed: ${armed.join(', ')}`);
  host.sent.forEach((envelope) => host.reply(envelope, envelope.schema_version === 'gormlin.transcript.load.v1'
    ? { conversation_id: 'c', standing_agent_id: 'a', head_id: 'h', generation: 0, messages: [] } : {}));
  await Promise.all([...calls, transcript]);
});

test('a waiting Palace call still ends when the connection closes', async () => {
  const host = delayedHost(undefined);
  const calls = palaceCalls(host.client);
  host.disconnect();
  for (const call of calls) await assert.rejects(call, (cause) => cause.code === 'disconnected');
});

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
// The lane bound is exported by readAdmission.ts; the client test below sends one more than that.
const lane = 24;

test('simultaneous reads below the lane bound are all sent at once', async () => {
  const host = hostClient();
  const client = host.make(1000);
  const pending = Array.from({ length: 8 }, () => client.loadTranscript(null));
  await tick();
  assert.equal(host.sent.length, 8, 'no read waits for another read');
  for (let index = 0; index < 8; index += 1) host.reply(index, transcript);
  assert.equal((await Promise.all(pending)).length, 8);
});

test('a one-shot default read is sent while other foreground reads are outstanding', async () => {
  const host = hostClient();
  const client = host.make(1000);
  const first = client.loadTranscript(null);
  const second = client.loadTranscript(null);
  const startingModel = client.conversationModelDefaultRead();
  await tick();
  assert.equal(host.sent.length, 3, 'all three went out at once');
  assert.equal(host.sent[2].payload.action, 'read_default');
  host.reply(2, { model_default: { route_model: null, revision: 0, source: 'none' } });
  assert.equal((await startingModel).revision, 0);
  host.reply(0, transcript); host.reply(1, transcript);
  await Promise.all([first, second]);
});

test('a read burst past the lane bound waits for a slot in its own lane and is then answered', async () => {
  const host = hostClient();
  const client = host.make(5000);
  const pending = Array.from({ length: 80 }, () => client.loadTranscript(null));
  await tick();
  assert.equal(host.sent.length, lane, 'only the lane bound is in flight');
  for (let index = 0; index < 80; index += 1) {
    host.reply(index, transcript);
    await tick();
    assert.equal(host.sent.length, Math.min(80, lane + index + 1), 'each answered read frees one slot');
  }
  assert.equal((await Promise.all(pending)).length, 80, 'every read of the burst resolves');
});

test('a read still waiting for a slot when its deadline passes fails as a timeout and is never sent', async () => {
  const host = hostClient();
  const client = host.make(150);
  const outcomes = await Promise.allSettled(Array.from({ length: 40 }, () => client.loadTranscript(null)));
  const transcripts = host.sent.filter((e) => e.schema_version === 'gormlin.transcript.load.v1');
  assert.equal(transcripts.length, lane, 'the 16 reads past the lane bound were never dispatched');
  assert.ok(outcomes.every((o) => o.status === 'rejected' && o.reason.code === 'reply-timeout'));
  assert.ok(outcomes.every((o) => o.reason.code !== 'ERR-ADMISSION-QUEUE-FULL'), 'the page no longer invents a queue-full refusal');
});
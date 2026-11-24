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

const hostClient = (submit = () => ({ ok: true })) => {
  const sent = [];
  let receive;
  let connectionChanged;
  const transport = {
    state: () => ({ state: 'host', post: () => {} }),
    subscribe: (fn) => { receive = fn; return () => {}; },
    subscribeConnection: (fn) => { connectionChanged = fn; return () => {}; },
    send: (envelope) => { sent.push(envelope); return submit(envelope); },
  };
  return { sent, reply: (i, payload) => receive({ kind: 'reply', schema_version: sent[i].schema_version, correlation_id: sent[i].correlation_id, payload }),
    accepted: (i, payload) => receive({ kind: 'event', schema_version: 'gormlin.message.accepted.v1', correlation_id: sent[i].correlation_id, payload }),
    disconnect: () => connectionChanged({ epoch: 0, phase: 'closed', cause: 'Socket closed.' }),
    make: (timeoutMs) => createHostClient({ transport, timeoutMs }) };
};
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

test('a read burst is sent immediately and each reply settles its own read', async () => {
  const host = hostClient();
  const client = host.make(5000);
  const pending = Array.from({ length: 80 }, () => client.loadTranscript(null));
  assert.equal(host.sent.length, pending.length);
  for (let index = pending.length - 1; index >= 0; index -= 1) {
    host.reply(index, { ...transcript, conversation_id: `fixture-${index}` });
  }
  assert.deepEqual((await Promise.all(pending)).map((reply) => reply.conversation_id),
    pending.map((_, index) => `fixture-${index}`));
});

test('an unanswered read still respects its reply deadline', async () => {
  const host = hostClient();
  const client = host.make(150);
  const outcomes = await Promise.allSettled(Array.from({ length: 40 }, () => client.loadTranscript(null)));
  const transcripts = host.sent.filter((e) => e.schema_version === 'gormlin.transcript.load.v1');
  assert.equal(transcripts.length, outcomes.length);
  assert.ok(outcomes.every((o) => o.status === 'rejected' && o.reason.code === 'reply-timeout' && o.reason.delivery === 'uncertain'));
});


const sendMessage = (client) => client.request('command', 'gormlin.message.send.v1',
  { command_id: 'command', message_id: 'message' }, ['gormlin.message.accepted.v1'], 0);

test('pending send requires exact acceptance identity and returns the host operation', async () => {
  const host = hostClient();
  const client = host.make(1000);
  const mismatched = sendMessage(client);
  const accepted = sendMessage(client);
  assert.equal(host.sent.length, 2, 'both commands were submitted immediately');
  host.accepted(0, { command_id: 'other-command', message_id: 'message', operation_id: 'wrong' });
  await assert.rejects(mismatched, { code: 'malformed-reply', delivery: 'uncertain' });
  host.accepted(1, { command_id: 'command', message_id: 'message', operation_id: 'host-operation' });
  assert.equal((await accepted).operation_id, 'host-operation');
});

test('a definite send refusal and a disconnect during submission return distinct delivery states', async () => {
  const unsent = hostClient(() => ({ ok: false, code: 'channel-error', delivery: 'unsent', cause: 'Socket not open.' }));
  await assert.rejects(sendMessage(unsent.make(1000)), { code: 'channel-error', delivery: 'unsent' });
  const dropped = hostClient(() => {
    dropped.disconnect();
    return { ok: true };
  });
  await assert.rejects(sendMessage(dropped.make(1000)), { code: 'disconnected', delivery: 'uncertain' });
});

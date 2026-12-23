import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({
  configFile: false, logLevel: 'silent',
  build: { write: false, minify: false, lib: {
    entry: fileURLToPath(new URL('../src/bridge/client.ts', import.meta.url)),
    formats: ['es'], fileName: 'bridge-client',
  } },
});
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { createHostClient } = await import(
  'data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const mutation = {
  command_id: 'agent-new-command', operation_id: 'agent-new-operation',
  trace_id: 'agent-new-trace', receipt_id: 'agent-new-receipt',
  action: 'agent-new', catalog_revision: 9,
  standing_route: { standing_route_id: 'route', route_key: 'agent:prime:main', route_revision: 1,
    target: { conversation_id: 'main', standing_agent_id: 'agent:prime:main', head_id: 'head', generation: 0 } },
  conversation: { conversation_id: 'agent-conversation', standing_agent_id: 'agent:demo', head_id: 'agent-head', generation: 0 },
  attachment: null,
};

function fakeTransport(replySchema = 'gormlin.conversation.agent_new.v1') {
  const listeners = new Set();
  const sent = [];
  return {
    sent,
    send(env) {
      sent.push(env);
      queueMicrotask(() => listeners.forEach((listener) => listener({
        kind: 'reply', schema_version: replySchema, correlation_id: env.correlation_id, payload: mutation,
      })));
      return { ok: true };
    },
    subscribe(listener) { listeners.add(listener); return () => listeners.delete(listener); },
    state() { return { state: 'host', post() {} }; },
  };
}

test('agent conversation reply settles through the real client parser', async () => {
  const transport = fakeTransport();
  const client = createHostClient({ transport, timeoutMs: 250 });
  const reply = await client.agentConversationNew({
    standing_agent_id: 'agent:demo', title: 'Demo',
  });
  assert.equal(reply.action, 'agent-new');
  assert.equal(transport.sent[0].schema_version, 'gormlin.conversation.agent_new.v1');
  assert.equal(transport.sent[0].payload.standing_agent_id, 'agent:demo');
});

test('a new chat request carries the chat it was started from', async () => {
  const transport = fakeTransport('gormlin.conversation.new.v1');
  const client = createHostClient({ transport, timeoutMs: 250 });
  await client.conversationNew({ from_conversation_id: 'assistant-chat' });
  assert.equal(transport.sent[0].schema_version, 'gormlin.conversation.new.v1');
  assert.equal(transport.sent[0].payload.from_conversation_id, 'assistant-chat');
  assert.ok(transport.sent[0].payload.command_id);
});

test('unexpected agent conversation reply schema is rejected instead of timing out', async () => {
  const client = createHostClient({ transport: fakeTransport('gormlin.config.read.v1'), timeoutMs: 250 });
  await assert.rejects(
    client.agentConversationNew({ standing_agent_id: 'agent:demo' }),
    (error) => error.code === 'unexpected-reply' && error.schema_version === 'gormlin.config.read.v1',
  );
});

test('an unregistered correlated reply fails immediately instead of waiting for the request deadline', async () => {
  const client = createHostClient({ transport: fakeTransport('gormlin.unregistered.reply.v1'), timeoutMs: 250 });
  await assert.rejects(
    client.agentConversationNew({ standing_agent_id: 'agent:demo' }),
    (error) => error.code === 'unexpected-reply' && error.schema_version === 'gormlin.unregistered.reply.v1',
  );
});

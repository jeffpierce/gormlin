import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { Script } from 'node:vm';

// Evaluate the adjacent C string literals passed to CEF's context->eval.
const source = readFileSync(new URL('./shim_shell_render.c', import.meta.url), 'utf8');
const literals = source.match(/bootstrap = SHIM_UTF16_LITERAL\(\s*((?:"(?:[^"\\]|\\.)*"\s*)+)\);/);
assert.ok(literals, 'missing static CEF shell bootstrap');
const script = new Script(literals[1].match(/"(?:[^"\\]|\\.)*"/g).map((literal) => JSON.parse(literal)).join(''));

function shellContext() {
  const posted = [];
  const errors = [];
  let parses = 0;
  const window = { __gormlinNativePost: (data) => posted.push(data) };
  script.runInNewContext({
    window,
    console: { error: (error) => errors.push(error) },
    JSON: { parse(data) { parses++; return JSON.parse(data); } },
  });
  return {
    channel: window.gormlinHost,
    deliver: window.__gormlinDeliver,
    posted,
    errors,
    parseCount: () => parses,
  };
}

const readySchema = 'gormlin.host.ready.v1';
function wire(kind, schema_version, correlation_id, payload = {}) {
  return JSON.stringify({ kind, payload: { schema_version, correlation_id, payload } });
}

test('CEF shell replays only the latest bounded Ready to its first message listener', () => {
  const early = wire('event', readySchema, 'early', { chat_only: true });
  const full = wire('event', readySchema, 'full');
  const stream = wire('event', 'gormlin.message.stream.v1', 'stream');
  const reply = wire('reply', readySchema, 'wrong-kind');
  const request = wire('query', readySchema, 'wrong-kind');
  const shell = shellContext();

  shell.deliver(early);
  shell.deliver(stream);
  shell.deliver(reply);
  shell.deliver(request);
  shell.deliver(wire('event', readySchema, 'wrong-payload', null));
  shell.deliver('{"kind":"event","payload":');
  const parseCount = shell.parseCount();
  shell.deliver(wire('event', readySchema, 'oversize', { label: 'x'.repeat(8 * 1024 * 1024) }));
  assert.equal(shell.parseCount(), parseCount);

  const received = [];
  shell.channel.addEventListener('other', () => assert.fail('unexpected listener'));
  shell.channel.addEventListener('message', null);
  shell.channel.addEventListener('message', ({ data }) => received.push(data));
  assert.deepEqual(received, [early]);
  shell.deliver(full);
  assert.deepEqual(received, [early, full]);
  assert.equal(shell.parseCount(), parseCount);

  const nextShell = shellContext();
  nextShell.deliver(early);
  nextShell.deliver(full);
  const first = [];
  const second = [];
  const failure = new Error('listener failure');
  nextShell.channel.addEventListener('message', ({ data }) => {
    first.push(data);
    if (data === full) {
      nextShell.channel.addEventListener('message', (event) => second.push(event.data));
    }
    throw failure;
  });
  assert.deepEqual(first, [full]);
  assert.deepEqual(second, []);
  nextShell.deliver(stream);
  nextShell.deliver(reply);
  assert.deepEqual(first, [full, stream, reply]);
  assert.deepEqual(second, [stream, reply]);
  assert.deepEqual(nextShell.errors, [failure, failure, failure]);
  nextShell.channel.postMessage(request);
  assert.deepEqual(nextShell.posted, [request]);

  const reloaded = shellContext();
  const afterReload = [];
  reloaded.channel.addEventListener('message', ({ data }) => afterReload.push(data));
  assert.deepEqual(afterReload, []);
});

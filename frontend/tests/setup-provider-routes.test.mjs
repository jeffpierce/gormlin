/*
 * Question 1's decision, against a mocked host.
 *
 * This is the regression an earlier rejection earned: "onboarding has no route for
 * Anthropic subscription which is literally the main route here." Every route's
 * found and not-found row is asserted here, and the discovery rows travel through
 * the real gormlin.credential-discovery.v1 parser on the way in, so a wire shape
 * the page cannot actually read fails this test rather than the person's first run.
 */
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/setupRender.tsx', import.meta.url)), formats: ['es'], fileName: 'setup' } },
  esbuild: { jsx: 'automatic' } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { PROVIDER_ROUTES, PROVIDER_ROUTE_CHOICES, credentialDiscoveryRequests, providerRoute, renderRouteRow, routeScreen } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const observed_at = '2026-09-22T20:00:00.000Z';
/** One mocked host read, decoded by the real parser so a bad row fails here. */
const read = async (sources) => {
  const client = credentialDiscoveryRequests(async () => ({
    schema_version: 'gormlin.credential-discovery.v1', observed_at, sources }));
  return (await client.readCredentialDiscovery()).sources;
};
const env = (provider, name, state) => ({ source_id: `env:${provider}:${name}`, provider, kind: 'env', label: name, state, env_name: name });
const exe = (kind, label, state, endpoint) => ({ source_id: `native:anthropic:${kind}`, provider: 'anthropic', kind, label, state,
  ...(endpoint === undefined ? {} : { endpoint, provenance: 'known-location' }) });
const signIn = (state) => ({ source_id: 'file:anthropic:claude-signin', provider: 'anthropic', kind: 'claude-signin-file', label: 'Claude Code sign-in', state });
const codex = (state, endpoint) => ({ source_id: 'native:codex:executable', provider: 'codex', kind: 'codex-executable', label: 'Codex', state,
  ...(endpoint === undefined ? {} : { endpoint, provenance: 'known-location' }) });
const ollama = (state, cause) => ({ source_id: 'endpoint:ollama:local', provider: 'ollama', kind: 'ollama-local', label: 'Ollama', state,
  endpoint: 'http://127.0.0.1:11434', ...(cause === undefined ? {} : { cause_type: cause }) });
const screenFor = async (id, sources) => routeScreen(providerRoute(id), await read(sources));

test('the dropdown is the ruled route list, in the ruled order', () => {
  // The Ollama on this computer is one choice, "Ollama" (the project lead's 2026-11-10 ruling): its signed-in cloud relay
  // is enrolled with it on the same account, so the dropdown does not offer it as a second account.
  assert.deepEqual(PROVIDER_ROUTE_CHOICES.map((route) => route.id),
    ['claude-subscription', 'claude-api', 'openai-chatgpt', 'openai-codex', 'openai-api', 'gemini-api', 'ollama-cloud', 'ollama-local']);
  assert.deepEqual(PROVIDER_ROUTE_CHOICES.map((route) => route.label),
    ['Claude subscription', 'Claude API', 'Sign in with ChatGPT', 'OpenAI Codex', 'OpenAI API', 'Gemini API', 'Ollama Cloud', 'Ollama']);
  // The signed-in route stays in the full list, in its place, so accounts made with it before still read.
  assert.deepEqual(PROVIDER_ROUTES.map((route) => route.id),
    ['claude-subscription', 'claude-api', 'openai-chatgpt', 'openai-codex', 'openai-api', 'gemini-api', 'ollama-cloud', 'ollama-signed-in', 'ollama-local']);
  assert.equal(providerRoute('ollama-signed-in').label, 'Ollama Cloud (signed in)');
  // Key guidance is mandatory wherever a paste field can appear, and meaningless where none can.
  for (const route of PROVIDER_ROUTES) {
    assert.equal(route.enrollment === 'pasted-key', route.keyGuidance !== undefined, route.id);
    assert.equal(route.enrollment === 'pasted-key', route.apiKeyProvider !== undefined, route.id);
  }
});

test('Claude subscription: a found sign-in record continues', async () => {
  const screen = await screenFor('claude-subscription', [signIn('found'), exe('node-executable', 'Node.js', 'found', 'C:\\node.exe')]);
  assert.equal(screen.line, 'Claude sign-in found');
  assert.equal(screen.state.kind, 'healthy');
  assert.deepEqual([...screen.controls], ['continue']);
  assert.equal(screen.pasteKey, false);
  assert.equal(screen.source.kind, 'claude-signin-file');
});

test('Claude subscription: the chain offers only the step the host observed the means for', async () => {
  const node = exe('node-executable', 'Node.js', 'found', 'C:\\node.exe');
  // CLI present: sign in. The project lead's 12:49 ruling - no setup-token field, ever.
  const withCLI = await screenFor('claude-subscription', [signIn('absent'), node,
    exe('npm-executable', 'npm', 'found', 'C:\\npm.cmd'), exe('claude-executable', 'Claude Code CLI', 'found', 'C:\\claude.cmd')]);
  assert.equal(withCLI.line, 'Claude sign-in not found');
  assert.deepEqual([...withCLI.controls], ['sign-in', 'check-again']);
  assert.equal(withCLI.pasteKey, false);
  // CLI absent, npm present: offer the install.
  const withNpm = await screenFor('claude-subscription', [signIn('absent'), node,
    exe('npm-executable', 'npm', 'found', 'C:\\npm.cmd'), exe('claude-executable', 'Claude Code CLI', 'absent')]);
  assert.deepEqual([...withNpm.controls], ['install', 'check-again']);
  // npm absent: no install is offered at all, and the row names the thing to go and get.
  const noNpm = await screenFor('claude-subscription', [signIn('absent'), exe('node-executable', 'Node.js', 'absent'),
    exe('npm-executable', 'npm', 'absent'), exe('claude-executable', 'Claude Code CLI', 'absent')]);
  assert.equal(noNpm.line, "Node.js isn't installed");
  assert.deepEqual([...noNpm.controls], ['check-again']);
  assert.equal(noNpm.link.url, 'https://nodejs.org');
  // A search that could not run keeps its own cause and is never an assumed absent.
  const unchecked = await screenFor('claude-subscription', [signIn('absent'), node,
    exe('npm-executable', 'npm', 'found', 'C:\\npm.cmd'),
    { ...exe('claude-executable', 'Claude Code CLI', 'not-checked'), cause_type: 'observation-unavailable' }]);
  assert.equal(unchecked.state.kind, 'failed');
  assert.equal(unchecked.cause, 'Could not observe');
  assert.deepEqual([...unchecked.controls], ['check-again']);
  const unreadable = await screenFor('claude-subscription', [
    { ...signIn('not-checked'), cause_type: 'observation-unavailable' }, node,
    exe('npm-executable', 'npm', 'found', 'C:\\npm.cmd'),
    exe('claude-executable', 'Claude Code CLI', 'found', 'C:\\claude.cmd'),
  ]);
  assert.equal(unreadable.line, 'Claude sign-in');
  assert.equal(unreadable.state.kind, 'failed');
  assert.equal(unreadable.cause, 'Could not observe');
  assert.deepEqual([...unreadable.controls], ['check-again']);
});

test('key routes: a found key continues, a missing one asks - with guidance', async () => {
  for (const [id, provider, name] of [['claude-api', 'anthropic', 'ANTHROPIC_API_KEY'],
    ['openai-api', 'openai', 'OPENAI_API_KEY'], ['gemini-api', 'gemini', 'GEMINI_API_KEY']]) {
    const found = await screenFor(id, [env(provider, name, 'found')]);
    assert.equal(found.line, 'Key found in your environment', id);
    assert.equal(found.pasteKey, false, id);
    assert.deepEqual([...found.controls], ['continue'], id);
    const missing = await screenFor(id, [env(provider, name, 'absent')]);
    assert.equal(missing.pasteKey, true, id);
    assert.ok(missing.controls.includes('verify-key'), id);
    assert.equal(providerRoute(id).keyGuidance !== undefined, true, id);
    // No screen names the variable it looked for.
    assert.equal(missing.line.includes(name), false, id);
  }
});

test('Codex offers the OS picker; Ollama offers a link and another look', async () => {
  const found = await screenFor('openai-codex', [codex('found', 'C:\\codex.exe')]);
  assert.equal(found.line, 'Codex found');
  assert.deepEqual([...found.controls], ['continue']);
  const missing = await screenFor('openai-codex', [codex('absent')]);
  assert.equal(missing.line, 'Codex not found');
  assert.deepEqual([...missing.controls], ['install', 'choose-file', 'check-again']);
  const running = await screenFor('ollama-local', [ollama('found')]);
  assert.equal(running.line, 'Ollama is running');
  assert.deepEqual([...running.controls], ['continue']);
  const down = await screenFor('ollama-local', [ollama('unreachable', 'endpoint-unreachable')]);
  assert.equal(down.line, "Ollama isn't running");
  assert.equal(down.cause, 'Endpoint not reachable');
  assert.deepEqual([...down.controls], ['check-again']);
});

test('no rendered row names an env var, a path, or an endpoint', async () => {
  const everything = [signIn('absent'), exe('node-executable', 'Node.js', 'found', 'C:\\Program Files\\nodejs\\node.exe'),
    exe('npm-executable', 'npm', 'found', 'C:\\Users\\me\\AppData\\Roaming\\npm\\npm.cmd'),
    exe('claude-executable', 'Claude Code CLI', 'absent'), env('anthropic', 'ANTHROPIC_API_KEY', 'absent'),
    env('openai', 'OPENAI_API_KEY', 'absent'), env('gemini', 'GEMINI_API_KEY', 'absent'),
    codex('absent'), ollama('unreachable', 'endpoint-unreachable')];
  const sources = await read(everything);
  for (const id of ['claude-subscription', 'claude-api', 'openai-codex', 'openai-api', 'gemini-api', 'ollama-local']) {
    const markup = renderRouteRow(id, sources);
    for (const needle of ['ANTHROPIC_API_KEY', 'OPENAI_API_KEY', 'GEMINI_API_KEY', 'node.exe', 'npm.cmd', '127.0.0.1', '11434']) {
      assert.equal(markup.includes(needle), false, `${id} names ${needle}`);
    }
  }
});

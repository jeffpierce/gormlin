/*
 * Admin add account, route -> control, through the form.
 *
 * Jeff rejected r82's onboarding for asking people to read a source table instead
 * of answering a question, and Admin's add-account form had the same shape plus a
 * payer defect: its paste fallback cast the DISCOVERY provider straight into an
 * api-key provider, so "Claude" with nothing discoverable offered a field that
 * enrolled a subscription-only person onto the metered 'anthropic' API account.
 * Both are asserted here: the form asks Jeff's question from the shared route
 * list, and the Claude subscription route can no longer resolve to an api-key
 * provider in any state of its chain.
 *
 * The rows travel through the real gormlin.credential-discovery.v1 parser on the
 * way in, and the row/control decision is the real routeScreen, so a wire shape
 * the page cannot read fails here rather than on the person's first run.
 */
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, lib: { formats: ['es'], fileName: 'admin-add-account',
    entry: fileURLToPath(new URL('./fixtures/adminAddAccountRender.tsx', import.meta.url)) } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const {
  INSTALL_COMMAND_LINE, PROVIDER_ROUTES, buttonsIn, controllerFor, credentialDiscoveryRequests,
  providerChoiceForRoute, providerRoute, renderAddAccountForm, routeKeyProvider, routeScreen,
} = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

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
const node = exe('node-executable', 'Node.js', 'found', 'C:\\Program Files\\nodejs\\node.exe');
const npm = (state) => exe('npm-executable', 'npm', state, state === 'found' ? 'C:\\Users\\me\\AppData\\Roaming\\npm\\npm.cmd' : undefined);
const cli = (state) => exe('claude-executable', 'Claude Code CLI', state, state === 'found' ? 'C:\\Users\\me\\AppData\\Roaming\\npm\\claude.cmd' : undefined);

const form = async (probe) => renderAddAccountForm({ ...probe, sources: await read(probe.sources) });

/** The four states of Jeff's 12:49 Claude subscription chain, as the host reports them. */
const SUBSCRIPTION_CHAIN = {
  'signed in': [signIn('found'), node, npm('found'), cli('found')],
  'not signed in, CLI present': [signIn('absent'), node, npm('found'), cli('found')],
  'CLI absent, npm present': [signIn('absent'), node, npm('found'), cli('absent')],
  'npm absent': [signIn('absent'), exe('node-executable', 'Node.js', 'absent'), npm('absent'), cli('absent')],
};

test('the form asks Jeff\'s question once, from the shared route list, in his order', async () => {
  const markup = await form({ routeId: 'claude-subscription', sources: [signIn('found')] });
  assert.ok(markup.includes('>Provider</label>'), markup);
  for (const route of PROVIDER_ROUTES) {
    assert.ok(markup.includes(`value="${route.id}"`), `${route.id} is not offered`);
    assert.ok(markup.includes(`>${route.label}</option>`), `${route.label} is not offered`);
  }
  // The order on screen is the list's order, not a re-sort.
  const offered = [...markup.matchAll(/<option value="([^"]+)"/g)].map((match) => match[1]);
  assert.deepEqual(offered, PROVIDER_ROUTES.map((route) => route.id));
  // One chooser: the segmented radio control this replaced is gone.
  assert.equal(markup.includes('type="radio"'), false, markup);
  assert.equal(markup.includes('Found on this machine'), false, markup);
});

test('THE DEFECT: the Claude subscription route never resolves to an api-key provider', async () => {
  for (const [state, sources] of Object.entries(SUBSCRIPTION_CHAIN)) {
    const rows = await read(sources);
    const route = providerRoute('claude-subscription');
    const screen = routeScreen(route, rows);
    // The old code was `provider.discoveryProvider as APIKeyProvider` - 'anthropic',
    // the METERED API account. A route that declares no api-key provider now gets none.
    assert.equal(routeKeyProvider(route, screen), undefined, state);
    assert.equal(screen.pasteKey, false, state);
    const markup = renderAddAccountForm({ routeId: 'claude-subscription', sources: rows });
    assert.equal(markup.includes('type="password"'), false, `${state} offered a paste field`);
    assert.equal(/api key|API key/.test(markup), false, `${state} named an API key`);
  }
  // It still enrolls as the same ProviderChoice Admin already named accounts after.
  assert.equal(providerChoiceForRoute(providerRoute('claude-subscription')).label, 'Claude');
  // Only the routes that declare a paste field can reach one, and only their own provider.
  for (const route of PROVIDER_ROUTES) {
    const absent = routeScreen(route, await read([env(route.discoveryProvider, (route.envNames ?? ['NONE'])[0], 'absent'),
      signIn('absent'), npm('absent'), cli('absent'), codex('absent'), ollama('unreachable', 'endpoint-unreachable')]));
    assert.equal(routeKeyProvider(route, absent), route.enrollment === 'pasted-key' ? route.apiKeyProvider : undefined, route.id);
  }
});

test('Claude subscription: each chain state offers only the control the host observed the means for', async () => {
  const signedIn = await form({ routeId: 'claude-subscription', sources: SUBSCRIPTION_CHAIN['signed in'] });
  assert.ok(signedIn.includes('Claude sign-in found'), signedIn);
  assert.deepEqual(buttonsIn(signedIn), ['Connect', 'Cancel']);

  const notSignedIn = await form({ routeId: 'claude-subscription', sources: SUBSCRIPTION_CHAIN['not signed in, CLI present'] });
  assert.ok(notSignedIn.includes('Claude sign-in not found'), notSignedIn);
  assert.deepEqual(buttonsIn(notSignedIn), ['Sign in', 'Check again', 'Connect', 'Cancel']);

  const installable = await form({ routeId: 'claude-subscription', sources: SUBSCRIPTION_CHAIN['CLI absent, npm present'] });
  assert.deepEqual(buttonsIn(installable), ['Install Claude Code', 'Check again', 'Connect', 'Cancel']);

  // No npm: no install is offered at all, and the row names the one thing to go and get.
  const noNpm = await form({ routeId: 'claude-subscription', sources: SUBSCRIPTION_CHAIN['npm absent'] });
  assert.ok(noNpm.includes('Node.js isn&#x27;t installed'), noNpm);
  assert.deepEqual(buttonsIn(noNpm), ['Check again', 'Connect', 'Cancel']);
  assert.ok(noNpm.includes('href="https://nodejs.org"'), noNpm);
});

test('a prerequisite the host could not observe keeps its own cause and is never an assumed absent', async () => {
  const markup = await form({ routeId: 'claude-subscription', sources: [signIn('absent'), node, npm('found'),
    { ...cli('not-checked'), cause_type: 'observation-unavailable' }] });
  assert.ok(markup.includes('Could not observe'), markup);
  assert.ok(markup.includes('setup__row--unknown'), markup);
  assert.deepEqual(buttonsIn(markup), ['Check again', 'Connect', 'Cancel']);
});

test('the install consent panel shows the exact command line, and the route cannot change under it', async () => {
  const markup = await form({ routeId: 'claude-subscription', panel: 'install',
    sources: SUBSCRIPTION_CHAIN['CLI absent, npm present'] });
  assert.equal(INSTALL_COMMAND_LINE, 'npm install -g @anthropic-ai/claude-code');
  assert.ok(markup.includes(`<code>${INSTALL_COMMAND_LINE}</code>`), markup);
  assert.ok(markup.includes('This is exactly what runs:'), markup);
  assert.ok(markup.includes('aria-label="Install Claude Code"'), markup);
  // The provider dropdown is locked while a consented command is prepared.
  assert.ok(/<select[^>]*disabled=""/.test(markup), markup);
  // The control that opened the panel is not still sitting behind it.
  assert.deepEqual(buttonsIn(markup), ['Run the install', 'Back', 'Connect', 'Cancel']);
});

test('a key route asks for a key only when the host found none - always with its guidance', async () => {
  for (const [id, provider, name, label, looksLike] of [
    ['claude-api', 'anthropic', 'ANTHROPIC_API_KEY', 'Claude API key', 'sk-ant-…'],
    ['openai-api', 'openai', 'OPENAI_API_KEY', 'OpenAI API key', 'sk-…'],
    ['gemini-api', 'gemini', 'GEMINI_API_KEY', 'Gemini API key', 'AIza…']]) {
    const found = await form({ routeId: id, sources: [env(provider, name, 'found')] });
    assert.ok(found.includes('Key found in your environment'), id);
    assert.equal(found.includes('type="password"'), false, `${id} asked for a key it already had`);

    const missing = await form({ routeId: id, sources: [env(provider, name, 'absent')] });
    assert.ok(missing.includes('type="password"'), id);
    assert.ok(missing.includes(`>${label}</label>`), `${id} label: ${missing}`);
    // Mandatory wherever the field appears: where to get it, the link, the shape.
    assert.ok(missing.includes('Get a key from'), id);
    assert.ok(missing.includes('Open key page'), id);
    assert.ok(missing.includes(`<code>${looksLike}</code>`), `${id} shape: ${missing}`);
    assert.ok(buttonsIn(missing).includes('Verify'), id);
    // The screen never names the variable it looked for.
    assert.equal(missing.includes(name), false, `${id} named ${name}`);
  }
});

test('Codex is pointed at through the OS picker; Ollama gets a link and another look', async () => {
  const found = await form({ routeId: 'openai-codex', sources: [codex('found', 'C:\\codex.exe')] });
  assert.ok(found.includes('Codex found'), found);
  assert.deepEqual(buttonsIn(found), ['Connect', 'Cancel']);

  const missing = await form({ routeId: 'openai-codex', sources: [codex('absent')] });
  assert.deepEqual(buttonsIn(missing), ['Choose a different file', 'Check again', 'Connect', 'Cancel']);
  assert.equal(missing.includes('type="text"'), false, 'a path was typeable');
  const refused = await form({ routeId: 'openai-codex', sources: [codex('absent')], filePickError: 'Not authorized' });
  assert.ok(refused.includes('Not authorized'), refused);

  const down = await form({ routeId: 'ollama-local', sources: [ollama('unreachable', 'endpoint-unreachable')] });
  assert.ok(down.includes('Ollama isn&#x27;t running'), down);
  assert.ok(down.includes('Endpoint not reachable'), down);
  assert.ok(down.includes('href="https://ollama.com/download"'), down);
  assert.deepEqual(buttonsIn(down), ['Check again', 'Connect', 'Cancel']);
});

test('models stay a tick list here, because an Admin account may have several', async () => {
  const models = [{ id: 'claude-opus-4', display_name: 'Claude Opus 4' }, { id: 'claude-sonnet-4' },
    { id: 'legacy-1', display_name: 'Legacy', unavailable_reason: 'chat_capability_unproven' }];
  const sources = await read([signIn('found')]);
  const two = renderAddAccountForm({ routeId: 'claude-subscription', sources, models, ticked: ['claude-opus-4', 'claude-sonnet-4'] });
  assert.equal([...two.matchAll(/type="checkbox"/g)].length, 3, two);
  assert.equal([...two.matchAll(/type="checkbox" checked=""/g)].length, 2, two);
  // No display name: the id is the label, never a blank row.
  assert.ok(two.includes('<strong>claude-sonnet-4</strong>'), two);
  // An unusable row keeps the provider's own reason and cannot be ticked.
  assert.ok(two.includes('chat support unconfirmed'), two);
  assert.ok(/type="checkbox" disabled=""/.test(two), two);
  assert.equal(/<button type="submit"[^>]*disabled=""/.test(two), false, 'Connect was refused with two ticks');

  // Nothing ticked: there is no model to enrol with, so Connect is not offered as live.
  const none = renderAddAccountForm({ routeId: 'claude-subscription', sources, models });
  assert.ok(/<button type="submit"[^>]*disabled=""/.test(none), none);
  // Ticking only an unusable row is not a tick.
  const bad = renderAddAccountForm({ routeId: 'claude-subscription', sources, models, ticked: ['legacy-1'] });
  assert.ok(/<button type="submit"[^>]*disabled=""/.test(bad), bad);
});

test('a listing the host could not make is one row with its own cause word', async () => {
  const markup = renderAddAccountForm({ routeId: 'openai-codex', sources: await read([codex('found', 'C:\\codex.exe')]),
    models: [], modelsFailure: 'Not supported' });
  assert.ok(markup.includes('No OpenAI Codex model list'), markup);
  assert.ok(markup.includes('Not supported'), markup);
  // A refusal is a state word, not a sentence about what a control will not do.
  assert.equal(/will not|cannot be|isn&#x27;t able|is unable/i.test(markup), false, markup);
});

test('no rendered add-account screen names an env var, a path, or an endpoint', async () => {
  const everything = [signIn('absent'), node, npm('found'), cli('absent'),
    env('anthropic', 'ANTHROPIC_API_KEY', 'absent'), env('anthropic', 'CLAUDE_CODE_OAUTH_TOKEN', 'found'),
    env('openai', 'OPENAI_API_KEY', 'absent'), env('gemini', 'GEMINI_API_KEY', 'absent'),
    codex('absent'), ollama('unreachable', 'endpoint-unreachable')];
  const sources = await read(everything);
  for (const route of PROVIDER_ROUTES) {
    const markup = renderAddAccountForm({ routeId: route.id, sources });
    for (const needle of ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN', 'OPENAI_API_KEY', 'GEMINI_API_KEY',
      'node.exe', 'npm.cmd', '127.0.0.1', '11434', 'nodejs\\node']) {
      assert.equal(markup.includes(needle), false, `${route.id} names ${needle}`);
    }
  }
  // A found subscription variable is not the Claude API route's key: that route
  // still reports its own absent key rather than borrowing the other one.
  const apiScreen = controllerFor({ routeId: 'claude-api', sources });
  assert.equal(apiScreen.screen.source, undefined);
  assert.equal(apiScreen.screen.pasteKey, true);
});

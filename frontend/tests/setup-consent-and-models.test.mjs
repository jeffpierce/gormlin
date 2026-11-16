/*
 * The consent panel and question 2, rendered.
 *
 * Consent is a request field, not a UI
 * convention: the host compares the echoed line against what it would actually run
 * and refuses a mismatch with policy-hold. So the thing worth asserting is that the
 * panel renders that exact string, character for character, and that the family
 * refuses to send a consent that is anything else.
 *
 * Question 2 is asserted against a mocked host's own model list, decoded by the
 * real gormlin.source-models.v1 parser: the options are the provider's models, the
 * first is the selected one, and nobody types an id.
 */
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const entry = (path) => fileURLToPath(new URL(path, import.meta.url));
const load = async (path, name) => {
  const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
    build: { write: false, minify: false, lib: { entry: entry(path), formats: ['es'], fileName: name } } });
  const outputs = Array.isArray(built) ? built : [built];
  const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
};

const render = await load('./fixtures/setupRender.tsx', 'setup');
const setupFamily = await load('../src/bridge/claudeCodeSetupClient.ts', 'claude-code');
const schemas = await load('../src/bridge/schemas.ts', 'schemas');
const { INSTALL_COMMAND_LINE, renderConsentPanel, renderModelFailure, renderModelQuestion,
  sourceModelsCauseText, sourceModelsRequests } = render;

const noop = () => undefined;
const panel = (overrides = {}) => renderConsentPanel({ title: 'Install Claude Code',
  commandLine: INSTALL_COMMAND_LINE, busy: false, runLabel: 'Run the install',
  onRun: noop, onCancel: noop, ...overrides });

/*
 * A real host route timed out because its schema was never registered as
 * inbound on the page, and the page silently dropped every reply. Both setup
 * schemas are asserted against the actually bundled table so that cannot recur on
 * the two routes a first run depends on.
 */
test('both Claude Code setup schemas are registered inbound, for replies and events', () => {
  for (const schema of ['gormlin.claude-code.install.v1', 'gormlin.claude-code.signin.v1']) {
    for (const kind of ['reply', 'event']) {
      const parsed = schemas.parseInbound({ kind, schema_version: schema, correlation_id: 'c', payload: {} });
      assert.equal('ok' in parsed, false, `${kind} ${schema}: ${JSON.stringify(parsed)}`);
    }
  }
  const unknown = schemas.parseInbound({ kind: 'reply', schema_version: 'gormlin.not-a-schema.v1', correlation_id: 'c', payload: {} });
  assert.equal(unknown.reason, 'unknown-schema-version');
});

test('the account route enrollment reply reaches the pending Add account request', () => {
  const schema = 'gormlin.provider.route-enroll.v2';
  const reply = { kind: 'reply', schema_version: schema, correlation_id: 'enroll-1', payload: {} };
  assert.equal(schemas.parseInbound(reply).reason, 'unknown-schema-version');
  const parsed = schemas.parseInbound(reply, [schema]);
  assert.equal('ok' in parsed, false, JSON.stringify(parsed));
  assert.equal(parsed.schema_version, schema);
  assert.equal(parsed.correlation_id, 'enroll-1');
  assert.equal(schemas.parseInbound(reply, ['gormlin.different.v1']).reason, 'unknown-schema-version');
  assert.equal(schemas.parseInbound({ ...reply, kind: 'event' }, [schema]).reason, 'unknown-schema-version');
});

test('the consent panel shows the exact command line that will run', () => {
  assert.equal(INSTALL_COMMAND_LINE, 'npm install -g @anthropic-ai/claude-code');
  const markup = panel();
  assert.ok(markup.includes('<code>npm install -g @anthropic-ai/claude-code</code>'), markup);
  assert.ok(markup.includes('This is exactly what runs:'));
  assert.ok(markup.includes('Run the install'));

});

test('a progress event only reaches the caller for its own command, and one with no command identity never does', async () => {
  const seen = [];
  let emit = () => undefined;
  const reply = { schema_version: 'gormlin.claude-code.install.v1', command_id: 'mine', state: 'done',
    command_line: INSTALL_COMMAND_LINE, exit_code: 0, claude_found: true, duration_ms: 12,
    claude_path: 'C:\\claude.cmd', observed_at: '2026-09-22T20:00:00.000Z' };
  const family = setupFamily.claudeCodeSetupRequests(async () => { emit(); return reply; },
    (listener) => { emit = () => {
      listener({ schema_version: 'gormlin.claude-code.install.v1', correlation_id: 'x',
        payload: { ...reply, state: 'running', claude_found: false } });
      listener({ schema_version: 'gormlin.claude-code.install.v1', correlation_id: 'x',
        payload: { ...reply, command_id: 'someone-else', state: 'running' } });
      listener({ schema_version: 'gormlin.claude-code.install.v1', correlation_id: 'x', payload: { nonsense: true } });
      listener({ schema_version: 'gormlin.other.v1', correlation_id: 'x', payload: { ...reply, state: 'running' } });
    }; return () => { emit = () => undefined; }; });
  const observed = await family.installClaudeCode({ command_id: 'mine', consented_command_line: INSTALL_COMMAND_LINE },
    (record) => seen.push(record.state));
  assert.deepEqual(seen, ['running']);
  assert.equal(observed.state, 'done');
  assert.equal(observed.claude_found, true);
});

test('question 2 lists the models the mocked host returned, first one selected', async () => {
  const models = [{ id: 'claude-opus-4', display_name: 'Claude Opus 4' }, { id: 'claude-sonnet-4' },
    { id: 'legacy-1', display_name: 'Legacy', unavailable_reason: 'chat_capability_unproven' }];
  const client = sourceModelsRequests(async () => ({ schema_version: 'gormlin.source-models.v1',
    command_id: 'c1', source_id: 'file:anthropic:claude-signin', observed_at: '2026-09-22T20:00:00.000Z',
    models, inventory_observed: true }));
  const reply = await client.listSourceModels({ command_id: 'c1', source_id: 'file:anthropic:claude-signin',
    provider: 'anthropic', kind: 'claude-signin-file' });
  const markup = renderModelQuestion('claude-subscription', reply.models, reply.models[0].id);
  assert.ok(markup.includes('Which model do you want to start with?'));
  assert.ok(markup.includes('<option value="claude-opus-4" selected="">Claude Opus 4</option>'), markup);
  // No display name: the id is the label, never a blank row.
  assert.ok(markup.includes('<option value="claude-sonnet-4">claude-sonnet-4</option>'), markup);
  // Rows the provider marks unavailable for chat are not offered as a starting model.
  assert.equal(markup.includes('legacy-1'), false, markup);
  assert.equal(markup.includes('chat support unconfirmed'), false, markup);
  // Nothing to type: no text input anywhere on the screen.
  assert.equal(markup.includes('<input'), false, markup);
});

/*
 * A local Ollama's first-listed model had a window smaller than Gormlin's own first request, and first run
 * preselected it: the new chat's meter opened at ~229.9%. The host now answers, per listed model, whether the
 * conversation "Open Gormlin" opens fits; the step preselects the first that is not too small, keeps the others
 * selectable and marked, never marks a model whose window is unknown, and preselects nothing when none fits.
 */
test('question 2 preselects the first model a new conversation fits, and nothing when none fits', async () => {
  const { modelChoices, preferredChoice } = render;
  const models = [{ id: 'tiny:1b' }, { id: 'mystery:7b' }, { id: 'roomy:8b' }];
  const row = (id, extra) => ({ vendor_model_id: id, window_tokens: 0, usable_tokens: 0, start_tokens: 9400, forces_compaction: false, ...extra });
  const windows = [row('tiny:1b', { window_tokens: 4096, usable_tokens: 4096, forces_compaction: true }),
    row('mystery:7b', { unknown: 'route_inventory_stale' }), row('roomy:8b', { window_tokens: 40960, usable_tokens: 32768 })];
  const client = sourceModelsRequests(async (_kind, _schema, payload) => {
    assert.equal(payload.start_windows, true);
    return { schema_version: 'gormlin.source-models.v1', command_id: 'c3', source_id: 'account:a1', account_id: 'a1',
      observed_at: '2026-11-15T12:00:00.000Z', models, inventory_observed: true, start_windows: windows };
  });
  const reply = await client.listSourceModels({ command_id: 'c3', account_id: 'a1', route_instance_id: 'r1', start_windows: true });
  const choices = modelChoices(reply.models, reply.start_windows);
  // Unknown is not a failure: the unknown model is the first one not too small.
  assert.equal(preferredChoice(choices), 'mystery:7b');
  assert.equal(preferredChoice(modelChoices(reply.models)), 'tiny:1b', 'with no answer the first listed model stays the default');
  const markup = renderModelQuestion('ollama-local', reply.models, preferredChoice(choices), reply.start_windows);
  assert.ok(markup.includes('<option value="tiny:1b">tiny:1b (window too small)</option>'), markup);
  assert.ok(markup.includes('<option value="mystery:7b" selected="">mystery:7b</option>'), markup);
  assert.ok(markup.includes('<option value="roomy:8b">roomy:8b</option>'), markup);
  assert.equal(markup.includes('None of these models'), false, markup);
  const tooSmall = windows.map((window) => ({ ...window, unknown: undefined, window_tokens: 4096, usable_tokens: 4096, forces_compaction: true }));
  const none = modelChoices(reply.models, tooSmall);
  assert.equal(preferredChoice(none), '');
  const noneMarkup = renderModelQuestion('ollama-local', reply.models, '', tooSmall);
  assert.ok(noneMarkup.includes('None of these models can hold a new conversation without summarising it first.'), noneMarkup);
  // Nothing is selected, and every model can still be chosen.
  assert.ok(noneMarkup.includes('<option value="" disabled="" selected="">Choose a model</option>'), noneMarkup);
  assert.ok(noneMarkup.includes('<option value="roomy:8b">roomy:8b (window too small)</option>'), noneMarkup);
});

test('a listing the host could not make is one state row with its cause word', () => {
  const markup = renderModelFailure('openai-codex', 'Not supported');
  assert.ok(markup.includes('No OpenAI Codex model list'), markup);
  assert.ok(markup.includes('Not supported'), markup);
  assert.equal(markup.includes('<select'), false, markup);
  // A refusal is a state word, not a sentence about what a control will not do.
  assert.equal(/will not|cannot be|isn't able/i.test(markup), false, markup);
});

/*
 * Admin and question 2 both showed "No OpenAI Codex model list - Not supported",
 * because source-models refused the codex-executable kind outright. The arm now asks
 * the program itself (codex arm). These two
 * cases are the page half of that: the real catalog this machine returned decodes and
 * renders as picks, and the one failure a person can act on carries the fix.
 */
test('question 2 renders the Codex catalog this machine returned, default first', async () => {
  // MEASURED 2026-09-22 against codex-cli 0.155.0-alpha.16 on the project lead's machine:
  // codex app-server model/list, one page, seven visible rows, gpt-6-astra default.
  const models = [
    { id: 'gpt-6-astra', display_name: 'GPT-6-Astra' }, { id: 'gpt-6-sol', display_name: 'GPT-6-Sol' },
    { id: 'gpt-6-luna', display_name: 'GPT-6-Luna' }, { id: 'gpt-5.6-sol', display_name: 'GPT-5.6-Sol' },
    { id: 'gpt-5.6-terra', display_name: 'GPT-5.6-Terra' }, { id: 'gpt-5.6-luna', display_name: 'GPT-5.6-Luna' },
    { id: 'gpt-5.5', display_name: 'GPT-5.5' },
  ];
  const client = sourceModelsRequests(async () => ({ schema_version: 'gormlin.source-models.v1',
    command_id: 'c2', source_id: 'native:codex:executable', observed_at: '2026-09-22T21:49:52.000Z',
    models, inventory_observed: true }));
  const reply = await client.listSourceModels({ command_id: 'c2', source_id: 'native:codex:executable',
    provider: 'codex', kind: 'codex-executable' });
  assert.equal(reply.inventory_observed, true);
  assert.equal(reply.cause_type, undefined);
  const markup = renderModelQuestion('openai-codex', reply.models, reply.models[0].id);
  assert.ok(markup.includes('<option value="gpt-6-astra" selected="">GPT-6-Astra</option>'), markup);
  assert.ok(markup.includes('<option value="gpt-5.5">GPT-5.5</option>'), markup);
  assert.equal(markup.includes('No OpenAI Codex model list'), false, markup);
  // Nobody types a model id, here least of all: these came from the program itself.
  assert.equal(markup.includes('<input'), false, markup);
});

test('a Codex listing with no sign-in renders the command that fixes it', () => {
  const generic = sourceModelsCauseText('credential-absent');
  const codex = sourceModelsCauseText('credential-absent', 'codex-executable');
  assert.equal(generic, 'Credential not available');
  assert.ok(codex.includes('codex login'), codex);
  const markup = renderModelFailure('openai-codex', codex);
  assert.ok(markup.includes('No OpenAI Codex model list'), markup);
  assert.ok(markup.includes('codex login'), markup);
  // Every other Codex cause keeps the generic word: the page asserts no reason
  // the host did not report.
  assert.equal(sourceModelsCauseText('unsupported', 'codex-executable'), 'Not supported');
  assert.equal(sourceModelsCauseText('inventory-invalid', 'codex-executable'), 'Model list invalid');
  assert.equal(sourceModelsCauseText(undefined, 'codex-executable'), undefined);
});

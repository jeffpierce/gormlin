/*
 * The consent panel and question 2, rendered.
 *
 * Consent in contracts/catalog/claude-code-setup.v1.md is a request field, not a UI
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
const setupFamily = await load('../src/bridge/claudeCodeSetupRequests.ts', 'claude-code');
const schemas = await load('../src/bridge/schemas.ts', 'schemas');
const { INSTALL_COMMAND_LINE, renderConsentPanel, renderModelFailure, renderModelQuestion,
  sourceModelsCauseText, sourceModelsRequests } = render;

const noop = () => undefined;
const panel = (overrides = {}) => renderConsentPanel({ title: 'Install Claude Code',
  commandLine: INSTALL_COMMAND_LINE, busy: false, runLabel: 'Run the install',
  onRun: noop, onCancel: noop, ...overrides });

/*
 * r54/r55: a real host route timed out because its schema was never registered as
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

test('the install refuses to send a consent that is not the contract literal', async () => {
  let sent = 0;
  const family = setupFamily.claudeCodeSetupRequests(async () => { sent += 1; return {}; }, () => () => undefined);
  for (const line of ['', 'npm install -g @anthropic-ai/claude-code ', 'npm i -g @anthropic-ai/claude-code', 'rm -rf /']) {
    await assert.rejects(family.installClaudeCode({ command_id: 'c', consented_command_line: line }), /exact command line/);
  }
  assert.equal(sent, 0);
});

test('a progress event only reaches the caller for its own command, and a malformed one never does', async () => {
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
  // Provider inventory candidates stay selectable without an eligibility suffix.
  assert.ok(markup.includes('<option value="legacy-1">Legacy</option>'), markup);
  assert.equal(markup.includes('chat support unconfirmed'), false, markup);
  // Nothing to type: no text input anywhere on the screen.
  assert.equal(markup.includes('<input'), false, markup);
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
 * r85: Admin and question 2 both showed "No OpenAI Codex model list - Not supported",
 * because source-models refused the codex-executable kind outright. The arm now asks
 * the program itself (contracts/catalog/source-models.v1.md, codex arm). These two
 * cases are the page half of that: the real catalog this machine returned decodes and
 * renders as picks, and the one failure a person can act on carries the fix.
 */
test('question 2 renders the Codex catalog this machine returned, default first', async () => {
  // MEASURED 2026-09-22 against codex-cli 0.155.0-alpha.16 on Jeff's machine:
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

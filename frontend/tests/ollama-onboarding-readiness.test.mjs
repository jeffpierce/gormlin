import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { Socket } from 'node:net';
import { build } from 'vite';

// This in-memory witness must never reach a socket, including loopback.
Socket.prototype.connect = function () { throw new Error('network denied by setup witness'); };
globalThis.fetch = async () => { throw new Error('network denied by setup witness'); };

const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/ollamaSetupRender.tsx', import.meta.url)), formats: ['es'], fileName: 'ollama-setup' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { OllamaSetupOwner, onboardingLocalRequests, ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady, renderOllamaSetup } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const withHostIdentity = (client) => Object.assign(client, { hostState: () => 'host', lastReady: () => ({ endpoint: { principal_id: 'test-principal', endpoint_id: 'test-endpoint', host_id: 'test-host' } }), subscribeHostReady: () => () => {} });

const state = (overrides = {}) => ({ platform: 'linux', endpoint_scope: 'local', install_state: 'missing', daemon_state: 'unreachable',
  embedding_state: 'pending', configured_model: 'qwen3-embedding:0.6b', install_available: true,
  install_effects: ['Install only for this user.'], ...overrides });
const controller = (setupState, operation, endpoint = 'http://127.0.0.1:11434') => ({ reply: { setup_state: setupState,
  config_revision: 1, endpoint, ...(operation ? { operation } : {}) },
  reading: false, starting: false, cancelling: false, error: '', version: 1, jobs: [], jobsLoading: false, jobsError: '',
  read() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {}, retryJobPersistence() {} });

test('absent Ollama presents user-scoped install consent and the vector-storage requirement', () => {
  const observed = state();
  assert.equal(ollamaSetupAction(observed), 'install');
  const markup = renderOllamaSetup(controller(observed));
  assert.match(markup, /A model listing does not test that capability\./);
  assert.match(markup, /Configured Ollama server:/);
  assert.match(markup, /Allow Gormlin to install Ollama and pull this embedding model\?/);
  assert.match(markup, /Install Ollama and pull model/);
});

test('an installed but offline local daemon offers start, not installation or readiness', () => {
  const observed = state({ install_state: 'installed', daemon_state: 'unreachable' });
  assert.equal(ollamaSetupAction(observed), 'start');
  assert.equal(ollamaSetupReady(observed), false);
});

test('reachable Ollama with the embedding missing offers a pull; a verified present model is ready', () => {
  const missing = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  assert.equal(ollamaSetupAction(missing), 'pull');
  const ready = { ...missing, embedding_state: 'present', digest: 'sha256:verified' };
  assert.equal(ollamaSetupAction(ready), undefined);
  assert.equal(ollamaSetupReady(ready), true);
  assert.equal(ollamaSetupReady({ ...ready, digest: undefined }), false);
});

test('external or unsupported install targets never receive a local-install action', () => {
  assert.equal(ollamaSetupAction(state({ endpoint_scope: 'external' })), undefined);
  assert.equal(ollamaSetupAction(state({ install_state: 'unsupported' })), undefined);
  assert.equal(ollamaSetupContinueLabel(ollamaSetupAction(state())), 'Decline and continue');
  assert.equal(ollamaSetupContinueLabel(undefined), 'Continue');
});

test('a failed setup remains visible as a failure with its bounded cause', () => {
  const operation = { operation_id: 'setup-1', kind: 'embedding_setup', status: 'failed', cause: 'endpoint_unavailable',
    model: 'qwen3-embedding:0.6b', endpoint: 'http://127.0.0.1:11434', config_revision: 1, observed_at: '2026-10-20T00:00:00Z' };
  const markup = renderOllamaSetup(controller(state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' }), operation));
  assert.match(markup, /Embedding setup failed/);
  assert.match(markup, /The configured Ollama server did not respond/);
});

test('unsupported staging location tells the operator how to proceed', () => {
  const operation = { operation_id: 'setup-location', kind: 'embedding_setup', status: 'failed', cause: 'install_staging_unsupported',
    model: 'embed', endpoint: 'http://fixture.invalid', config_revision: 1, observed_at: 'fixture', completed: 0, total: 0 };
  const markup = renderOllamaSetup(controller(state(), operation));
  assert.match(markup, /network path or a redirected directory/);
  assert.match(markup, /Choose a local temporary folder and check again/);
});


test('reachable daemon wins over a missing local executable', () => {
  const observed = state({ install_state: 'missing', daemon_state: 'reachable', embedding_state: 'missing' });
  assert.equal(ollamaSetupAction(observed), 'pull');
  const markup = renderOllamaSetup(controller(observed));
  assert.match(markup, /Pull embedding model/);
  assert.doesNotMatch(markup, /Install Ollama and pull model/);
});

test('remote rows do not offer pull or claim local readiness', () => {
  const observed = state({ daemon_state: 'reachable', embedding_state: 'remote', cause: 'embedding_remote', digest: 'sha256:remote' });
  assert.equal(ollamaSetupAction(observed), undefined);
  assert.equal(ollamaSetupReady(observed), false);
  const markup = renderOllamaSetup(controller(observed, undefined, 'https://example.invalid'));
  assert.match(markup, /routed remotely/);
  assert.match(markup, /https:\/\/example\.invalid/);
  assert.doesNotMatch(markup, /Pull embedding model|Local model digest verified/);
});

test('a listed model reports inventory evidence without claiming embedding capability', () => {
  const observed = state({ daemon_state: 'reachable', embedding_state: 'present', digest: 'sha256:fixture' });
  const markup = renderOllamaSetup(controller(observed));
  assert.match(markup, /server lists the model with a digest/);
  assert.match(markup, /embedding capability has not been tested/);
  assert.doesNotMatch(markup, /Local model digest verified|embedding model are ready/);
});

test('consent payload carries the rendered action and comparison-only target', async () => {
  const calls = [];
  const request = async (kind, schema, payload) => { calls.push({ kind, schema, payload }); return {}; };
  const client = onboardingLocalRequests(request);
  const consent = { setup_action: 'pull', expected_config_revision: 7, expected_endpoint: 'http://127.0.0.1:11434', expected_model: 'embed' };
  await client.startOllamaEmbeddingSetup('command-1', consent);
  assert.deepEqual(calls[0].payload, { action: 'install_and_pull_embedding', command_id: 'command-1', ...consent });
});

test('a start acts at once even when the shown observation is older than the host revision', async () => {
  const currentState = state({ install_state: 'missing', daemon_state: 'reachable', embedding_state: 'missing' });
  let snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7,
    endpoint: 'http://127.0.0.1:11434', inventory_observed: true, models: [], setup_state: currentState };
  const sent = []; const events = []; let release;
  const gate = new Promise((resolve) => { release = resolve; });
  const replied = { ...snapshot, config_revision: 8, operation: { operation_id: 'command-1', kind: 'embedding_setup', status: 'queued',
    model: currentState.configured_model, endpoint: snapshot.endpoint, config_revision: 8, observed_at: 'now', completed: 0, total: 0 } };
  const client = { readOllamaEmbeddingSetup: async () => snapshot, startOllamaEmbeddingSetup: async (...args) => { sent.push(args); await gate; return replied; },
    cancelOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }),
    acknowledgeOllamaSetupJob: async () => ({}), retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), (event) => events.push(event), () => 'command-1');
  const stop = owner.subscribe(() => {});
  const settled = () => new Promise((resolve) => setImmediate(resolve));
  await settled();
  // The host moved from revision 7 to 8 after this window read it, and nothing reread it: the panel still shows the
  // older revision. The click still acts (71c85930b): the host resolves the endpoint and model from its own
  // configuration, so nothing is held for a reread and no review step is asked for. The panel asks for exactly this
  // consent: { setup_action } from the control the person pressed (src/onboarding/OllamaSetupPanel.tsx:57).
  snapshot = { ...snapshot, config_revision: 8 };
  assert.equal(owner.snapshot().reply?.config_revision, 7, 'the panel is still showing the revision the host has left');
  assert.equal(owner.snapshot().reading, false, 'no read is in flight; the shown revision is simply older');
  const consent = { setup_action: 'pull' };
  const first = owner.start(consent);
  const second = owner.start(consent);
  release(); await first; await second; await settled();
  assert.equal(sent.length, 1, 'one press sends one start, and a second press while it is on its way sends nothing');
  assert.equal(sent[0][0], 'command-1');
  assert.deepEqual(sent[0][1], consent, 'the send carries the consent the press made, unchanged');
  assert.equal(owner.snapshot().error, '');
  assert.equal(owner.snapshot().reply?.operation?.status, 'queued', 'what the host answered is what is shown');
  assert.ok(events.some((event) => event.event === 'ollama.setup_start_sent' && event.operation_id === 'command-1' && event.fields?.action === 'pull'),
    'the start is logged with its action at the moment it is sent');
  stop();
});

test('a start acts at once while a setup read is in flight', async () => {
  const currentState = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const shown = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7,
    endpoint: 'http://127.0.0.1:11434', inventory_observed: true, models: [], setup_state: currentState };
  const replied = { ...shown, config_revision: 8, operation: { operation_id: 'command-1', kind: 'embedding_setup', status: 'queued',
    model: currentState.configured_model, endpoint: shown.endpoint, config_revision: 8, observed_at: 'now', completed: 0, total: 0 } };
  const sent = []; const events = []; let reads = 0;
  const never = () => new Promise(() => undefined);
  const client = { readOllamaEmbeddingSetup: async () => { reads += 1; return reads === 1 ? shown : never(); },
    startOllamaEmbeddingSetup: async (...args) => { sent.push(args); return replied; },
    cancelOllamaEmbeddingSetup: async () => shown, listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }),
    acknowledgeOllamaSetupJob: async () => ({}), retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), (event) => events.push(event), () => 'command-1');
  const stop = owner.subscribe(() => {});
  const settled = () => new Promise((resolve) => setImmediate(resolve));
  await settled();
  assert.equal(owner.snapshot().reply?.config_revision, 7, 'the panel shows what the last read answered');
  // A refresh the host has not answered yet holds nothing either (71c85930b removed the busy check from the click).
  owner.read(); await settled();
  assert.equal(owner.snapshot().reading, true, 'a setup read is in flight');
  const consent = { setup_action: 'pull' };
  await owner.start(consent); await settled();
  assert.equal(sent.length, 1, 'a read in flight does not hold the press');
  assert.equal(sent[0][0], 'command-1');
  assert.deepEqual(sent[0][1], consent);
  assert.equal(owner.snapshot().error, '');
  assert.equal(owner.snapshot().reply?.operation?.status, 'queued', 'what the host answered is what is shown');
  assert.ok(events.some((event) => event.event === 'ollama.setup_start_sent' && event.operation_id === 'command-1' && event.fields?.action === 'pull'));
  stop();
});

test('a failed changed setup stays visible with its plain cause, and the next attempt needs no review step', async () => {
  const currentState = state({ install_state: 'missing', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'changed-1', kind: 'embedding_setup', status: 'failed', cause: 'setup_changed',
    model: currentState.configured_model, endpoint: 'http://127.0.0.1:11434', config_revision: 1, observed_at: '2026-10-20T00:00:00Z' };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 1, endpoint: operation.endpoint,
    inventory_observed: true, models: [], setup_state: currentState, operation };
  let starts = 0; const events = [];
  const client = { readOllamaEmbeddingSetup: async () => snapshot, startOllamaEmbeddingSetup: async () => { starts += 1; return snapshot; },
    cancelOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }),
    acknowledgeOllamaSetupJob: async () => ({}), retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), (event) => events.push(event));
  const stop = owner.subscribe(() => {});
  const settled = () => new Promise((resolve) => setImmediate(resolve));
  await settled();
  const shown = () => renderOllamaSetup({ ...owner.snapshot(), read() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {} });
  assert.equal(owner.snapshot().error, '', 'a moved setup is not an error the person has to clear');
  assert.match(shown(), /Embedding setup failed/);
  assert.match(shown(), /Setup changed\. Review the current action\./);
  // The cause comes from the observation the host reports, so rereading does not lose it.
  owner.read(); await settled();
  assert.equal(owner.snapshot().error, '');
  assert.match(shown(), /Embedding setup failed/);
  assert.doesNotMatch(shown(), /Check again/);
  assert.ok(events.some((event) => event.event === 'ollama.setup_observed' && event.cause === 'setup_changed'));
  // The offered action is not gated behind a review: pressing it sends the start.
  assert.match(shown(), /Pull embedding model/);
  await owner.start({ setup_action: 'pull' });
  assert.equal(starts, 1, 'the offered action acts without a review step');
  stop();
});


test('a running setup offers only its cancel, and a completed observation offers nothing further to press', () => {
  const missing = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'setup-1', kind: 'embedding_setup', status: 'running', stage: 'pull',
    model: missing.configured_model, endpoint: 'http://127.0.0.1:11434', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const running = renderOllamaSetup(controller(missing, operation));
  const complete = renderOllamaSetup(controller({ ...missing, embedding_state: 'present', digest: 'sha256:fixture' }, { ...operation, status: 'succeeded' }));
  assert.equal((running.match(/<button\b/g) ?? []).length, 1, 'one control while running, so a second setup cannot be started');
  assert.match(running, /Cancel embedding setup/);
  assert.doesNotMatch(running, /Pull embedding model|Install Ollama and pull model/);
  assert.equal((complete.match(/<button\b/g) ?? []).length, 0, 'a ready setup has nothing left to press; it is read on push and on focus');
  assert.match(complete, /The configured server lists the model with a digest/);
  assert.doesNotMatch(complete, /Check again|Cancel embedding setup/);
});

test('each retained job and its cleanup are reviewed separately, and none stops a new consent', async () => {
  const current = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'op-1', kind: 'embedding_setup', status: 'interrupted', cause: 'outcome_unknown',
    model: 'old-model', endpoint: 'http://old.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7,
    endpoint: 'http://current.invalid', inventory_observed: true, models: [], setup_state: current, operation };
  const job = (id, extra = {}) => ({ job_id: id, operation_id: id, operation, setup_action: 'pull', job_state: 'interrupted',
    effect_phase: 'pull', effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: false,
    cancel_requested: false, archived: false, version: `version-${id}`, ...extra });
  let rows = [job('one'), job('two', { cleanup_unconfirmed: true })];
  let sent = 0; const acknowledgements = [];
  const client = { readOllamaEmbeddingSetup: async () => snapshot,
    listOllamaSetupJobs: async (cursor) => cursor ? { jobs: [rows[1]], total_exact: true } : { jobs: [rows[0]], next_cursor: 'page-2', total_exact: true },
    acknowledgeOllamaSetupJob: async (id, version) => { acknowledgements.push([id, version]); rows = rows.map((row) => row.job_id === id ? { ...row, effect_acknowledged: true } : row); return rows.find((row) => row.job_id === id); },
    startOllamaEmbeddingSetup: async () => { sent += 1; return snapshot; }, cancelOllamaEmbeddingSetup: async () => snapshot,
    retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}, () => 'new-command'); const stop = owner.subscribe(() => {});
  const settled = () => new Promise((resolve) => setImmediate(resolve)); await settled();
  const consent = { setup_action: 'pull', expected_config_revision: 7, expected_endpoint: snapshot.endpoint, expected_model: current.configured_model };
  await owner.start(consent); assert.equal(sent, 1, 'an earlier job that needs review does not stop a new consent');
  await owner.readJobs('page-2'); assert.equal(owner.snapshot().jobs.length, 2);
  await owner.acknowledgeJob(owner.snapshot().jobs[0]); await owner.readJobs('page-2');
  await owner.acknowledgeJob(owner.snapshot().jobs[1]); await owner.readJobs('page-2');
  assert.deepEqual(acknowledgements, [['one', 'version-one'], ['two', 'version-two']]);
  await owner.start(consent); assert.equal(sent, 2, 'unresolved cleanup does not stop a new consent'); stop();
});

test('a stale acknowledgement and unreadable configuration say so plainly, and unreadable configuration blocks setup', async () => {
  const operation = { operation_id: 'earlier', kind: 'embedding_setup', status: 'interrupted', cause: 'outcome_unknown',
    model: 'old-model', endpoint: 'http://old.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 0, endpoint: '', inventory_observed: false,
    models: [], configuration_error: 'config_unavailable', operation };
  const row = { job_id: 'job', operation_id: 'earlier', operation, setup_action: 'pull', job_state: 'interrupted',
    effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: false, version: 'old-version' };
  let sent = 0; let failList = false; const events = [];
  const client = { readOllamaEmbeddingSetup: async () => snapshot,
    listOllamaSetupJobs: async () => { if (failList) throw new Error('unavailable'); return { jobs: [row], total_exact: true }; },
    acknowledgeOllamaSetupJob: async () => { throw new Error('stale'); }, startOllamaEmbeddingSetup: async () => { sent += 1; return snapshot; },
    cancelOllamaEmbeddingSetup: async () => snapshot, retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), (event) => events.push(event)); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); await owner.acknowledgeJob(row);
  // The host refused the stale review: the person sees the plain outcome and the cause stays in the ui event log.
  assert.equal(owner.snapshot().jobsError, 'Could not mark this setup as reviewed.');
  assert.ok(events.some((event) => event.event === 'ollama.setup_job_acknowledge_failed' && event.cause === 'setup_reply_invalid' && event.fields?.job_id === 'job'));
  const markup = renderOllamaSetup({ ...owner.snapshot(), read() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {} });
  assert.match(markup, /Current embedding settings could not be read/); assert.match(markup, /http:\/\/old\.invalid/);
  // A job the host has archived offers no review action here; the Board owns archived jobs.
  const archived = renderOllamaSetup({ ...owner.snapshot(), jobs: [{ ...row, archived: true }], read() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {} });
  assert.match(archived, /http:\/\/old\.invalid/); assert.doesNotMatch(archived, /<button\b/);
  failList = true; await owner.readJobs(); assert.equal(owner.snapshot().jobsError, 'Setup history could not be read.');
  assert.ok(events.some((event) => event.event === 'ollama.setup_history_failed' && event.cause === 'setup_reply_invalid'));
  // Settings that cannot be read are what stops a start: nothing is sent, and the panel says why.
  await owner.start({ setup_action: 'pull' });
  assert.equal(sent, 0); stop();
});

test('saving an uncertain setup is an explicit versioned action that settles nothing else', async () => {
  const operation = { operation_id: 'op-save', kind: 'embedding_setup', status: 'interrupted', cause: 'persistence_unconfirmed',
    model: 'embed', endpoint: 'http://saved.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  let row = { job_id: 'job-save', operation_id: 'op-save', operation, setup_action: 'pull', job_state: 'interrupted',
    effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: true, blocks_current_action: true, version: 'version-1' };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 1, endpoint: operation.endpoint,
    inventory_observed: false, models: [], setup_state: state(), operation };
  let retries = 0; let effects = 0; let acknowledgements = 0; let fail = true; const events = [];
  const client = { readOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [row], total_exact: true }),
    retryOllamaSetupPersistence: async (id, version) => { retries += 1; assert.equal(id, 'job-save'); assert.equal(version, 'version-1');
      if (fail) throw new Error('stale'); row = { ...row, operation: { ...operation, cause: 'outcome_unknown' } }; return row; },
    acknowledgeOllamaSetupJob: async () => { acknowledgements += 1; return row; },
    startOllamaEmbeddingSetup: async () => { effects += 1; return snapshot; }, cancelOllamaEmbeddingSetup: async () => snapshot,
    subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), (event) => events.push(event)); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); assert.equal(retries, 0, 'nothing saves the status on its own');
  const markup = renderOllamaSetup({ ...owner.snapshot(), read() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {}, retryJobPersistence() {} });
  assert.match(markup, /Retry saving setup status/);
  await owner.retryJobPersistence(row);
  assert.equal(owner.snapshot().jobsError, 'Could not save the setup status.');
  assert.ok(events.some((event) => event.event === 'ollama.setup_job_save_status_failed' && event.cause === 'setup_reply_invalid' && event.fields?.job_id === 'job-save'));
  fail = false; await owner.retryJobPersistence(row);
  assert.equal(retries, 2, 'the save is versioned, and only this press repeats it'); assert.equal(effects, 0); assert.equal(acknowledgements, 0);
  assert.equal(owner.snapshot().jobsError, '');
  // The save settled nothing else: the effect is still unconfirmed in the rows the host returned.
  assert.equal(owner.snapshot().jobs[0].effect_acknowledged, false, 'saving the status does not acknowledge the effect');
  assert.equal(owner.snapshot().jobs[0].effect_state, 'unconfirmed'); stop();
});

test('cold process recovery is explicit, versioned, and never started automatically', async () => {
  const operation = { operation_id: 'prior-op', kind: 'embedding_setup', status: 'interrupted', cause: 'outcome_unknown',
    model: 'embed', endpoint: 'http://example.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const process = { resource_id: 'process-opaque', kind: 'process', state: 'unconfirmed', recovery_available: true };
  let row = { job_id: 'job', operation_id: 'prior-op', operation, setup_action: 'install', job_state: 'interrupted',
    effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: true, blocks_current_action: true,
    version: 'version-1', resources: [process, { resource_id: 'mount-opaque', kind: 'macos_mount', state: 'unconfirmed', recovery_available: false, recovery_unavailable_reason: 'unsupported_resource' }] };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 1, endpoint: operation.endpoint,
    inventory_observed: false, models: [], setup_state: state(), operation };
  const calls = []; let starts = 0; let acknowledgements = 0; const events = [];
  const client = { readOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [row], total_exact: true }),
    recoverOllamaSetupProcess: async (...args) => { calls.push(args); row = { ...row, version: 'version-2', resources: [{ ...process, recovery_available: false, recovery_state: 'unconfirmed' }, row.resources[1]] }; throw new Error('reply lost'); },
    startOllamaEmbeddingSetup: async () => { starts += 1; return snapshot; }, acknowledgeOllamaSetupJob: async () => { acknowledgements += 1; return row; },
    retryOllamaSetupPersistence: async () => row, cancelOllamaEmbeddingSetup: async () => snapshot, subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), (event) => events.push(event), () => 'recovery-command'); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); assert.equal(calls.length, 0, 'nothing recovers a process on its own');
  const oldRow = row; await owner.recoverJobProcess(oldRow, process);
  assert.deepEqual(calls, [['job', 'process-opaque', 'version-1', 'recovery-command']], 'the version of the row the person saw and one command id are sent');
  assert.equal(owner.snapshot().jobsError, 'Could not stop the setup process.');
  assert.ok(events.some((event) => event.event === 'ollama.setup_job_process_recovery_failed' && event.cause === 'setup_reply_invalid' && event.fields?.job_id === 'job'));
  assert.equal(starts, 0); assert.equal(acknowledgements, 0);
  // The host answered that the attempt happened and is unconfirmed, so the panel reports that and stops offering the stop.
  const setup = { ...owner.snapshot(), read() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {}, retryJobPersistence() {}, recoverJobProcess() {} };
  const pending = renderOllamaSetup(setup);
  assert.match(pending, /Something this setup started may still be running or left on disk/);
  assert.match(pending, /<strong>Setup process<\/strong>: may still exist/);
  assert.doesNotMatch(pending, /Stop setup process/);
  stop();
});

test('queued acceptance without inventory refreshes even if no state push arrives', async () => {
  const current = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const consent = { setup_action: 'pull', expected_config_revision: 7, expected_endpoint: 'http://fixture.invalid', expected_model: current.configured_model };
  const operation = { operation_id: 'queued-id', kind: 'embedding_setup', status: 'queued', model: consent.expected_model,
    endpoint: consent.expected_endpoint, config_revision: 7, observed_at: 'fixture', completed: 0, total: 0 };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7, endpoint: consent.expected_endpoint,
    inventory_observed: true, models: [], setup_state: current };
  let reads = 0; let starts = 0;
  const client = { readOllamaEmbeddingSetup: async () => { reads += 1; return { ...snapshot, ...(starts ? { operation } : {}) }; },
    listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }), startOllamaEmbeddingSetup: async () => {
      starts += 1; return { ...snapshot, inventory_observed: false, setup_state: undefined, operation };
    }, cancelOllamaEmbeddingSetup: async () => snapshot, subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}, () => 'queued-id'); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); assert.equal(reads, 1);
  await owner.start(consent); await new Promise((resolve) => setImmediate(resolve));
  assert.equal(starts, 1); assert.equal(reads, 2); assert.equal(owner.snapshot().reply?.setup_state, current); stop();
});

test('cancel acknowledgement without inventory refreshes even if no state push arrives', async () => {
  const current = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'cancel-id', kind: 'embedding_setup', status: 'running', model: current.configured_model,
    endpoint: 'http://fixture.invalid', config_revision: 7, observed_at: 'fixture', completed: 0, total: 0 };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7, endpoint: operation.endpoint,
    inventory_observed: true, models: [], setup_state: current, operation };
  let reads = 0; let cancels = 0;
  const client = { readOllamaEmbeddingSetup: async () => { reads += 1; return { ...snapshot, operation: cancels ? { ...operation, status: 'cancelled' } : operation }; },
    listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }), startOllamaEmbeddingSetup: async () => snapshot,
    cancelOllamaEmbeddingSetup: async () => { cancels += 1; return { ...snapshot, inventory_observed: false, setup_state: undefined, operation: { ...operation, cause: 'cancel_requested' } }; },
    subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}, () => 'cancel-command'); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); assert.equal(reads, 1);
  await owner.cancel(); await new Promise((resolve) => setImmediate(resolve));
  assert.equal(cancels, 1); assert.equal(reads, 2); assert.equal(owner.snapshot().reply?.operation?.status, 'cancelled'); stop();
});

test('setup and cancellation remain available when the optional ready endpoint is absent', async () => {
  const current = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'start-id', kind: 'embedding_setup', status: 'running', model: current.configured_model, endpoint: 'http://fixture.invalid', config_revision: 7 };
  let snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7, endpoint: operation.endpoint, models: [], setup_state: current };
  let starts = 0; let cancels = 0; const client = withHostIdentity({ readOllamaEmbeddingSetup: async () => snapshot,
    listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }), startOllamaEmbeddingSetup: async () => { starts++; snapshot = { ...snapshot, operation }; return snapshot; },
    cancelOllamaEmbeddingSetup: async () => { cancels++; return snapshot; }, subscribeEvents: () => () => {}, uiEvent: async () => {} });
  client.lastReady = () => ({}); const owner = new OllamaSetupOwner(client, () => {}, () => 'start-id'); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); await owner.start({ setup_action: 'pull', expected_config_revision: 7, expected_endpoint: operation.endpoint, expected_model: operation.model });
  await new Promise((resolve) => setImmediate(resolve)); await owner.cancel(); assert.equal(starts, 1); assert.equal(cancels, 1); stop();
});

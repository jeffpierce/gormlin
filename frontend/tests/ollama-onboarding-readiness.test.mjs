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
  reading: false, error: '', version: 1, jobs: [], jobsLoading: false, jobsError: '', recoveryReviewRequired: false,
  read() {}, review() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {}, retryJobPersistence() {} });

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

test('changed observation requires review before another action', async () => {
  const currentState = state({ install_state: 'missing', daemon_state: 'reachable', embedding_state: 'missing' });
  let snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 7,
    endpoint: 'http://127.0.0.1:11434', inventory_observed: true, models: [], setup_state: currentState };
  const sent = [];
  const client = { readOllamaEmbeddingSetup: async () => snapshot, startOllamaEmbeddingSetup: async (...args) => { sent.push(args); return snapshot; },
    cancelOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }),
    acknowledgeOllamaSetupJob: async () => ({}), retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}, () => 'command-1');
  const stop = owner.subscribe(() => {});
  const settled = () => new Promise((resolve) => setImmediate(resolve));
  await settled();
  const stale = { setup_action: 'pull', expected_config_revision: 7, expected_endpoint: snapshot.endpoint, expected_model: currentState.configured_model };
  snapshot = { ...snapshot, config_revision: 8 };
  owner.read(); await settled();
  await owner.start(stale);
  assert.equal(sent.length, 0);
  assert.match(owner.snapshot().error, /Check again/);
  owner.review(); await settled();
  const fresh = { ...stale, expected_config_revision: 8 };
  await owner.start(fresh);
  assert.equal(sent.length, 1);
  assert.deepEqual(sent[0][1], fresh);
  stop();
});

test('failed changed setup requires explicit check again, not just a background refresh', async () => {
  const currentState = state({ install_state: 'missing', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'changed-1', kind: 'embedding_setup', status: 'failed', cause: 'setup_changed',
    model: currentState.configured_model, endpoint: 'http://127.0.0.1:11434', config_revision: 1, observed_at: '2026-10-20T00:00:00Z' };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 1, endpoint: operation.endpoint,
    inventory_observed: true, models: [], setup_state: currentState, operation };
  const client = { readOllamaEmbeddingSetup: async () => snapshot, startOllamaEmbeddingSetup: async () => snapshot,
    cancelOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true }),
    acknowledgeOllamaSetupJob: async () => ({}), retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {});
  const stop = owner.subscribe(() => {});
  const settled = () => new Promise((resolve) => setImmediate(resolve));
  await settled();
  assert.match(owner.snapshot().error, /Check again/);
  owner.read(); await settled();
  assert.match(owner.snapshot().error, /Check again/);
  owner.review(); await settled();
  assert.equal(owner.snapshot().error, '');
  stop();
});


test('the primary control remains present as running changes to a completed observation', () => {
  const missing = state({ install_state: 'installed', daemon_state: 'reachable', embedding_state: 'missing' });
  const operation = { operation_id: 'setup-1', kind: 'embedding_setup', status: 'running', stage: 'pull',
    model: missing.configured_model, endpoint: 'http://127.0.0.1:11434', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const running = renderOllamaSetup(controller(missing, operation));
  const complete = renderOllamaSetup(controller({ ...missing, embedding_state: 'present', digest: 'sha256:fixture' }, { ...operation, status: 'succeeded' }));
  assert.equal((running.match(/<button\b/g) ?? []).length, 1);
  assert.equal((complete.match(/<button\b/g) ?? []).length, 1);
  assert.match(running, /Cancel embedding setup/);
  assert.match(complete, />Check again<\/button>/);
});

test('recovery reviews each retained job and cleanup separately before a new consent', async () => {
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
  await owner.start(consent); assert.equal(sent, 0);
  await owner.readJobs('page-2'); assert.equal(owner.snapshot().jobs.length, 2);
  await owner.acknowledgeJob(owner.snapshot().jobs[0]); await owner.readJobs('page-2');
  await owner.acknowledgeJob(owner.snapshot().jobs[1]); await owner.readJobs('page-2');
  assert.deepEqual(acknowledgements, [['one', 'version-one'], ['two', 'version-two']]);
  await owner.start(consent); assert.equal(sent, 0, 'acknowledgement must not clear cleanup');
  rows = rows.map((row) => ({ ...row, cleanup_unconfirmed: false, ...(row.job_id === 'two' ? { effect_acknowledged: false, blocks_current_action: false } : {}) }));
  owner.read(); await settled(); await owner.readJobs('page-2');
  await owner.start(consent); assert.equal(sent, 1, 'a host-qualified unrelated outcome does not block fresh consent'); stop();
});

test('stale acknowledgement and unavailable configuration stay visible and block setup', async () => {
  const operation = { operation_id: 'earlier', kind: 'embedding_setup', status: 'interrupted', cause: 'outcome_unknown',
    model: 'old-model', endpoint: 'http://old.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 0, endpoint: '', inventory_observed: false,
    models: [], configuration_error: 'config_unavailable', operation };
  const row = { job_id: 'job', operation_id: 'earlier', operation, setup_action: 'pull', job_state: 'interrupted',
    effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: false, version: 'old-version' };
  let sent = 0; let failList = false;
  const client = { readOllamaEmbeddingSetup: async () => snapshot,
    listOllamaSetupJobs: async () => { if (failList) throw new Error('unavailable'); return { jobs: [row], total_exact: true }; },
    acknowledgeOllamaSetupJob: async () => { throw new Error('stale'); }, startOllamaEmbeddingSetup: async () => { sent += 1; return snapshot; },
    cancelOllamaEmbeddingSetup: async () => snapshot, retryOllamaSetupPersistence: async () => ({}), subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); await owner.acknowledgeJob(row);
  assert.match(owner.snapshot().jobsError, /could not be confirmed/);
  assert.equal(owner.snapshot().recoveryReviewRequired, true);
  const markup = renderOllamaSetup({ ...owner.snapshot(), read() {}, review() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {} });
  assert.match(markup, /Current embedding settings could not be read/); assert.match(markup, /http:\/\/old\.invalid/);
  const archived = renderOllamaSetup({ ...owner.snapshot(), jobs: [{ ...row, archived: true }], read() {}, review() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {} });
  assert.match(archived, /Unarchive this job/); assert.doesNotMatch(archived, /I checked this result; acknowledge uncertainty/);
  failList = true; await owner.readJobs(); assert.match(owner.snapshot().jobsError, /history could not be confirmed/);
  await owner.start({ setup_action: 'pull', expected_config_revision: 7, expected_endpoint: 'http://current.invalid', expected_model: 'model' });
  assert.equal(sent, 0); stop();
});

test('saving an uncertain setup is an explicit versioned action, separate from effects and cleanup', async () => {
  const operation = { operation_id: 'op-save', kind: 'embedding_setup', status: 'interrupted', cause: 'persistence_unconfirmed',
    model: 'embed', endpoint: 'http://saved.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  let row = { job_id: 'job-save', operation_id: 'op-save', operation, setup_action: 'pull', job_state: 'interrupted',
    effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: true, blocks_current_action: true, version: 'version-1' };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 1, endpoint: operation.endpoint,
    inventory_observed: false, models: [], setup_state: state(), operation };
  let retries = 0; let effects = 0; let acknowledgements = 0; let fail = true;
  const client = { readOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [row], total_exact: true }),
    retryOllamaSetupPersistence: async (id, version) => { retries += 1; assert.equal(id, 'job-save'); assert.equal(version, 'version-1');
      if (fail) throw new Error('stale'); row = { ...row, operation: { ...operation, cause: 'outcome_unknown' } }; return row; },
    acknowledgeOllamaSetupJob: async () => { acknowledgements += 1; return row; },
    startOllamaEmbeddingSetup: async () => { effects += 1; return snapshot; }, cancelOllamaEmbeddingSetup: async () => snapshot,
    subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); assert.equal(retries, 0);
  const markup = renderOllamaSetup({ ...owner.snapshot(), read() {}, review() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {}, retryJobPersistence() {} });
  assert.match(markup, /Retry saving setup status/);
  await owner.retryJobPersistence(row); assert.match(owner.snapshot().jobsError, /could not be confirmed/);
  fail = false; await owner.retryJobPersistence(row);
  assert.equal(retries, 2); assert.equal(effects, 0); assert.equal(acknowledgements, 0);
  assert.equal(owner.snapshot().recoveryReviewRequired, true, 'save does not settle cleanup or unknown effect'); stop();
});

test('cold process recovery is explicit, versioned, and never automatically repeated after ambiguity', async () => {
  const operation = { operation_id: 'prior-op', kind: 'embedding_setup', status: 'interrupted', cause: 'outcome_unknown',
    model: 'embed', endpoint: 'http://example.invalid', config_revision: 1, observed_at: '2026-10-20T00:00:00Z', completed: 0, total: 0 };
  const process = { resource_id: 'process-opaque', kind: 'process', state: 'unconfirmed', recovery_available: true };
  let row = { job_id: 'job', operation_id: 'prior-op', operation, setup_action: 'install', job_state: 'interrupted',
    effect_state: 'unconfirmed', effect_acknowledged: false, cleanup_unconfirmed: true, blocks_current_action: true,
    version: 'version-1', resources: [process, { resource_id: 'mount-opaque', kind: 'macos_mount', state: 'unconfirmed', recovery_available: false, recovery_unavailable_reason: 'unsupported_resource' }] };
  const snapshot = { schema_version: 'gormlin.onboarding.local-models.v1', config_revision: 1, endpoint: operation.endpoint,
    inventory_observed: false, models: [], setup_state: state(), operation };
  const calls = []; let starts = 0; let acknowledgements = 0;
  const client = { readOllamaEmbeddingSetup: async () => snapshot, listOllamaSetupJobs: async () => ({ jobs: [row], total_exact: true }),
    recoverOllamaSetupProcess: async (...args) => { calls.push(args); row = { ...row, version: 'version-2', resources: [{ ...process, recovery_available: false, recovery_state: 'unconfirmed' }, row.resources[1]] }; throw new Error('reply lost'); },
    startOllamaEmbeddingSetup: async () => { starts += 1; return snapshot; }, acknowledgeOllamaSetupJob: async () => { acknowledgements += 1; return row; },
    retryOllamaSetupPersistence: async () => row, cancelOllamaEmbeddingSetup: async () => snapshot, subscribeEvents: () => () => {}, uiEvent: async () => {} };
  const owner = new OllamaSetupOwner(withHostIdentity(client), () => {}, () => 'recovery-command'); const stop = owner.subscribe(() => {});
  await new Promise((resolve) => setImmediate(resolve)); assert.equal(calls.length, 0);
  const oldRow = row; await owner.recoverJobProcess(oldRow, process);
  assert.deepEqual(calls, [['job', 'process-opaque', 'version-1', 'recovery-command']]);
  assert.match(owner.snapshot().jobsError, /will not be repeated automatically/);
  await owner.recoverJobProcess(oldRow, process); assert.equal(calls.length, 1);
  assert.equal(starts, 0); assert.equal(acknowledgements, 0); assert.equal(owner.snapshot().recoveryReviewRequired, true);
  const setup = { ...owner.snapshot(), read() {}, review() {}, start() {}, cancel() {}, readJobs() {}, acknowledgeJob() {}, retryJobPersistence() {}, recoverJobProcess() {} };
  const pending = renderOllamaSetup(setup); assert.match(pending, /result is not confirmed/); assert.match(pending, /Automatic recovery is unavailable for this resource/);
  const unsupported = renderOllamaSetup({ ...setup, jobs: [{ ...row, resources: [{ ...process, recovery_available: false, recovery_unavailable_reason: 'platform_unsupported' }] }] });
  assert.match(unsupported, /Process recovery is unavailable on this platform/);
  const legacy = renderOllamaSetup({ ...setup, jobs: [{ ...row, resources: [] }] }); assert.match(legacy, /No recoverable process details are available/);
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

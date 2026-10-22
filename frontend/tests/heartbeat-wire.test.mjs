import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/bridge/heartbeatRequests.ts', import.meta.url)), formats: ['es'], fileName: 'heartbeat' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { heartbeatRequests } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const schema = 'gormlin.heartbeat.control.v1';
const destination = { standing_agent_id: 'clock-smoke', conversation_id: 'fixed-conversation', head_id: 'saved-head', generation: 0 };
const zeroBinding = { model_binding_id: '', account_id: '', route_instance_id: '', route_type_id: '', vendor_model_id: '',
  execution_mode: '', credential_reference_id: '', credential_source_id: '', billing_lane_id: '' };
const legacyBinding = { model_binding_id: 'saved-binding', account_id: 'account', route_instance_id: 'saved-route', route_type_id: 'route-type', vendor_model_id: 'saved-model',
  execution_mode: 'ordinary', credential_reference_id: 'credential-ref', credential_source_id: 'source-id', billing_lane_id: 'payer' };
const retainedRoute = { account_id: 'account', route_instance_id: 'saved-route', route_type_id: 'route-type', route_generation: 1,
  credential_reference_id: 'credential-ref', credential_generation: 1, configuration_revision: 7, billing_lane_id: 'payer',
  vendor_model_id: 'saved-model', execution_mode: 'ordinary', observation_id: 'saved-observation', observation_at: '2026-10-16T00:00:00Z' };
const schedule = (provenance = { binding: zeroBinding }) => ({ schema_version: 'gormlin.heartbeat.schedule.v1', schedule_id: 'saved-schedule',
  standing_agent_id: 'clock-smoke', destination, revision: 1, expected_config_revision: 33, interval_seconds: 30,
  enabled: true, prompt: { blocks: [{ type: 'text', text: 'Call clock once.' }] }, next_due_at: '2026-10-17T01:09:31.733Z', last_due_sequence: 0, ...provenance });
const command = { command_id: 'original-create-command', standing_agent_id: 'clock-smoke', destination, expected_config_revision: 33,
  interval_seconds: 30, enabled: true, prompt: { blocks: [{ type: 'text', text: 'Call clock once.' }] }, first_due_at: '2026-10-17T01:09:31.733Z' };
const client = (saved) => heartbeatRequests(async (kind, seenSchema, request) => {
  assert.equal(seenSchema, schema);
  const action = request.action;
  const response = { schema_version: schema, action };
  if (action === 'list') return { ...response, page: { schedules: [saved], has_more: false } };
  if (action === 'prepare' || action === 'prepare_existing') return { ...response, prepared: { destination, binding: saved.binding, route_model: saved.route_model, config_revision: 33 } };
  if (action === 'occurrences') return { ...response, page: { occurrences: [{ schema_version: 'gormlin.heartbeat.occurrence.v1',
    occurrence_id: 'occurrence', schedule_id: saved.schedule_id, due_sequence: 1, due_at: saved.next_due_at, resolution_revision: 0,
    state: 'pending', binding: saved.binding, route_model: saved.route_model }], has_more: false } };
  assert.equal(kind, 'command');
  assert.equal(request[action].command_id, command.command_id);
  assert.equal(request[action].route_model, undefined);
  return { ...response, schedule: saved, command_id: command.command_id, replayed: true };
});

test('route-free saves accept the actual Go zero binding as well as empty and omitted historical forms', async () => {
  for (const provenance of [{ binding: zeroBinding }, { binding: {} }, {}]) {
    const saved = schedule(provenance); const api = client(saved);
    assert.deepEqual(await api.heartbeatCreate(command), saved);
    assert.deepEqual(await api.heartbeatUpdate({ ...command, schedule_id: saved.schedule_id, expected_revision: 1 }), saved);
    assert.deepEqual(await api.heartbeatList(), [saved]);
    assert.deepEqual((await api.heartbeatPrepare('clock-smoke')).binding, saved.binding);
    assert.deepEqual((await api.heartbeatPrepareExisting(saved.schedule_id)).binding, saved.binding);
    assert.equal((await api.heartbeatOccurrences(saved.schedule_id)).occurrences.length, 1);
  }
});

test('saved legacy binding and route provenance remain unchanged, including explicitly unavailable inventory', async () => {
  const unavailable = { ...retainedRoute, observation_id: '', observation_at: '0001-01-01T00:00:00Z', observation_provenance: 'unavailable' };
  for (const provenance of [{ binding: legacyBinding }, { binding: zeroBinding, route_model: retainedRoute },
    { binding: zeroBinding, route_model: unavailable }]) {
    const saved = schedule(provenance); const api = client(saved);
    assert.deepEqual(await api.heartbeatList(), [saved]);
    assert.deepEqual((await api.heartbeatPrepareExisting(saved.schedule_id)).route_model, saved.route_model);
    assert.deepEqual((await api.heartbeatOccurrences(saved.schedule_id)).occurrences[0].binding, saved.binding);
  }
});

test('malformed nonempty provenance stays an explicit field-level failure', async () => {
  await assert.rejects(client(schedule({ binding: { ...legacyBinding, account_id: '' } })).heartbeatList(), /binding.account_id/);
  await assert.rejects(client(schedule({ binding: legacyBinding, route_model: retainedRoute })).heartbeatList(), /binding_and_route_model/);
  await assert.rejects(client(schedule({ route_model: { ...retainedRoute, observation_provenance: 'unavailable' } })).heartbeatList(), /route_model.observation_provenance/);
});

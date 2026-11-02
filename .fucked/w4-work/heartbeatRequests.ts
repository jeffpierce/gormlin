import { HeartbeatControlSchema, type HeartbeatScheduleCreate, type HeartbeatScheduleUpdate, type HeartbeatPrepared, type HeartbeatSchedule, type HeartbeatOccurrence, type HeartbeatReleaseCommand, type HeartbeatBulkResult, type HeartbeatExecutionObservation } from './generated/heartbeat.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;
const invalid = (field?: string): never => { throw new Error(`The host returned an incomplete heartbeat observation${field ? ` (${field})` : ''}.`); };
const object = (v: unknown): ObjectValue => v !== null && typeof v === 'object' && !Array.isArray(v) ? v as ObjectValue : invalid();
const text = (v: unknown): v is string => typeof v === 'string' && v.length > 0;
const count = (v: unknown): v is number => Number.isSafeInteger(v) && Number(v) >= 0;
const date = (v: unknown) => typeof v === 'string' && Number.isFinite(Date.parse(v));
const executionStates = new Set(['enrolled', 'queued', 'running', 'operator_wait', 'cancelling', 'completed', 'failed', 'cancelled', 'held', 'interrupted', 'stopped', 'removed', 'delivery_failed', 'unavailable', 'partial', 'observation_failed']);
const activeExecutionStates = new Set(['queued', 'running', 'operator_wait', 'cancelling']);
const identity = (v: unknown): v is string => typeof v === 'string' && v.length > 0 && v.length <= 512;
function execution(v: unknown, occurrenceState: string): HeartbeatExecutionObservation | undefined {
  if (v === undefined) return undefined;
  const e = object(v);
  if (typeof e.state !== 'string' || !executionStates.has(e.state) || e.scope !== 'this_host' || !date(e.observed_at)) return invalid();
  if (e.reason !== undefined && (typeof e.reason !== 'string' || e.reason.length > 128)) return invalid();
  for (const key of ['operation_id', 'invocation_id', 'receipt_id']) if (e[key] !== undefined && !identity(e[key])) return invalid();
  if (['removed', 'delivery_failed'].includes(e.state) && ['operation_id', 'invocation_id', 'receipt_id'].some((key) => e[key] !== undefined)) return invalid();
  if (activeExecutionStates.has(e.state) && (!identity(e.operation_id) || !identity(e.invocation_id))) return invalid();
  if (['completed', 'failed', 'cancelled', 'interrupted', 'stopped'].includes(e.state) && !identity(e.receipt_id)) return invalid();
  if (e.state === 'held' && occurrenceState !== 'held' && !identity(e.receipt_id)) return invalid();
  return e as unknown as HeartbeatExecutionObservation;
}
function binding(v: unknown): boolean {
  if (v === undefined) return false;
  const b = object(v);
  // WorkBindingIntent is a Go value struct: an absent saved binding is sent
  // with every string field empty, as well as historical {} or omitted forms.
  if (Object.values(b).every((value) => value === '')) return false;
  for (const key of ['model_binding_id', 'account_id', 'route_instance_id', 'route_type_id', 'vendor_model_id', 'execution_mode', 'credential_reference_id', 'credential_source_id', 'billing_lane_id']) if (!text(b[key])) invalid(`binding.${key}`);
  if (!['ordinary', 'native_agent'].includes(String(b.execution_mode))) invalid('binding.execution_mode');
  return true;
}
function routeModel(v: unknown) {
  const r = object(v);
  for (const key of ['account_id', 'route_instance_id', 'route_type_id', 'credential_reference_id', 'billing_lane_id', 'vendor_model_id']) if (!text(r[key])) invalid(`route_model.${key}`);
  for (const key of ['route_generation', 'credential_generation', 'configuration_revision']) if (!count(r[key]) || r[key] === 0) invalid(`route_model.${key}`);
  if (r.observation_id !== undefined && typeof r.observation_id !== 'string') invalid('route_model.observation_id');
  if (!['ordinary', 'native_agent'].includes(String(r.execution_mode)) || !date(r.observation_at)) invalid('route_model.observation_at_or_mode');
  const zeroTime = r.observation_at === '0001-01-01T00:00:00Z';
  const provenance = r.observation_provenance;
  if (provenance === 'unavailable' ? !zeroTime
    : (provenance !== undefined && provenance !== '' && provenance !== 'retained') || zeroTime) invalid('route_model.observation_provenance');
  return r;
}
function providerProvenance(value: ObjectValue) {
  const hasBinding = binding(value.binding);
  if (value.route_model === undefined) return;
  if (hasBinding) invalid('binding_and_route_model');
  routeModel(value.route_model);
}
function coordinate(v: unknown, agent?: string) {
  const c = object(v);
  if (!text(c.standing_agent_id) || (agent !== undefined && c.standing_agent_id !== agent) || !text(c.conversation_id) || !text(c.head_id) || !count(c.generation)) invalid();
}
function schedule(v: unknown): HeartbeatSchedule {
  const s = object(v);
  if (s.schema_version !== 'gormlin.heartbeat.schedule.v1' || !text(s.schedule_id) || !text(s.standing_agent_id)
    || !count(s.revision) || s.revision === 0 || !count(s.expected_config_revision) || s.expected_config_revision === 0
    || (s.cron === undefined) === (s.interval_seconds === undefined)
    || (s.cron !== undefined ? typeof s.cron !== 'string' || s.cron === '' : !count(s.interval_seconds) || (s.interval_seconds as number) < 30) || !count(s.last_due_sequence)
    || !date(s.next_due_at) || typeof s.enabled !== 'boolean') return invalid();
  coordinate(s.destination, s.standing_agent_id);
  providerProvenance(s);
  const p = object(s.prompt);
  if (!Array.isArray(p.blocks) || p.blocks.some((b: unknown) => typeof object(b).type !== 'string')) invalid();
  return s as unknown as HeartbeatSchedule;
}
function occurrence(v: unknown, id: string): HeartbeatOccurrence {
  const o = object(v);
  if (o.schema_version !== 'gormlin.heartbeat.occurrence.v1' || !text(o.occurrence_id) || o.schedule_id !== id
    || !count(o.due_sequence) || !date(o.due_at) || !count(o.resolution_revision)
    || !['pending', 'enrolled', 'held'].includes(String(o.state))) return invalid();
  execution(o.execution, String(o.state));
  providerProvenance(o);
  return o as unknown as HeartbeatOccurrence;
}
function bulk(r: ObjectValue): HeartbeatBulkResult {
  const result = object(r.result);
  if (!count(result.changed) || !Array.isArray(result.schedule_ids) || result.schedule_ids.length !== result.changed || !result.schedule_ids.every(text)) return invalid();
  return result as unknown as HeartbeatBulkResult;
}
export function heartbeatRequests(request: Request) {
  const call = async (kind: string, action: string, payload: ObjectValue = {}) => {
    const r = object(await request(kind, HeartbeatControlSchema, { action, ...payload }, [HeartbeatControlSchema]));
    if (r.schema_version !== HeartbeatControlSchema || r.action !== action) return invalid();
    return r;
  };
  const mutate = async (action: 'create' | 'update', command: HeartbeatScheduleCreate | HeartbeatScheduleUpdate) => {
    const r = await call('command', action, { [action]: command });
    const s = schedule(r.schedule);
    if (s.standing_agent_id !== command.standing_agent_id || s.destination.conversation_id !== command.destination.conversation_id
      || s.enabled !== command.enabled || s.interval_seconds !== command.interval_seconds || s.cron !== command.cron
      || ('schedule_id' in command && s.schedule_id !== command.schedule_id)) return invalid();
    return s;
  };
  return {
    async heartbeatPrepareExisting(schedule_id: string): Promise<HeartbeatPrepared> {
      const p = object((await call('query', 'prepare_existing', { schedule_id })).prepared);
      coordinate(p.destination);
      providerProvenance(p);
      if (!count(p.config_revision) || p.config_revision === 0) return invalid();
      return p as unknown as HeartbeatPrepared;
    },
    async heartbeatPrepare(standing_agent_id: string): Promise<HeartbeatPrepared> {
      const p = object((await call('query', 'prepare', { standing_agent_id })).prepared);
      coordinate(p.destination, standing_agent_id);
      providerProvenance(p);
      if (!count(p.config_revision) || p.config_revision === 0) return invalid();
      return p as unknown as HeartbeatPrepared;
    },
    async heartbeatList(): Promise<readonly HeartbeatSchedule[]> {
      const result: HeartbeatSchedule[] = []; let cursor = '';
      for (let i = 0; i < 2; i++) {
        const p = object((await call('query', 'list', { cursor, limit: 100 })).page);
        if (!Array.isArray(p.schedules) || p.schedules.length > 100 || typeof p.has_more !== 'boolean') return invalid();
        result.push(...p.schedules.map(schedule));
        if (!p.has_more) return result;
        if (!text(p.next_cursor) || p.next_cursor === cursor) return invalid();
        cursor = p.next_cursor;
      }
      return invalid();
    },
    async heartbeatOccurrences(schedule_id: string): Promise<{ occurrences: readonly HeartbeatOccurrence[]; hasMore: boolean }> {
      const p = object((await call('query', 'occurrences', { schedule_id, limit: 20 })).page);
      if (!Array.isArray(p.occurrences) || p.occurrences.length > 20 || typeof p.has_more !== 'boolean') return invalid();
      return { occurrences: p.occurrences.map((v: unknown) => occurrence(v, schedule_id)), hasMore: p.has_more };
    },
    heartbeatCreate: (command: HeartbeatScheduleCreate) => mutate('create', command),
    heartbeatUpdate: (command: HeartbeatScheduleUpdate) => mutate('update', command),
    async heartbeatDelete(command: { readonly command_id: string; readonly schedule_id: string; readonly expected_revision: number }): Promise<void> {
      const r = await call('command', 'delete', { delete: command });
      if (r.schedule_id !== command.schedule_id) return invalid();
    },
    async heartbeatPauseAll(): Promise<HeartbeatBulkResult> { return bulk(await call('command', 'pause_all')); },
    async heartbeatResumeAll(): Promise<HeartbeatBulkResult> { return bulk(await call('command', 'resume_all')); },
    async heartbeatRelease(command: HeartbeatReleaseCommand, schedule_id: string) {
      const r = await call('command', 'release', { release: command });
      const o = occurrence(r.occurrence, schedule_id);
      return o;
    },
  };
}

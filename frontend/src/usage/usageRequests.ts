import { Schema } from '../bridge/schemas';
import { parseUsageValuation } from './usageValuationRequests';
import { parseBillingSummary } from './billingRequests';
import { parseUsageTokenCoverage } from './usageTokenCoverage';
import { parseContextWindowMeasurement } from './contextWindowRequests';
import { parseUsageWindowValuation } from './usageWindowValuationRequests';
import { parseUsagePlanCredit } from '../bridge/planCreditWire';
import type {
  UsageAttemptView,
  UsageAttribution,
  UsageBindingCoordinate,
  UsageBindingMetadata,
  UsageBucket,
  UsageCounters,
  UsageObservation,
  UsageSummaryReply,
  UsageSummaryRequest,
  UsageTotals,
  UsageGroup,
  UsageLiveProjection,
  UsageTypedError,
  ProviderSession,
  ValidatedContextScope,
} from './usageWire';
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;
type RecordValue = Record<string, unknown>;
function record(value: unknown, label: string): RecordValue {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed usage ${label}.`);
  return value as RecordValue;
}
function requiredString(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed usage ${label}.`);
  return value;
}
function nullableString(value: unknown, label: string): string | null {
  if (value === null) return null;
  return requiredString(value, label);
}
function integer(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed usage ${label}.`);
  return value as number;
}
function nullableInteger(value: unknown, label: string): number | null {
  if (value === null) return null;
  return integer(value, label);
}
function counters(value: unknown, label: string): UsageCounters {
  const row = record(value, label);
  return {
    input_tokens: nullableInteger(row.input_tokens, `${label}.input_tokens`),
    output_tokens: nullableInteger(row.output_tokens, `${label}.output_tokens`),
    cache_read_tokens: nullableInteger(row.cache_read_tokens, `${label}.cache_read_tokens`),
    cache_write_tokens: nullableInteger(row.cache_write_tokens, `${label}.cache_write_tokens`),
    reasoning_tokens: nullableInteger(row.reasoning_tokens, `${label}.reasoning_tokens`),
    total_tokens: nullableInteger(row.total_tokens, `${label}.total_tokens`),
  };
}
function session(value: unknown, label: string): ProviderSession | null {
  if (value === null) return null;
  const row = record(value, label);
  return {
    provider_session_id: requiredString(row.provider_session_id, `${label}.provider_session_id`),
    provider_turn_id: row.provider_turn_id === undefined ? undefined : requiredString(row.provider_turn_id, `${label}.provider_turn_id`),
    provider_generation: row.provider_generation === undefined ? null : nullableInteger(row.provider_generation, `${label}.provider_generation`),
  };
}
function coordinate(value: unknown, label: string): UsageBindingCoordinate {
  const row = record(value, label);
  return {
    model_binding_id: requiredString(row.model_binding_id, `${label}.model_binding_id`),
    account_id: requiredString(row.account_id, `${label}.account_id`),
    route_instance_id: requiredString(row.route_instance_id, `${label}.route_instance_id`),
    route_type_id: requiredString(row.route_type_id, `${label}.route_type_id`),
    route_generation: integer(row.route_generation, `${label}.route_generation`),
    vendor_model_id: requiredString(row.vendor_model_id, `${label}.vendor_model_id`),
    execution_mode: requiredString(row.execution_mode, `${label}.execution_mode`),
  };
}
function metadata(value: unknown, label: string): UsageBindingMetadata {
  const row = record(value, label);
  return {
    vendor_id: requiredString(row.vendor_id, `${label}.vendor_id`),
    account_label: requiredString(row.account_label, `${label}.account_label`),
    billing_lane_id: requiredString(row.billing_lane_id, `${label}.billing_lane_id`),
    intended_class: requiredString(row.intended_class, `${label}.intended_class`),
    configured_auth_source: requiredString(row.configured_auth_source, `${label}.configured_auth_source`),
  };
}
function attribution(value: unknown, label: string): UsageAttribution {
  const row = record(value, label);
  return {
    attempt_id: requiredString(row.attempt_id, `${label}.attempt_id`), operation_id: requiredString(row.operation_id, `${label}.operation_id`),
    trace_id: requiredString(row.trace_id, `${label}.trace_id`), command_id: requiredString(row.command_id, `${label}.command_id`),
    message_id: requiredString(row.message_id, `${label}.message_id`), message_generation: integer(row.message_generation, `${label}.message_generation`),
    conversation_id: requiredString(row.conversation_id, `${label}.conversation_id`), head_id: requiredString(row.head_id, `${label}.head_id`),
    generation: integer(row.generation, `${label}.generation`), standing_agent_id: requiredString(row.standing_agent_id, `${label}.standing_agent_id`),
    agent_run_id: nullableString(row.agent_run_id, `${label}.agent_run_id`), dispatch_ordinal: integer(row.dispatch_ordinal, `${label}.dispatch_ordinal`),
    requested_binding: coordinate(row.requested_binding, `${label}.requested_binding`), selected_binding: coordinate(row.selected_binding, `${label}.selected_binding`),
    metadata: metadata(row.metadata, `${label}.metadata`), credential_reference_id: requiredString(row.credential_reference_id, `${label}.credential_reference_id`),
    credential_generation: integer(row.credential_generation, `${label}.credential_generation`), credential_source: requiredString(row.credential_source, `${label}.credential_source`),
    effective_auth_source: nullableString(row.effective_auth_source, `${label}.effective_auth_source`), auth_evidence_class: requiredString(row.auth_evidence_class, `${label}.auth_evidence_class`),
    config_revision: row.config_revision === null ? null : typeof row.config_revision === 'string' || typeof row.config_revision === 'number' ? row.config_revision : (() => { throw new Error(`Malformed usage ${label}.config_revision.`); })(),
    native_context_mode: requiredString(row.native_context_mode, `${label}.native_context_mode`), source_receipt_id: requiredString(row.source_receipt_id, `${label}.source_receipt_id`),
    provider_session: session(row.provider_session, `${label}.provider_session`), admitted_at: requiredString(row.admitted_at, `${label}.admitted_at`), historical: row.historical === true,
  };
}
function observation(value: unknown, label: string): UsageObservation {
  const row = record(value, label);
  return {
    source: requiredString(row.source, `${label}.source`), source_key: requiredString(row.source_key, `${label}.source_key`), scope: requiredString(row.scope, `${label}.scope`),
    counters: counters(row.counters, `${label}.counters`), last: row.last === null ? null : counters(row.last, `${label}.last`), raw_facts: row.raw_facts,
    provider_request_id: requiredString(row.provider_request_id, `${label}.provider_request_id`), provider_session: session(row.provider_session, `${label}.provider_session`),
    observed_at: requiredString(row.observed_at, `${label}.observed_at`), evidence_class: requiredString(row.evidence_class, `${label}.evidence_class`), complete: row.complete === true, reason: requiredString(row.reason, `${label}.reason`),
  };
}
function totals(value: unknown, label: string): UsageTotals {
  const row = record(value, label);
  return {
    token_coverage: parseUsageTokenCoverage(row.token_coverage, `${label}.token_coverage`),
    counters: counters(row.counters, `${label}.counters`), attempts: integer(row.attempts, `${label}.attempts`), calls: row.calls === undefined ? null : nullableInteger(row.calls, `${label}.calls`), uncertain_calls: row.uncertain_calls === undefined ? 0 : integer(row.uncertain_calls, `${label}.uncertain_calls`), effect_attempts: integer(row.effect_attempts, `${label}.effect_attempts`),
    complete_attempts: integer(row.complete_attempts, `${label}.complete_attempts`), partial_attempts: integer(row.partial_attempts, `${label}.partial_attempts`), unknown_attempts: integer(row.unknown_attempts, `${label}.unknown_attempts`),
    historical_attempts: integer(row.historical_attempts, `${label}.historical_attempts`), unknown_billing_attempts: integer(row.unknown_billing_attempts, `${label}.unknown_billing_attempts`),
  };
}
function group(value: unknown, index: number): UsageGroup {
  const row = record(value, `group[${index}]`);
  const rawBuckets = row.buckets;
  if (!Array.isArray(rawBuckets)) throw new Error(`Malformed group[${index}].buckets.`);
  return {
    id: requiredString(row.id, `group[${index}].id`),
    totals: totals(row.totals, `group[${index}].totals`),
    buckets: rawBuckets.map(bucket),
    started_at: row.started_at === null || row.started_at === undefined ? null : requiredString(row.started_at, `group[${index}].started_at`),
    ended_at: row.ended_at === null || row.ended_at === undefined ? null : requiredString(row.ended_at, `group[${index}].ended_at`),
  };
}
function live(value: unknown): UsageLiveProjection {
  const row = record(value, 'live');
  return {
    as_of: requiredString(row.as_of, 'live.as_of'),
    scope: requiredString(row.scope, 'live.scope'),
    active_sessions: nullableInteger(row.active_sessions, 'live.active_sessions'),
    active_operations: nullableInteger(row.active_operations, 'live.active_operations'),
    selected_binding: row.selected_binding === null ? null : coordinate(row.selected_binding, 'live.selected_binding'),
    selected_metadata: row.selected_metadata === null ? null : metadata(row.selected_metadata, 'live.selected_metadata'),
    reason: requiredString(row.reason, 'live.reason'),
  };
}
function bucket(value: unknown, index: number): UsageBucket {
  const row = record(value, `bucket[${index}]`); const label = `bucket[${index}]`;
  return {
    vendor_id: requiredString(row.vendor_id, `${label}.vendor_id`), account_id: requiredString(row.account_id, `${label}.account_id`), account_label: requiredString(row.account_label, `${label}.account_label`),
    route_instance_id: requiredString(row.route_instance_id, `${label}.route_instance_id`), route_generation: integer(row.route_generation, `${label}.route_generation`), route_type_id: requiredString(row.route_type_id, `${label}.route_type_id`),
    model_binding_id: requiredString(row.model_binding_id, `${label}.model_binding_id`), vendor_model_id: requiredString(row.vendor_model_id, `${label}.vendor_model_id`), billing_lane_id: requiredString(row.billing_lane_id, `${label}.billing_lane_id`),
    intended_class: requiredString(row.intended_class, `${label}.intended_class`), observed_billing_classification: nullableString(row.observed_billing_classification, `${label}.observed_billing_classification`),
    billing_evidence_class: requiredString(row.billing_evidence_class, `${label}.billing_evidence_class`), money_amount: nullableString(row.money_amount, `${label}.money_amount`), money_currency: nullableString(row.money_currency, `${label}.money_currency`), totals: totals(row.totals, `${label}.totals`),
  };
}
function attempt(value: unknown, index: number): UsageAttemptView {
  const row = record(value, `attempt[${index}]`); const label = `attempt[${index}]`;
  const native = row.native_continuation === undefined || row.native_continuation === null
    ? null : record(row.native_continuation, `${label}.native_continuation`);
  return {
    attribution: attribution(row.attribution, `${label}.attribution`), effect_at: nullableString(row.effect_at, `${label}.effect_at`), dispatched_at: nullableString(row.dispatched_at, `${label}.dispatched_at`), finished_at: nullableString(row.finished_at, `${label}.finished_at`), outcome: requiredString(row.outcome, `${label}.outcome`), coverage: requiredString(row.coverage, `${label}.coverage`), reason: requiredString(row.reason, `${label}.reason`), counters: counters(row.counters, `${label}.counters`), evidence_count: integer(row.evidence_count, `${label}.evidence_count`), last_source: requiredString(row.last_source, `${label}.last_source`), last_observed_at: nullableString(row.last_observed_at, `${label}.last_observed_at`), last_observation_id: row.last_observation_id === undefined ? undefined : requiredString(row.last_observation_id, `${label}.last_observation_id`), usage_evidence_class: requiredString(row.usage_evidence_class, `${label}.usage_evidence_class`), receipt_id: requiredString(row.receipt_id, `${label}.receipt_id`), provider_request_id: requiredString(row.provider_request_id, `${label}.provider_request_id`), first_evidence_id: requiredString(row.first_evidence_id, `${label}.first_evidence_id`), latest_evidence_id: requiredString(row.latest_evidence_id, `${label}.latest_evidence_id`), provider_session: session(row.provider_session, `${label}.provider_session`), native_continuation: native === null ? null : { mode: requiredString(native.mode, `${label}.native_continuation.mode`), reason: requiredString(native.reason, `${label}.native_continuation.reason`) }, last_observation: row.last_observation === null ? null : observation(row.last_observation, `${label}.last_observation`),
  };
}
function filter(value: unknown, label: string): UsageSummaryReply['filter'] {
  const row = record(value, label);
  const fields = ['account_id', 'route_instance_id', 'model_binding_id', 'billing_lane_id', 'conversation_id'] as const;
  const output: Record<string, string> = {};
  for (const field of fields) if (row[field] !== undefined) output[field] = requiredString(row[field], `${label}.${field}`);
  return output;
}
function typedError(value: unknown): UsageTypedError {
  const row = record(value, 'error');
  return { code: requiredString(row.code, 'error.code'), phase: requiredString(row.phase, 'error.phase'), retryability: requiredString(row.retryability, 'error.retryability'), fallback: requiredString(row.fallback, 'error.fallback'), resumption: requiredString(row.resumption, 'error.resumption'), presentation: requiredString(row.presentation, 'error.presentation'), message: requiredString(row.message, 'error.message'), underlying_cause: row.underlying_cause };
}
function emptyTotals(): UsageTotals {
  const unknown = { input_tokens: null, output_tokens: null, cache_read_tokens: null, cache_write_tokens: null, reasoning_tokens: null, total_tokens: null };
  return { counters: unknown, attempts: 0, calls: 0, uncertain_calls: 0, effect_attempts: 0, complete_attempts: 0, partial_attempts: 0, unknown_attempts: 0, historical_attempts: 0, unknown_billing_attempts: 0 };
}
function parse(value: unknown): UsageSummaryReply {
  const row = record(value, 'summary');
  const error = row.error === undefined || row.error === null ? null : typedError(row.error);
  if (error !== null) {
    // Error replies may intentionally omit the success projection. Keep the
    // partial object private to the UI's error branch; never render defaults
    // as observed zero usage.
    return { calendar_date: '', calendar_timezone: '', providers: [], agents: [], sessions: [], live: { as_of: '', scope: '', active_sessions: null, active_operations: null, selected_binding: null, selected_metadata: null, reason: '' }, context_window: { status: 'unknown', reason: 'query_failed', input_tokens: null, window_tokens: null, usable_tokens: null, reserve_tokens: null }, revision: '', as_of: '', window_start: '', window_end: '', timezone: '', filter: {}, totals: emptyTotals(), buckets: [], attempts: [], next_cursor: '', error };
  }
  const attempts = (Array.isArray(row.attempts) ? row.attempts : (() => { throw new Error('Malformed usage attempts.'); })()).map(attempt);
  const pageValuation = row.valuation === undefined || row.valuation === null
    ? undefined : parseUsageValuation(row.valuation, attempts);
  return {
    calendar_date: requiredString(row.calendar_date, 'calendar_date'),
    calendar_timezone: requiredString(row.calendar_timezone, 'calendar_timezone'),
    providers: (Array.isArray(row.providers) ? row.providers : (() => { throw new Error('Malformed usage providers.'); })()).map(group),
    agents: (Array.isArray(row.agents) ? row.agents : (() => { throw new Error('Malformed usage agents.'); })()).map(group),
    sessions: (Array.isArray(row.sessions) ? row.sessions : (() => { throw new Error('Malformed usage sessions.'); })()).map(group),
    lanes: row.lanes === undefined ? undefined : (Array.isArray(row.lanes) ? row.lanes : (() => { throw new Error('Malformed usage lanes.'); })()).map(group),
    live: live(row.live),
    context_window: parseContextWindowMeasurement(row.context_window),
    revision: requiredString(row.revision, 'revision'), as_of: requiredString(row.as_of, 'as_of'), window_start: requiredString(row.window_start, 'window_start'), window_end: requiredString(row.window_end, 'window_end'), timezone: requiredString(row.timezone, 'timezone'),
    filter: filter(row.filter, 'filter'), totals: totals(row.totals, 'totals'),
    buckets: (Array.isArray(row.buckets) ? row.buckets : (() => { throw new Error('Malformed usage buckets.'); })()).map(bucket),
    attempts,
    valuation: pageValuation,
    valuation_reason: row.valuation_reason === undefined ? undefined : requiredString(row.valuation_reason, 'valuation_reason'),
    window_valuation: row.window_valuation === undefined || row.window_valuation === null ? undefined : parseUsageWindowValuation(row.window_valuation),
    window_valuation_reason: row.window_valuation_reason === undefined ? undefined : requiredString(row.window_valuation_reason, 'window_valuation_reason'),
    plan_credits: row.plan_credits === undefined ? undefined : (Array.isArray(row.plan_credits) ? row.plan_credits.map(parseUsagePlanCredit) : (() => { throw new Error('Malformed usage plan_credits.'); })()),
    plan_credit_reason: row.plan_credit_reason === undefined ? undefined : requiredString(row.plan_credit_reason, 'plan_credit_reason'),
    billing: row.billing === undefined || row.billing === null ? undefined : parseBillingSummary(row.billing),
    next_cursor: requiredString(row.next_cursor, 'next_cursor'),
    error: null,
  };
}
function validateScope(reply: UsageSummaryReply, payload: UsageSummaryRequest): UsageSummaryReply {
  if (reply.error !== null) return reply;
  const sameInstant = (a: string, b: string) => Number.isFinite(Date.parse(a)) && Date.parse(a) === Date.parse(b);
  if (payload.calendar_timezone !== undefined && reply.calendar_timezone !== payload.calendar_timezone) throw new Error('Usage reply calendar timezone does not match the requested calendar scope.');
  if (payload.calendar_date !== undefined && payload.calendar_date !== 'today' && reply.calendar_date !== payload.calendar_date) throw new Error('Usage reply calendar date does not match the requested calendar scope.');
  if (payload.calendar_date === 'today' && !/^\d{4}-\d{2}-\d{2}$/.test(reply.calendar_date)) throw new Error('Usage reply today scope did not resolve to a calendar date.');
  if (payload.window_start !== undefined && !sameInstant(reply.window_start, payload.window_start)) throw new Error('Usage reply window_start does not match the requested UTC window.');
  if (payload.window_end !== undefined && !sameInstant(reply.window_end, payload.window_end)) throw new Error('Usage reply window_end does not match the requested UTC window.');
  if (payload.expected_revision !== undefined && reply.revision !== payload.expected_revision) throw new Error('Usage reply revision does not match the requested page revision.');
  for (const key of ['account_id', 'route_instance_id', 'model_binding_id', 'billing_lane_id', 'conversation_id'] as const) {
    if ((reply.filter[key] ?? '') !== (payload.filter[key] ?? '')) throw new Error(`Usage reply filter does not match ${key}.`);
  }
  if (payload.selected_binding_id !== undefined && reply.live.selected_binding?.model_binding_id !== payload.selected_binding_id) throw new Error('Usage reply selected binding does not match the requested binding.');
  if (payload.context_conversation_id !== undefined && reply.context_window.conversation_id !== payload.context_conversation_id) throw new Error('Usage reply context conversation does not match the request.');
  if (reply.context_window.status === 'estimated' && (!payload.selected_route_model || reply.context_window.model_id !== payload.selected_route_model.vendor_model_id)) throw new Error('Usage reply estimated context model does not match the selection.');
  if (reply.context_window.status === 'observed' && payload.selected_route_model && reply.context_window.model_id !== payload.selected_route_model.vendor_model_id) throw new Error('Usage reply context model does not match the selection.');
  if (reply.context_window.status === 'observed' && payload.selected_route_model) {
    if (reply.context_window.measurement_source === 'native_provider') {
      if (!reply.context_window.provider_observation_id || !reply.context_window.provider_session_id || !reply.context_window.provider_turn_id
        || !reply.context_window.reason.startsWith('last_native_turn')) throw new Error('Usage reply native context measurement is missing provider-turn provenance.');
    } else {
      // The host qualifies logical selection; receipt IDs locate retained or refreshed window evidence.
      // Only an inventory window has an inventory receipt: documented, configured and default
      // windows name their source instead (the parser already requires a recognised one).
      const inventoryWindow = reply.context_window.window_source === undefined || reply.context_window.window_source === 'route_inventory';
      if (inventoryWindow && !reply.context_window.observation_id) throw new Error('Usage reply context measurement is missing inventory provenance.');
      if (reply.context_window.reason === 'last_provider_request_retained_window' && !reply.context_window.window_attempt_id) throw new Error('Usage reply retained context window is missing its source attempt.');
    }
  }
  if (reply.context_window.status === 'observed' && !payload.selected_route_model && reply.context_window.selected_binding_id !== payload.selected_binding_id) throw new Error('Usage reply context binding does not match the selection.');
  const scope: ValidatedContextScope = {
    conversation_id: payload.context_conversation_id,
    selected_binding_id: payload.selected_binding_id,
    selected_route_model: payload.selected_route_model === undefined ? undefined : { ...payload.selected_route_model },
  };
  return { ...reply, validated_context_scope: scope };
}

export type UsageSummaryClient = { usageSummary(payload: UsageSummaryRequest): Promise<UsageSummaryReply> };

export function usageRequests(request: Request): UsageSummaryClient {
  return {
    async usageSummary(payload: UsageSummaryRequest): Promise<UsageSummaryReply> {
      if (payload.calendar_date !== undefined && !(/^\d{4}-\d{2}-\d{2}$/.test(payload.calendar_date) || payload.calendar_date === 'today')) throw new Error('Usage calendar_date must be today or YYYY-MM-DD.');
      if (payload.calendar_timezone !== undefined && payload.calendar_timezone !== 'local' && payload.calendar_timezone !== 'UTC') throw new Error('Usage calendar_timezone must be local or UTC.');
      if ((payload.calendar_date !== undefined || payload.calendar_timezone !== undefined) && (payload.window_start !== undefined || payload.window_end !== undefined)) throw new Error('Usage calendar scope cannot be combined with explicit UTC bounds.');
      const wirePayload: Record<string, unknown> = { filter: payload.filter };
      if (payload.calendar_date !== undefined) wirePayload.calendar_date = payload.calendar_date;
      if (payload.calendar_timezone !== undefined) wirePayload.calendar_timezone = payload.calendar_timezone;
      if (payload.selected_binding_id !== undefined) wirePayload.selected_binding_id = payload.selected_binding_id;
      if (payload.context_conversation_id !== undefined) wirePayload.context_conversation_id = payload.context_conversation_id;
      if (payload.selected_route_model !== undefined) wirePayload.selected_route_model = payload.selected_route_model;
      if (payload.window_start !== undefined) wirePayload.window_start = payload.window_start;
      if (payload.window_end !== undefined) wirePayload.window_end = payload.window_end;
      if (payload.limit !== undefined) wirePayload.limit = payload.limit;
      if (payload.cursor !== undefined) wirePayload.cursor = payload.cursor;
      if (payload.expected_revision !== undefined) wirePayload.expected_revision = payload.expected_revision;
      const value = await request('query', Schema.UsageSummary, wirePayload, [Schema.UsageSummary], 30_000);
      return validateScope(parse(value), payload);
    },
  };
}

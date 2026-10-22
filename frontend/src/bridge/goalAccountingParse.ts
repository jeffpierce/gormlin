import type {
  GoalAccountingAttempt, GoalAccountingSnapshot, GoalAccountingSpend, GoalAccountingView,
  GoalPricingEstimate, GoalUsageCounters, GoalUsageValuation,
} from './goalsWire';

type Obj = Record<string, unknown>;
const obj = (v: unknown, name: string): Obj => {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) throw new Error(`Malformed ${name}.`);
  return v as Obj;
};
const str = (v: unknown, name: string): string => {
  if (typeof v !== 'string') throw new Error(`Malformed ${name}.`);
  return v;
};
const int = (v: unknown, name: string): number => {
  if (!Number.isSafeInteger(v)) throw new Error(`Malformed ${name}.`);
  return v as number;
};
const arr = (v: unknown, name: string): unknown[] => {
  if (!Array.isArray(v)) throw new Error(`Malformed ${name}.`);
  return v;
};
const strings = (v: unknown, name: string): readonly string[] => arr(v, name).map((x) => str(x, name));
const optional = (v: unknown, name: string): string | undefined => v === undefined ? undefined : str(v, name);
const nullableText = (v: unknown, name: string): string | null => v === null || v === undefined ? null : str(v, name);

function counters(value: unknown): GoalUsageCounters {
  const c = obj(value, 'goal usage counters');
  const count = (key: string): number | null => c[key] === null ? null : int(c[key], key);
  return {
    input_tokens: count('input_tokens'), output_tokens: count('output_tokens'),
    cache_read_tokens: count('cache_read_tokens'), cache_write_tokens: count('cache_write_tokens'),
    cache_write_5m_tokens: count('cache_write_5m_tokens'), cache_write_1h_tokens: count('cache_write_1h_tokens'),
    reasoning_tokens: count('reasoning_tokens'), total_tokens: count('total_tokens'),
  };
}

function estimate(value: unknown): GoalPricingEstimate {
  const e = obj(value, 'pricing estimate');
  const subtotal = e.valued_subtotal;
  return {
    estimate_id: str(e.estimate_id, 'estimate id'), amount: nullableText(e.amount, 'estimate amount'),
    ...(subtotal === undefined ? {} : { valued_subtotal: nullableText(subtotal, 'valued subtotal') }),
    currency: nullableText(e.currency, 'estimate currency'), coverage: str(e.coverage, 'estimate coverage'),
    ...(e.pricing_snapshot_id === undefined ? {} : { snapshot_id: str(e.pricing_snapshot_id, 'pricing snapshot') }),
    calculation_version: str(e.calculation_version, 'calculation version'), calculated_at: str(e.calculated_at, 'estimate time'),
  };
}

function valuation(value: unknown): GoalUsageValuation {
  const v = obj(value, 'usage valuation');
  return {
    attempt_id: str(v.attempt_id, 'valuation attempt id'),
    ...(v.measurement_fingerprint === undefined ? {} : { measurement_fingerprint: str(v.measurement_fingerprint, 'measurement fingerprint') }),
    state: str(v.state, 'valuation state'), ...(v.kind === undefined ? {} : { kind: str(v.kind, 'valuation kind') }),
    ...(v.reason === undefined ? {} : { reason: str(v.reason, 'valuation reason') }),
    ...(v.estimate === undefined || v.estimate === null ? {} : { estimate: estimate(v.estimate) }),
  };
}

function attempt(value: unknown): GoalAccountingAttempt {
  const a = obj(value, 'accounting attempt');
  const m = obj(a.membership, 'usage membership');
  const opt = (key: string) => optional(a[key], key);
  return {
    membership: { attempt_id: str(m.attempt_id, 'attempt id'), goal_revision: int(m.goal_revision, 'membership revision'), work_role: str(m.work_role, 'work role') },
    operation_id: str(a.operation_id, 'operation id'), trace_id: str(a.trace_id, 'trace id'),
    dispatch_ordinal: int(a.dispatch_ordinal, 'dispatch ordinal'), evidence_count: int(a.evidence_count, 'evidence count'),
    ...(opt('effect_at') === undefined ? {} : { effect_at: opt('effect_at') }),
    ...(opt('dispatched_at') === undefined ? {} : { dispatched_at: opt('dispatched_at') }),
    ...(opt('finished_at') === undefined ? {} : { finished_at: opt('finished_at') }),
    ...(opt('first_evidence_id') === undefined ? {} : { first_evidence_id: opt('first_evidence_id') }),
    ...(opt('latest_evidence_id') === undefined ? {} : { latest_evidence_id: opt('latest_evidence_id') }),
    ...(opt('last_observation_id') === undefined ? {} : { last_observation_id: opt('last_observation_id') }),
    ...(opt('last_observed_at') === undefined ? {} : { last_observed_at: opt('last_observed_at') }),
    ...(opt('usage_evidence_class') === undefined ? {} : { usage_evidence_class: opt('usage_evidence_class') }),
    ...(opt('reason') === undefined ? {} : { reason: opt('reason') }),
    ...(opt('vendor_id') === undefined ? {} : { vendor_id: opt('vendor_id') }),
    ...(opt('account_id') === undefined ? {} : { account_id: opt('account_id') }),
    ...(opt('route_id') === undefined ? {} : { route_id: opt('route_id') }),
    ...(a.route_generation === undefined ? {} : { route_generation: int(a.route_generation, 'route generation') }),
    ...(opt('model_id') === undefined ? {} : { model_id: opt('model_id') }),
    ...(opt('billing_lane_id') === undefined ? {} : { billing_lane_id: opt('billing_lane_id') }),
    ...(opt('intended_class') === undefined ? {} : { intended_class: opt('intended_class') }),
    outcome: str(a.outcome, 'attempt outcome'),
    no_effect_qualified: typeof a.no_effect_qualified === 'boolean' ? a.no_effect_qualified : (() => { throw new Error('Malformed no-effect qualification.'); })(),
    coverage: str(a.coverage, 'attempt coverage'), counters: counters(a.counters),
    valuations: arr(a.valuations, 'attempt valuations').map(valuation),
  };
}

function spend(value: unknown): GoalAccountingSpend {
  const s = obj(value, 'spend projection');
  const optionalNullable = (key: string) => s[key] === undefined ? {} : { [key]: nullableText(s[key], key) };
  return {
    kind: str(s.kind, 'spend kind'), ...(s.currency === undefined ? {} : { currency: str(s.currency, 'spend currency') }),
    ...optionalNullable('amount'), ...optionalNullable('valued_subtotal'), coverage: str(s.coverage, 'spend coverage'),
    ...(s.reason === undefined ? {} : { reason: str(s.reason, 'spend reason') }), estimate_ids: strings(s.estimate_ids, 'estimate ids'),
  };
}

export function parseGoalAccounting(value: unknown): GoalAccountingView {
  const a = obj(value, 'goal accounting');
  const roleTotals = arr(a.role_totals, 'role totals').map((value) => {
    const role = obj(value, 'role total');
    return { work_role: str(role.work_role, 'role'), counters: counters(role.counters), coverage: str(role.coverage, 'role coverage') };
  });
  const breakdowns = arr(a.breakdowns, 'account breakdowns').map((value) => {
    const b = obj(value, 'account breakdown');
    return {
      work_role: str(b.work_role, 'breakdown role'), vendor_id: optional(b.vendor_id, 'vendor id'),
      account_id: optional(b.account_id, 'account id'), route_id: optional(b.route_id, 'route id'),
      route_generation: b.route_generation === undefined ? undefined : int(b.route_generation, 'route generation'),
      model_id: optional(b.model_id, 'model id'), billing_lane_id: optional(b.billing_lane_id, 'billing lane'),
      attempt_ids: strings(b.attempt_ids, 'breakdown attempts'), counters: counters(b.counters), coverage: str(b.coverage, 'breakdown coverage'),
    };
  });
  const elapsed = a.elapsed_seconds;
  const efficiency = obj(a.efficiency, 'efficiency');
  return {
    observed_at: str(a.observed_at, 'accounting observation time'), goal_revision: int(a.goal_revision, 'accounting revision'),
    elapsed_seconds: nullableText(elapsed, 'elapsed seconds'), counters: counters(a.counters),
    coverage: str(a.coverage, 'accounting coverage'), ...(a.reason === undefined ? {} : { reason: str(a.reason, 'accounting reason') }),
    attempts: arr(a.attempts, 'accounting attempts').map(attempt), role_totals: roleTotals,
    breakdowns, spend: arr(a.spend, 'spend entries').map(spend),
    unallocated_attempt_ids: strings(a.unallocated_attempt_ids, 'unallocated attempts'),
    efficiency: { state: str(efficiency.state, 'efficiency state'), ...(efficiency.reason === undefined ? {} : { reason: str(efficiency.reason, 'efficiency reason') }) },
  };
}

export function parseGoalAccountingSnapshot(value: unknown): GoalAccountingSnapshot {
  const s = obj(value, 'completion accounting snapshot');
  return {
    snapshot_id: str(s.snapshot_id, 'snapshot id'), goal_id: str(s.goal_id, 'snapshot goal id'),
    completion_receipt_id: str(s.completion_receipt_id, 'completion receipt id'), goal_revision: int(s.goal_revision, 'snapshot revision'),
    evidence_fingerprint: str(s.evidence_fingerprint, 'evidence fingerprint'),
    ...(s.previous_snapshot_id === undefined ? {} : { previous_snapshot_id: str(s.previous_snapshot_id, 'previous snapshot id') }),
    state: str(s.state, 'snapshot state'), ...(s.reason === undefined ? {} : { reason: str(s.reason, 'snapshot reason') }),
    created_at: str(s.created_at, 'snapshot time'), accounting: parseGoalAccounting(s.accounting),
  };
}

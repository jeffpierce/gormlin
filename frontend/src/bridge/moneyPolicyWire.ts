import type { MoneyLimitRule, MoneyPolicySummary, RequestLimitScope } from './requestPolicyWire';

type Obj = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const obj = (value: unknown, label: string): Obj => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Obj;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (!Number.isSafeInteger(value) || Number(value) < 0) throw new Error(`Malformed ${label}.`);
  return Number(value);
};
const scope = (value: unknown, label: string): RequestLimitScope => {
  const row = obj(value, label);
  return {
    account_id: text(row.account_id, `${label}.account_id`), route_instance_id: text(row.route_instance_id, `${label}.route_instance_id`),
    billing_lane_id: text(row.billing_lane_id, `${label}.billing_lane_id`), intended_class: text(row.intended_class, `${label}.intended_class`),
    ...(row.model_binding_id === undefined ? {} : { model_binding_id: text(row.model_binding_id, `${label}.model_binding_id`) }),
    ...(row.vendor_model_id === undefined ? {} : { vendor_model_id: text(row.vendor_model_id, `${label}.vendor_model_id`) }),
    ...(row.execution_mode === undefined ? {} : { execution_mode: text(row.execution_mode, `${label}.execution_mode`) }),
  };
};
export const moneyScopeKey = (value: RequestLimitScope) => JSON.stringify([value.account_id, value.route_instance_id, value.model_binding_id ?? '', value.vendor_model_id ?? '', value.execution_mode ?? '', value.billing_lane_id, value.intended_class]);
const utc = (value: unknown, label: string): string => {
  const result = text(value, label);
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(result) || !Number.isFinite(Date.parse(result))) throw new Error(`Malformed ${label}; expected UTC.`);
  return result;
};
export const isFiniteMoneyDecimal = (value: string): boolean => value.length <= 128 && /^(?:0|[0-9]+)(?:\.[0-9]+)?$/.test(value);
export const compareMoneyDecimals = (left: string, right: string): number => {
  if (!isFiniteMoneyDecimal(left) || !isFiniteMoneyDecimal(right)) throw new Error('Money values must be finite decimal text.');
  const parts = (raw: string) => {
    const [whole, fraction = ''] = raw.split('.');
    const integerPart = whole.replace(/^0+(?=\d)/, '');
    return { fraction, digits: BigInt(`${integerPart}${fraction}`) };
  };
  const a = parts(left), b = parts(right), scale = Math.max(a.fraction.length, b.fraction.length);
  const av = a.digits * 10n ** BigInt(scale - a.fraction.length), bv = b.digits * 10n ** BigInt(scale - b.fraction.length);
  return av < bv ? -1 : av > bv ? 1 : 0;
};
export const parseMoneyLimitRule = (value: unknown, label = 'money.rule'): MoneyLimitRule => {
  const row = obj(value, label), amount = text(row.limit_amount, `${label}.limit_amount`);
  const currency = text(row.currency, `${label}.currency`), enabled = row.enabled;
  if (!isFiniteMoneyDecimal(amount) || typeof enabled !== 'boolean' || !/^[A-Z]{3}$/.test(currency)) throw new Error(`Malformed ${label} amount, currency, or enabled state.`);
  const start = utc(row.window_start, `${label}.window_start`), end = utc(row.window_end, `${label}.window_end`);
  if (Date.parse(end) <= Date.parse(start)) throw new Error(`Malformed ${label} window.`);
  return { policy_id: text(row.policy_id, `${label}.policy_id`), scope: scope(row.scope, `${label}.scope`), enabled,
    limit_amount: amount, currency, window_start: start, window_end: end,
    ...(row.inactive_reason === undefined ? {} : { inactive_reason: text(row.inactive_reason, `${label}.inactive_reason`) }) };
};
export const parseMoneyPolicySummary = (value: unknown): MoneyPolicySummary => {
  const row = obj(value, 'money.policy.summary');
  if (typeof row.complete !== 'boolean' || typeof row.has_more !== 'boolean' || typeof row.estimate_references_has_more !== 'boolean' || !Array.isArray(row.gaps) || !Array.isArray(row.estimate_references)) throw new Error('Malformed estimated-money summary.');
  const amount = row.amount === null ? null : text(row.amount, 'money.summary.amount');
  const subtotal = text(row.valued_subtotal, 'money.summary.valued_subtotal');
  if (amount !== null && !isFiniteMoneyDecimal(amount) || !isFiniteMoneyDecimal(subtotal) || (row.complete === true) !== (amount !== null)) throw new Error('Malformed estimated-money amount.');
  const gaps = row.gaps.map((value, index) => {
    const gap = obj(value, `money.summary.gaps[${index}]`);
    if (!Array.isArray(gap.sample_attempt_ids)) throw new Error('Malformed estimated-money gap samples.');
    return { reason: text(gap.reason, 'money.summary.gap.reason'), attempt_count: integer(gap.attempt_count, 'money.summary.gap.attempt_count'), sample_attempt_ids: gap.sample_attempt_ids.map((id, sample) => text(id, `money.summary.gap.sample_attempt_ids[${sample}]`)) };
  });
  const references = row.estimate_references.map((value, index) => {
    const ref = obj(value, `money.summary.estimate_references[${index}]`);
    return { attempt_id: text(ref.attempt_id, 'money.estimate.attempt_id'), estimate_id: text(ref.estimate_id, 'money.estimate.estimate_id'), pricing_snapshot_id: text(ref.pricing_snapshot_id, 'money.estimate.pricing_snapshot_id'), measurement_fingerprint: text(ref.measurement_fingerprint, 'money.estimate.measurement_fingerprint') };
  });
  const window_start = utc(row.window_start, 'money.summary.window_start'), window_end = utc(row.window_end, 'money.summary.window_end'), currency = text(row.currency, 'money.summary.currency');
  if (Date.parse(window_end) <= Date.parse(window_start) || !/^[A-Z]{3}$/.test(currency)) throw new Error('Malformed estimated-money summary window or currency.');
  return { scope: scope(row.scope, 'money.summary.scope'), window_start, window_end,
    currency, as_of: utc(row.as_of, 'money.summary.as_of'), revision: integer(row.revision, 'money.summary.revision'),
    amount, valued_subtotal: subtotal, complete: row.complete, scanned_attempts: integer(row.scanned_attempts, 'money.summary.scanned_attempts'),
    valued_attempts: integer(row.valued_attempts, 'money.summary.valued_attempts'), no_effect_attempts: integer(row.no_effect_attempts, 'money.summary.no_effect_attempts'),
    gaps, has_more: row.has_more, estimate_references: references, estimate_reference_count: integer(row.estimate_reference_count, 'money.summary.estimate_reference_count'),
    estimate_references_has_more: row.estimate_references_has_more,
    ...(row.estimate_source_digest === undefined ? {} : { estimate_source_digest: text(row.estimate_source_digest, 'money.summary.estimate_source_digest') }) };
};
export async function moneyPolicySummaryRequest(request: Request, schema: string, payload: { readonly scope: RequestLimitScope; readonly window_start: string; readonly window_end: string; readonly currency: string }): Promise<MoneyPolicySummary> {
  const start = Date.parse(payload.window_start), end = Date.parse(payload.window_end);
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(payload.window_start) || !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(payload.window_end) || !Number.isFinite(start) || !Number.isFinite(end) || end <= start || !/^[A-Z]{3}$/.test(payload.currency)) throw new Error('The estimated-money summary needs an explicit UTC window and currency.');
  const reply = parseMoneyPolicySummary(await request('query', schema, payload as unknown as Record<string, unknown>, [schema], 30_000));
  if (moneyScopeKey(reply.scope) !== moneyScopeKey(payload.scope) || Date.parse(reply.window_start) !== start || Date.parse(reply.window_end) !== end || reply.currency !== payload.currency) throw new Error('The estimated-money summary does not match the requested scope, currency, or UTC window.');
  return reply;
}

import type { UsageGroupValuation, UsageModelValuation, UsageWindowValuation, UsageWindowValuationTotal } from './usageWindowValuationWire';

type Row = Record<string, unknown>;
function row(value: unknown, label: string): Row {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Row;
}
function string(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
}
function count(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed ${label}.`);
  return value as number;
}
function amount(value: unknown, label: string): string | undefined {
  if (value === undefined) return undefined;
  const result = string(value, label);
  if (!/^(0|[1-9]\d*)(?:\.\d+)?$/.test(result)) throw new Error(`Malformed ${label}.`);
  return result;
}
function coverage(value: unknown, label: string): UsageWindowValuationTotal['coverage'] {
  const result = string(value, label);
  if (result !== 'complete' && result !== 'partial' && result !== 'unavailable') throw new Error(`Malformed ${label}.`);
  return result;
}
function total(value: unknown, label: string): UsageWindowValuationTotal {
  const input = row(value, label);
  return {
    currency: input.currency === undefined ? undefined : string(input.currency, `${label}.currency`),
    attempt_count: count(input.attempt_count, `${label}.attempt_count`),
    valued_attempts: count(input.valued_attempts, `${label}.valued_attempts`),
    unpriced_attempts: count(input.unpriced_attempts, `${label}.unpriced_attempts`),
    ...(input.partial_attempts === undefined ? {} : { partial_attempts: count(input.partial_attempts, `${label}.partial_attempts`) }),
    unpriced_reasons: input.unpriced_reasons === undefined ? [] : (() => {
      if (!Array.isArray(input.unpriced_reasons) || input.unpriced_reasons.some((item) => typeof item !== 'string')) throw new Error(`Malformed ${label}.unpriced_reasons.`);
      return input.unpriced_reasons as string[];
    })(),
    valued_subtotal: amount(input.valued_subtotal, `${label}.valued_subtotal`) ?? '0',
    amount: amount(input.amount, `${label}.amount`),
    coverage: coverage(input.coverage, `${label}.coverage`),
  };
}
function model(value: unknown, index: number): UsageModelValuation {
  const label = `usage.window_valuation.models[${index}]`;
  const input = row(value, label);
  const kind = string(input.kind, `${label}.kind`);
  if (kind !== 'estimated_api_cost' && kind !== 'api_equivalent') throw new Error(`Malformed ${label}.kind.`);
  return {
    vendor_id: string(input.vendor_id, `${label}.vendor_id`),
    account_id: string(input.account_id, `${label}.account_id`),
    route_instance_id: string(input.route_instance_id, `${label}.route_instance_id`),
    vendor_model_id: string(input.vendor_model_id, `${label}.vendor_model_id`),
    model_display_name: input.model_display_name === undefined ? undefined : string(input.model_display_name, `${label}.model_display_name`),
    intended_class: string(input.intended_class, `${label}.intended_class`),
    kind,
    service_tier: input.service_tier === undefined ? undefined : string(input.service_tier, `${label}.service_tier`),
    currency: input.currency === undefined ? undefined : string(input.currency, `${label}.currency`),
    attempt_count: count(input.attempt_count, `${label}.attempt_count`),
    valued_attempts: count(input.valued_attempts, `${label}.valued_attempts`),
    unpriced_attempts: count(input.unpriced_attempts, `${label}.unpriced_attempts`),
    ...(input.partial_attempts === undefined ? {} : { partial_attempts: count(input.partial_attempts, `${label}.partial_attempts`) }),
    unpriced_reasons: input.unpriced_reasons === undefined ? [] : (() => {
      if (!Array.isArray(input.unpriced_reasons) || input.unpriced_reasons.some((item) => typeof item !== 'string')) throw new Error(`Malformed ${label}.unpriced_reasons.`);
      return input.unpriced_reasons as string[];
    })(),
    valued_subtotal: amount(input.valued_subtotal, `${label}.valued_subtotal`) ?? '0',
    amount: amount(input.amount, `${label}.amount`),
    coverage: coverage(input.coverage, `${label}.coverage`),
  };
}
function group(value: unknown, index: number): UsageGroupValuation {
  const label = `usage.window_valuation.groups[${index}]`;
  const input = row(value, label);
  const dimension = string(input.dimension, `${label}.dimension`);
  const kind = string(input.kind, `${label}.kind`);
  if (!['provider', 'agent', 'session', 'lane'].includes(dimension) || (kind !== 'estimated_api_cost' && kind !== 'api_equivalent')) throw new Error(`Malformed ${label}.`);
  const vendorIds = input.vendor_ids === undefined ? [] : input.vendor_ids;
  if (!Array.isArray(vendorIds) || vendorIds.some((item) => typeof item !== 'string')) throw new Error(`Malformed ${label}.vendor_ids.`);
  const rateVendorIds = input.rate_vendor_ids === undefined ? [] : input.rate_vendor_ids;
  if (!Array.isArray(rateVendorIds) || rateVendorIds.some((item) => typeof item !== 'string')) throw new Error(`Malformed ${label}.rate_vendor_ids.`);
  return { dimension: dimension as UsageGroupValuation['dimension'], id: string(input.id, `${label}.id`),
    vendor_ids: vendorIds as string[], rate_vendor_ids: rateVendorIds as string[], kind, ...total(input, label) };
}
export function parseUsageWindowValuation(value: unknown): UsageWindowValuation {
  const input = row(value, 'usage.window_valuation');
  if (!Array.isArray(input.models)) throw new Error('Malformed usage.window_valuation.models.');
  return {
    observed_at: string(input.observed_at, 'usage.window_valuation.observed_at'),
    estimated_api_cost: input.estimated_api_cost === undefined ? undefined : total(input.estimated_api_cost, 'usage.window_valuation.estimated_api_cost'),
    api_equivalent: input.api_equivalent === undefined ? undefined : total(input.api_equivalent, 'usage.window_valuation.api_equivalent'),
    models: input.models.map(model),
    // Older hosts send no groups; the tables then say the estimate is unavailable.
    groups: input.groups === undefined ? undefined : Array.isArray(input.groups) ? input.groups.map(group) : (() => { throw new Error('Malformed usage.window_valuation.groups.'); })(),
  };
}

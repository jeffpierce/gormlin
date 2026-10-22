import { Schema } from '../bridge/schemaNames';
import type {
  SubscriptionChargeEvidence,
  SubscriptionChargeHistoryReply,
  SubscriptionChargeInput,
  SubscriptionComparisonClient,
  SubscriptionPeriodComparisonReply,
  SubscriptionPeriodScope,
} from './subscriptionComparisonWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;

function object(value: unknown, label: string): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error(`Subscription ${label} reply is malformed.`);
  return value as Record<string, unknown>;
}

function string(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Subscription ${label} reply is malformed.`);
  return value;
}

function count(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Subscription ${label} reply is malformed.`);
  return value as number;
}

function decimal(value: unknown, label: string): string {
  const result = string(value, label);
  if (result.length > 64 || !/^(0|[1-9]\d*)(?:\.\d+)?$/.test(result)) throw new Error(`Subscription ${label} is not an exact decimal.`);
  return result;
}

function currency(value: unknown, label: string): string {
  const result = string(value, label);
  if (!/^[A-Z]{3}$/.test(result)) throw new Error(`Subscription ${label} is not a three-letter currency.`);
  return result;
}

function utc(value: unknown, label: string): string {
  const result = string(value, label);
  if (!result.endsWith('Z') || !Number.isFinite(Date.parse(result))) throw new Error(`Subscription ${label} is not a UTC timestamp.`);
  return result;
}

function parseScope(row: Record<string, unknown>, expected?: SubscriptionPeriodScope): SubscriptionPeriodScope {
  const scope = {
    account_id: string(row.account_id, 'account_id'),
    vendor_id: string(row.vendor_id, 'vendor_id'),
    period_start: utc(row.period_start, 'period_start'),
    period_end: utc(row.period_end, 'period_end'),
  };
  if (scope.account_id === '' || scope.vendor_id === '' || Date.parse(scope.period_end) <= Date.parse(scope.period_start)) {
    throw new Error('Subscription period scope is empty or reversed.');
  }
  if (expected && (scope.account_id !== expected.account_id || scope.vendor_id !== expected.vendor_id
    || Date.parse(scope.period_start) !== Date.parse(expected.period_start)
    || Date.parse(scope.period_end) !== Date.parse(expected.period_end))) {
    throw new Error('Subscription reply scope does not match the exact requested account and period.');
  }
  return scope;
}

function parseEvidence(value: unknown, expected?: SubscriptionPeriodScope): SubscriptionChargeEvidence {
  const row = object(value, 'charge evidence');
  const scope = parseScope(row, expected);
  return {
    ...scope,
    evidence_id: string(row.evidence_id, 'evidence_id'),
    command_id: string(row.command_id, 'command_id'),
    recorded_by_principal: string(row.recorded_by_principal, 'recorded_by_principal'),
    ...(row.supersedes_evidence_id === undefined ? {} : { supersedes_evidence_id: string(row.supersedes_evidence_id, 'supersedes_evidence_id') }),
    amount: decimal(row.amount, 'amount'),
    currency: currency(row.currency, 'currency'),
    evidence_source: string(row.evidence_source, 'evidence_source'),
    recorded_at: utc(row.recorded_at, 'recorded_at'),
  };
}

function parseHistory(value: unknown, expected: SubscriptionPeriodScope): SubscriptionChargeHistoryReply {
  const row = object(value, 'charge history');
  const scope = parseScope(row, expected);
  if (!Array.isArray(row.evidence)) throw new Error('Subscription charge history evidence is malformed.');
  const evidence = row.evidence.map((item) => parseEvidence(item, expected));
  if (new Set(evidence.map((item) => item.evidence_id)).size !== evidence.length) throw new Error('Subscription charge history repeats an evidence ID.');
  const nextCursor = row.next_cursor === undefined ? '' : string(row.next_cursor, 'next_cursor');
  if (nextCursor.length > 2048) throw new Error('Subscription history cursor is too large.');
  return { ...scope, evidence, ...(nextCursor ? { next_cursor: nextCursor } : {}) };
}

function parseComparison(value: unknown, expected: SubscriptionPeriodScope): SubscriptionPeriodComparisonReply {
  const row = object(value, 'period comparison');
  const scope = parseScope(row, expected);
  if (typeof row.local_usage_scan_complete !== 'boolean' || !Array.isArray(row.api_equivalent_by_currency)) {
    throw new Error('Subscription period coverage is malformed.');
  }
  const counters = object(row.counters, 'usage counters');
  const nullableCount = (key: string): number | null => counters[key] === null ? null : count(counters[key], `counters.${key}`);
  const groups = row.api_equivalent_by_currency.map((value, index) => {
    const item = object(value, `API value ${index}`);
    if (!Array.isArray(item.pricing_snapshot_ids) || item.pricing_snapshot_ids.some((id) => typeof id !== 'string' || id === '')) {
      throw new Error(`Subscription API value ${index} has malformed pricing snapshot references.`);
    }
    const snapshotIDs = item.pricing_snapshot_ids as string[];
    if (new Set(snapshotIDs).size !== snapshotIDs.length) throw new Error('Subscription API value repeats a pricing snapshot reference.');
    return {
      currency: currency(item.currency, `api_equivalent_by_currency[${index}].currency`),
      service_tier: string(item.service_tier, 'service_tier'),
      service_tier_basis: string(item.service_tier_basis, 'service_tier_basis'),
      pricing_snapshot_ids: snapshotIDs,
      known_subtotal: decimal(item.known_subtotal, `api_equivalent_by_currency[${index}].known_subtotal`),
      priced_attempts: count(item.priced_attempts, 'priced_attempts'),
      complete_amount_attempts: count(item.complete_amount_attempts, 'complete_amount_attempts'),
      partial_amount_attempts: count(item.partial_amount_attempts, 'partial_amount_attempts'),
      unknown_amount_attempts: count(item.unknown_amount_attempts, 'unknown_amount_attempts'),
    };
  });
  const groupKeys = groups.map((item) => `${item.currency}\u0000${item.service_tier}\u0000${item.service_tier_basis}`);
  if (new Set(groupKeys).size !== groups.length) throw new Error('Subscription API values repeat an assumption group.');
  return {
    ...scope,
    usage_revision: string(row.usage_revision, 'usage_revision'),
    usage_captured_at: utc(row.usage_captured_at, 'usage_captured_at'),
    local_usage_scan_complete: row.local_usage_scan_complete,
    local_observation_limitation: string(row.local_observation_limitation, 'local_observation_limitation'),
    observed_attempts: count(row.observed_attempts, 'observed_attempts'),
    mismatched_account_attempts: count(row.mismatched_account_attempts, 'mismatched_account_attempts'),
    mismatched_vendor_attempts: count(row.mismatched_vendor_attempts, 'mismatched_vendor_attempts'),
    complete_attempts: count(row.complete_attempts, 'complete_attempts'),
    partial_attempts: count(row.partial_attempts, 'partial_attempts'),
    unknown_attempts: count(row.unknown_attempts, 'unknown_attempts'),
    historical_attempts: count(row.historical_attempts, 'historical_attempts'),
    counters: {
      input_tokens: nullableCount('input_tokens'), output_tokens: nullableCount('output_tokens'),
      cache_read_tokens: nullableCount('cache_read_tokens'), cache_write_tokens: nullableCount('cache_write_tokens'),
      cache_write_5m_tokens: nullableCount('cache_write_5m_tokens'), cache_write_1h_tokens: nullableCount('cache_write_1h_tokens'),
      reasoning_tokens: nullableCount('reasoning_tokens'), total_tokens: nullableCount('total_tokens'),
    },
    api_equivalent_attempts: count(row.api_equivalent_attempts, 'api_equivalent_attempts'),
    api_equivalent_unknown_attempts: count(row.api_equivalent_unknown_attempts, 'api_equivalent_unknown_attempts'),
    api_equivalent_by_currency: groups,
    ...(row.charge_evidence === undefined || row.charge_evidence === null ? {} : { charge_evidence: parseEvidence(row.charge_evidence, expected) }),
    ...(row.charge_evidence_reason === undefined ? {} : { charge_evidence_reason: string(row.charge_evidence_reason, 'charge_evidence_reason') }),
  };
}

export function subscriptionComparisonRequests(request: Request): SubscriptionComparisonClient {
  return {
    async recordSubscriptionCharge(input: SubscriptionChargeInput) {
      return parseEvidence(await request('command', Schema.SubscriptionChargeRecord, { ...input }, [Schema.SubscriptionChargeRecord], 15_000), input);
    },
    async subscriptionChargeHistory(scope, cursor = '') {
      return parseHistory(await request('query', Schema.SubscriptionChargeHistory, { ...scope, limit: 25, ...(cursor ? { cursor } : {}) }, [Schema.SubscriptionChargeHistory], 15_000), scope);
    },
    async compareSubscriptionPeriod(scope) {
      return parseComparison(await request('query', Schema.SubscriptionPeriodCompare, { ...scope }, [Schema.SubscriptionPeriodCompare], 60_000), scope);
    },
  };
}

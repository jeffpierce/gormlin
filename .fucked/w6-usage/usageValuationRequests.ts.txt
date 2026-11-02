import { parsePricingEstimate } from '../pricing/pricingRequests';
import type { UsageAttemptView, UsageAttemptValuation, UsageValuationReply } from './usageWire';

function record(value: unknown, label: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed usage ${label}.`);
  return value as Record<string, unknown>;
}

function requiredString(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed usage ${label}.`);
  return value;
}

export function parseUsageValuation(value: unknown, attempts: readonly UsageAttemptView[]): UsageValuationReply {
  const row = record(value, 'valuation');
  if (!Array.isArray(row.attempts)) throw new Error('Malformed usage valuation attempts.');
  const known = new Set(attempts.map((item) => item.attribution.attempt_id));
  const seen = new Set<string>();
  const values: UsageAttemptValuation[] = row.attempts.map((item, index) => {
    const label = `valuation.attempts[${index}]`;
    const entry = record(item, label);
    const attemptId = requiredString(entry.attempt_id, `${label}.attempt_id`);
    if (!known.has(attemptId) || seen.has(attemptId)) throw new Error('Usage valuation attempt does not match the shown page exactly.');
    seen.add(attemptId);
    const state = requiredString(entry.state, `${label}.state`);
    if (state !== 'estimated' && state !== 'not_applicable' && state !== 'unavailable') {
      throw new Error(`Malformed usage valuation state for attempt ${attemptId}.`);
    }
    const kind = entry.kind === undefined ? undefined : requiredString(entry.kind, `${label}.kind`);
    if (kind !== undefined && kind !== 'api_equivalent' && kind !== 'estimated_api_cost') {
      throw new Error(`Malformed usage valuation kind for attempt ${attemptId}.`);
    }
    const fingerprint = entry.measurement_fingerprint === undefined
      ? undefined : requiredString(entry.measurement_fingerprint, `${label}.measurement_fingerprint`);
    const estimate = entry.estimate === undefined || entry.estimate === null
      ? undefined : parsePricingEstimate(entry.estimate, `${label}.estimate`);
    if (state === 'estimated' && !estimate) throw new Error(`Estimated usage attempt ${attemptId} has no retained estimate.`);
    if (state !== 'estimated' && estimate) throw new Error(`Non-estimated usage attempt ${attemptId} unexpectedly contains an estimate.`);
    if (estimate && (estimate.attempt_id !== attemptId || estimate.kind !== kind
      || estimate.measurement_fingerprint !== fingerprint)) {
      throw new Error(`Usage valuation estimate does not match attempt ${attemptId}.`);
    }
    return {
      attempt_id: attemptId,
      measurement_fingerprint: fingerprint,
      state,
      kind,
      reason: entry.reason === undefined ? undefined : requiredString(entry.reason, `${label}.reason`),
      estimate,
    };
  });
  if (seen.size !== known.size) throw new Error('Usage valuation does not cover every attempt shown on this page.');
  return { observed_at: requiredString(row.observed_at, 'valuation.observed_at'), attempts: values };
}

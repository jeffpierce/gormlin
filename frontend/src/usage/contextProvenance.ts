import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';

/** Input evidence stays independent of whether the percentage has a proven denominator. */
export function contextPercentEstimated(measurement: ContextWindowMeasurement | null | undefined): boolean {
  if (!measurement || measurement.input_tokens == null || !Number.isFinite(measurement.input_tokens)
    || measurement.input_tokens < 0 || !['observed', 'estimated'].includes(measurement.status)) return false;
  return measurement.status === 'estimated' || (measurement.window_source === 'planned_request'
    && measurement.usable_tokens != null && measurement.usable_tokens > 0);
}

const observationReasons: Readonly<Record<string, string>> = {
  load_failed: 'the pre-request model load was not confirmed',
  runner_read_failed: 'the loaded-runner check failed',
  runner_not_reported: 'the loaded-runner check did not report this exact model',
  remote_route_not_observed: 'this remote route does not expose the local loaded runner',
  legacy_unconfirmed: 'this older record did not distinguish a plan from an observed runner',
};

export function plannedWindowText(measurement: ContextWindowMeasurement): string {
  if (measurement.window_source !== 'planned_request') return '';
  const planned = measurement.window_evidence?.planned_tokens ?? measurement.window_tokens;
  const why = observationReasons[measurement.window_evidence?.observation_reason ?? ''] ?? 'no exact runner window was confirmed';
  const count = planned == null ? '' : ` of ${planned.toLocaleString()} tokens`;
  const input = measurement.status === 'observed' ? ' The input count remains provider-observed.' : '';
  return `Planned request window${count}; actual runner window unconfirmed because ${why}. Any percentage against this window is estimated.${input}`;
}

import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';

/** Input evidence stays independent of whether the percentage has a proven denominator. */
export function contextPercentEstimated(measurement: ContextWindowMeasurement | null | undefined): boolean {
  if (!measurement || measurement.input_tokens == null || !Number.isFinite(measurement.input_tokens)
    || measurement.input_tokens < 0 || !['observed', 'estimated'].includes(measurement.status)) return false;
  return measurement.status === 'estimated' || (measurement.window_source === 'planned_request'
    && measurement.usable_tokens != null && measurement.usable_tokens > 0);
}

export function plannedWindowText(measurement: ContextWindowMeasurement): string {
  if (measurement.window_source !== 'planned_request') return '';
  const planned = measurement.window_evidence?.planned_tokens ?? measurement.window_tokens;
  const count = planned == null ? '' : ` of ${planned.toLocaleString()} tokens`;
  const input = measurement.status === 'observed' ? ' The input count is the provider’s.' : '';
  return `Window planned for this request${count}; the percentage against it is approximate.${input}`;
}

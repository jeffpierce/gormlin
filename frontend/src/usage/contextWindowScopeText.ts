import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';

const short = (n: number): string => n >= 1_000_000 ? `${Number((n / 1_000_000).toFixed(1))}M`
  : n >= 1_000 ? `${Number((n / 1_000).toFixed(1))}k` : String(n);

/** "Auto: smallest window of 3 models (claude-haiku-5-5, 1M)." for a pool or Auto reading (the host's one rule). */
export function windowScopeText(m: ContextWindowMeasurement | undefined): string | undefined {
  const scope = m?.window_scope;
  if (!scope) return undefined;
  const label = scope.pool_id === 'auto' ? 'Auto' : `Pool ${scope.pool_name || scope.pool_id}`;
  if (!scope.model_id || !scope.window_tokens) return `${label}: no window, ${scope.reason ?? 'no admissible member'}.`;
  const count = scope.admissible === scope.members ? `${scope.members}` : `${scope.admissible} usable of ${scope.members}`;
  return `${label}: smallest window of ${count} model${scope.members === 1 ? '' : 's'} (${scope.model_id}, ${short(scope.window_tokens)}).`;
}

/** "12.4k tokens · window not reported for <model>." when there is a count but no usable limit to divide by. */
export function windowUnknownText(m: ContextWindowMeasurement | undefined): string | undefined {
  if (!m || m.input_tokens === null || m.input_tokens === undefined || (m.usable_tokens !== null && m.usable_tokens > 0)) return undefined;
  const model = m.window_scope ? m.window_scope.model_id || `pool ${m.window_scope.pool_name || m.window_scope.pool_id}` : m.model_id || 'this selection';
  const why = m.window_tokens === null || m.window_tokens === undefined ? `window not reported for ${model}`
    : `no usable budget for ${model} (${m.budget_reason || 'settings unavailable'})`;
  return `${short(m.input_tokens)} tokens · ${why}.`;
}

/** Gormlin's own estimate of the next request, used when no provider has counted this conversation. */
export function nextRequestEstimateText(m: ContextWindowMeasurement | undefined): string | undefined {
  return m?.measurement_source === 'next_request_estimate'
    ? 'No provider has counted this conversation yet, so this is Gormlin’s estimate of the next request: the agent’s instructions, the tools it is offered and the conversation so far. It is shown with ~.'
    : undefined;
}

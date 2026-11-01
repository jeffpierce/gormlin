import type { ContextWindowMeasurement, ContextWindowSource } from './usageWire';

const windowSources: readonly ContextWindowSource[] = ['route_inventory', 'native_provider', 'vendor_documented', 'configured_window', 'gormlin_default'];

type Row = Record<string, unknown>;
function record(value: unknown): Row {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed usage context_window.');
  return value as Row;
}
function string(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed usage context_window.${label}.`);
  return value;
}
function optionalString(row: Row, key: string): string | undefined {
  if (row[key] === undefined) return undefined;
  const value = string(row[key], key);
  if (!value) throw new Error(`Malformed usage context_window.${key}.`);
  return value;
}
function integer(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed usage context_window.${label}.`);
  return value as number;
}
function nullableInteger(value: unknown, label: string): number | null {
  if (value === null) return null;
  return integer(value, label);
}
function nullableText(row: Row, key: string): string | null | undefined {
  if (row[key] === undefined) return undefined;
  return row[key] === null ? null : string(row[key], key);
}
/** A trained model limit may accompany an operator override or memory-capped runtime window. */
function priceTier(row: Row): Pick<ContextWindowMeasurement, 'window_capped' | 'window_model_limit_tokens' | 'window_price_tier_tokens' | 'window_long_context_opt_in'> {
  const capped = row.window_capped, optIn = row.window_long_context_opt_in;
  if (capped !== undefined && capped !== 'long_context_pricing_tier') throw new Error('Malformed usage context_window.window_capped.');
  if (optIn !== undefined && typeof optIn !== 'boolean') throw new Error('Malformed usage context_window.window_long_context_opt_in.');
  const limit = row.window_model_limit_tokens === undefined ? undefined : integer(row.window_model_limit_tokens, 'window_model_limit_tokens');
  const tier = row.window_price_tier_tokens === undefined ? undefined : integer(row.window_price_tier_tokens, 'window_price_tier_tokens');
  if ((tier !== undefined && limit === undefined) || (limit !== undefined && tier !== undefined && limit <= tier)
    || ((capped !== undefined || optIn === true) && (limit === undefined || tier === undefined)) || (capped !== undefined && optIn === true)) {
    throw new Error('Malformed usage context_window long-context price tier.');
  }
  return { window_capped: capped, window_model_limit_tokens: limit, window_price_tier_tokens: tier, window_long_context_opt_in: optIn === true ? true : undefined };
}

export function parseContextWindowMeasurement(value: unknown): ContextWindowMeasurement {
  const row = record(value);
  const status = string(row.status, 'status');
  if (status !== 'observed' && status !== 'estimated' && status !== 'pending' && status !== 'failed' && status !== 'unavailable') throw new Error('Malformed usage context_window.status.');
  const measurementSource = row.measurement_source === undefined ? undefined : string(row.measurement_source, 'measurement_source');
  if (measurementSource !== undefined && measurementSource !== 'route_inventory' && measurementSource !== 'native_provider' && measurementSource !== 'conversation_estimate') throw new Error('Malformed usage context_window.measurement_source.');
  const budgetSource = row.budget_source === undefined ? undefined : string(row.budget_source, 'budget_source');
  if (budgetSource !== undefined && !['current_configuration', 'accepted_operation', 'historical_request', 'unavailable'].includes(budgetSource)) throw new Error('Malformed usage context_window.budget_source.');
  const budgetReason = optionalString(row, 'budget_reason');
  const budgetConfigRevision = optionalString(row, 'budget_config_revision');
  const budgetOperationID = optionalString(row, 'budget_operation_id');
  const budgetAgentID = optionalString(row, 'budget_standing_agent_id');
  if (budgetSource === undefined && [budgetReason, budgetConfigRevision, budgetOperationID, budgetAgentID].some((item) => item !== undefined)) throw new Error('Usage context_window budget provenance is missing its source.');
  if ((budgetSource === 'current_configuration' || budgetSource === 'accepted_operation') && (!budgetConfigRevision || !budgetAgentID)) throw new Error('Usage context_window budget provenance is incomplete.');
  if (budgetSource === 'current_configuration' && budgetOperationID !== undefined) throw new Error('Current-configuration budget must not carry an operation ID.');
  if (budgetSource === 'accepted_operation' && !budgetOperationID) throw new Error('Accepted-operation budget is missing its operation ID.');
  if (budgetSource === 'unavailable' && !budgetReason) throw new Error('Unavailable context budget is missing its reason.');
  const input = nullableInteger(row.input_tokens, 'input_tokens');
  const windowTokens = nullableInteger(row.window_tokens, 'window_tokens');
  const usableTokens = row.usable_tokens === undefined ? null : nullableInteger(row.usable_tokens, 'usable_tokens');
  const reserveTokens = row.reserve_tokens === undefined ? null : nullableInteger(row.reserve_tokens, 'reserve_tokens');
  const configuredWindow = row.configured_window_tokens === undefined ? null : nullableInteger(row.configured_window_tokens, 'configured_window_tokens');
  if (configuredWindow !== null && configuredWindow <= 0) throw new Error('Malformed configured context window.');
  if (budgetSource === 'unavailable' && (configuredWindow !== null || usableTokens !== null || reserveTokens !== null)) throw new Error('Unavailable context budget must not carry stale budget values.');
  if (status === 'estimated' && measurementSource !== 'conversation_estimate') throw new Error('Estimated context window is missing its estimate source.');
  // Input above the window is a real over-full reading, not malformed data.
  if ((status === 'observed' || status === 'estimated') && (input === null || windowTokens === null || windowTokens <= 0)) throw new Error('Malformed observed context window.');
  if (status !== 'observed' && status !== 'estimated' && (input !== null || windowTokens !== null)) throw new Error('An unmeasured context reading must not carry a measurement.');
  const windowSource = optionalString(row, 'window_source');
  if (windowSource !== undefined && !windowSources.includes(windowSource as ContextWindowSource)) throw new Error('Malformed usage context_window.window_source.');
  const windowSourceReason = optionalString(row, 'window_source_reason');
  const windowSourceVendor = optionalString(row, 'window_source_vendor');
  if (row.window_source_derived !== undefined && typeof row.window_source_derived !== 'boolean') throw new Error('Malformed usage context_window.window_source_derived.');
  if (windowSource === 'vendor_documented' && !windowSourceVendor) throw new Error('Documented context window is missing its vendor.');
  return { budget_source: budgetSource as ContextWindowMeasurement['budget_source'], budget_reason: budgetReason,
    budget_config_revision: budgetConfigRevision, budget_operation_id: budgetOperationID, budget_standing_agent_id: budgetAgentID,
    status, measurement_source: measurementSource, reason: string(row.reason, 'reason'),
    conversation_id: row.conversation_id === undefined ? undefined : string(row.conversation_id, 'conversation_id'),
    input_tokens: input, window_tokens: windowTokens, configured_window_tokens: configuredWindow, usable_tokens: usableTokens, reserve_tokens: reserveTokens,
    window_source: windowSource as ContextWindowSource | undefined, window_source_reason: windowSourceReason, window_source_vendor: windowSourceVendor,
    window_source_derived: row.window_source_derived === true ? true : undefined, ...priceTier(row),
    attempt_id: row.attempt_id === undefined ? undefined : string(row.attempt_id, 'attempt_id'),
    window_attempt_id: row.window_attempt_id === undefined ? undefined : string(row.window_attempt_id, 'window_attempt_id'),
    window_observed_at: nullableText(row, 'window_observed_at'), observation_id: row.observation_id === undefined ? undefined : string(row.observation_id, 'observation_id'),
    request_observation_id: row.request_observation_id === undefined ? undefined : string(row.request_observation_id, 'request_observation_id'),
    provider_observation_id: row.provider_observation_id === undefined ? undefined : string(row.provider_observation_id, 'provider_observation_id'),
    provider_session_id: row.provider_session_id === undefined ? undefined : string(row.provider_session_id, 'provider_session_id'),
    provider_turn_id: row.provider_turn_id === undefined ? undefined : string(row.provider_turn_id, 'provider_turn_id'),
    model_id: row.model_id === undefined ? undefined : string(row.model_id, 'model_id'),
    newer_attempt_id: row.newer_attempt_id === undefined ? undefined : string(row.newer_attempt_id, 'newer_attempt_id'),
    newer_admitted_at: nullableText(row, 'newer_admitted_at'),
    selected_binding_id: row.selected_binding_id === undefined ? undefined : string(row.selected_binding_id, 'selected_binding_id'),
    observed_at: nullableText(row, 'observed_at') };
}

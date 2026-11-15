import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';
import { contextPercentEstimated, plannedWindowText } from './contextProvenance';
import { windowScopeText, windowUnknownText } from './contextWindowScopeText';

const unmeasuredReasons: Readonly<Record<string, string>> = {
  estimate_target_unavailable: 'The selected conversation or model cannot be qualified for an estimate.',
  estimate_coordinate_changed: 'The conversation changed while its next-request view was being read. Refresh to read the current head.',
  estimate_active_operation: 'Work is active in this conversation; its next-request context cannot yet be counted coherently.',
  estimate_native_context_unavailable: 'Retained provider-owned context is not visible to the host. No local occupancy estimate is available.',
  estimate_checkpoint_unavailable: 'The saved context summary could not be read for this conversation head.',
  estimate_configuration_changed: 'The configuration changed or could not be read during estimation. Refresh to try again.',
  estimate_preparation_unavailable: 'The next request could not be prepared for a local estimate.',
  estimate_cancelled: 'The local context estimate was cancelled.',
  estimate_timeout: 'The local context estimate timed out.',
  conversation_not_selected: 'No conversation is selected.',
  no_request_observed: 'No provider request has completed in this conversation yet.',
  request_in_progress: 'The latest provider request is still running.',
  prior_context_read_failed: 'The new request is running, but its retained context measurement could not be read.',
  prior_context_scope_mismatch: 'The retained context measurement could not be matched to this conversation.',
  request_usage_unavailable: 'The latest provider request did not report complete input usage.',
  model_input_limit_unavailable: 'The provider model inventory did not report an input token limit.',
  model_inventory_unavailable: 'The model inventory is unavailable.',
  route_inventory_unavailable: 'The selected route has no model inventory reader.',
  route_inventory_stale: 'The selected route model inventory is stale. Refresh models to check again.',
  binding_inventory_stale: 'The selected model inventory is stale. Refresh models to check again.',
  selected_route_model_unverified: 'The selected model has not been confirmed by a current inventory.',
  selected_route_model_mismatch: 'The latest request used a different model or account. Send a message with the current selection to measure it.',
  selected_binding_mismatch: 'The latest request used a different model or account. Send a message with the current selection to measure it.',
  selected_binding_not_current: 'The selected model record is no longer current.',
  request_window_not_reconciled: 'The latest request cannot be matched to the refreshed model inventory.',
  request_window_unavailable: 'The saved request did not include a verified model input window.',
  request_window_read_failed: 'The saved model window for this operation could not be read.',
  native_turn_window_unavailable: 'This agent route did not report a context window limit.',
  native_turn_usage_unavailable: 'This agent route did not report complete input usage.',
  native_turn_observation_identity_unavailable: 'The exact native provider usage event could not be identified.',
  usage_read_failed: 'The saved request usage could not be read.',
  usage_reader_unavailable: 'Request usage is unavailable from this host.',
  query_failed: 'The usage query failed.',
  window_unknown: 'No window applies to this selection.',
  pool_member_not_listed: 'The pool member with the tightest usable capacity has no current model listing.',
  pool_choice_not_resolved_to_member: 'A pool or Auto choice must be measured against one of its members.',
};

function budgetText(measurement: ContextWindowMeasurement): string {
  const configured = measurement.configured_window_tokens;
  const amount = configured == null ? null : `${configured.toLocaleString()} tokens`;
  switch (measurement.budget_source) {
    case 'current_configuration':
      return amount === null ? 'No optional agent preparation window is set in the current configuration;' :
        `Current configuration sets this agent’s preparation window to ${amount} (cannot increase the provider limit);`;
    case 'accepted_operation':
      return amount === null ? 'This operation has no optional agent preparation window;' :
        `This operation’s accepted agent preparation window is ${amount} (cannot increase the provider limit);`;
    case 'historical_request':
      return amount === null ? 'No optional agent preparation window was recorded for that request;' :
        `That request used an agent preparation window of ${amount} (cannot increase the provider limit);`;
    case 'unavailable':
      return `Agent preparation budget unavailable (${measurement.budget_reason?.replace(/_/g, ' ') ?? 'reason unavailable'});`;
    default:
      return amount === null ? '' : `agent-configured window ${amount} (cannot increase the provider limit);`;
  }
}

const unreportedReasons = new Set(['model_input_limit_unavailable', 'native_turn_window_unavailable']);
const windowCauses: Readonly<Record<string, string>> = {
  ollama_kv_cache_memory_cap: 'the full trained context would exceed this machine’s KV-cache memory allowance',
  ollama_kv_cache_cap_unreported: 'Gormlin could not estimate this machine’s KV-cache memory allowance from the model facts',
  ollama_default_window: 'Gormlin could not size this model’s window safely, so Ollama’s own default is in use',
  operator_configured_override: 'you set this window in the operator configuration',
  model_input_limit_unavailable: 'this model’s real limit isn’t reported',
  native_turn_window_unavailable: 'this agent route didn’t report the model’s limit',
  route_inventory_stale: 'the model list is stale — Refresh models to read the real limit',
  binding_inventory_stale: 'the model list is stale — Refresh models to read the real limit',
  selected_binding_not_current: 'the selected model record isn’t current — Refresh models to read the real limit',
  selected_route_model_unverified: 'the model was chosen without a current model list confirming it — Refresh models and choose it again to read its real limit',
  route_inventory_unavailable: 'this route has no model list to read the limit from',
  model_inventory_unavailable: 'the model list is unavailable',
  request_window_read_failed: 'the saved model limit for this operation couldn’t be read',
};

/** Why the provider's own limit was not used, as a lowercase clause. */
function windowCause(measurement: ContextWindowMeasurement): string {
  const reason = measurement.window_source_reason ?? 'model_input_limit_unavailable';
  return windowCauses[reason] ?? `the model’s limit couldn’t be read (${reason.replace(/_/g, ' ')})`;
}

/** Whose choice is in force: this conversation's own, or the account setting it follows. */
const conversationChose = (measurement: ContextWindowMeasurement): boolean =>
  measurement.window_choice === 'price_line' || measurement.window_choice === 'full' || measurement.window_full_source === 'conversation';
const windowChangeText = (measurement: ContextWindowMeasurement): string => conversationChose(measurement)
  ? 'Chosen for this conversation; change it under Context window above.'
  : 'Following this account’s setting; change it for this conversation under Context window above, or for the account in Admin → Providers.';

/** The long-context price-tier cap (default) or the full window past it, in plain words. */
function priceTierText(measurement: ContextWindowMeasurement): string {
  const limit = measurement.window_model_limit_tokens, tier = measurement.window_price_tier_tokens;
  if (limit === undefined || tier === undefined) return '';
  const vendor = measurement.window_source_vendor ?? 'the provider';
  if (measurement.window_capped === 'long_context_pricing_tier') {
    return `Window capped at ${tier.toLocaleString()} tokens to stay under ${vendor}’s long-context price tier (model limit ${limit.toLocaleString()}). ${windowChangeText(measurement)}`;
  }
  return measurement.window_long_context_opt_in
    ? `${conversationChose(measurement) ? 'This conversation' : 'This account'} uses the model’s full ${limit.toLocaleString()}-token window; past ${tier.toLocaleString()} input tokens ${vendor} bills the whole request at its long-context rate. ${windowChangeText(measurement)}`
    : '';
}

/** Plain words for where the meter's window came from. */
export function windowSourceText(measurement: ContextWindowMeasurement): string {
  const source = windowOriginText(measurement), tier = priceTierText(measurement);
  return source && tier ? `${source} ${tier}` : source || tier;
}

function windowOriginText(measurement: ContextWindowMeasurement): string {
  const reason = measurement.window_source_reason ?? 'model_input_limit_unavailable';
  switch (measurement.window_source) {
    case 'route_inventory': return 'Window from the provider’s model list.';
    case 'planned_request': return plannedWindowText(measurement);
    case 'native_provider':
      if (reason === 'ollama_kv_cache_memory_cap' && measurement.window_tokens !== null && measurement.window_model_limit_tokens !== undefined) {
        return `Last observed runner window: ${measurement.window_tokens.toLocaleString()} of ${measurement.window_model_limit_tokens.toLocaleString()}: the KV cache for the full window would not fit in this machine’s memory.`;
      }
      if (reason === 'ollama_kv_cache_cap_unreported' && measurement.window_tokens !== null) {
        return `Last observed runner window: the trained ${measurement.window_tokens.toLocaleString()}-token context; Gormlin could not estimate the KV-cache memory cap from the available model facts.`;
      }
      if (reason === 'ollama_default_window' && measurement.window_tokens !== null) {
        return `Last observed runner window: Ollama’s own default of ${measurement.window_tokens.toLocaleString()} tokens: Gormlin could not size this model’s window safely. Set a Context window in Admin to choose one.`;
      }
      return 'Window reported by the agent route for this turn.';
    case 'vendor_documented': return `Window from ${measurement.window_source_vendor ?? 'the vendor'}’s docs${measurement.window_source_derived
      ? ' (derived: the page’s documented context window minus max output tokens; it states no maximum input)' : ''}; ${unreportedReasons.has(reason)
      ? 'the provider’s model list doesn’t report it' : windowCause(measurement)}.`;
    case 'configured_window': return reason === 'operator_configured_override' && measurement.window_tokens !== null
      ? `Window set by you to ${measurement.window_tokens.toLocaleString()} tokens${measurement.window_model_limit_tokens !== undefined
        ? ` (model limit ${measurement.window_model_limit_tokens.toLocaleString()})` : ''}.`
      : `Window from your setting; ${windowCause(measurement)}.`;
    case 'gormlin_default': return `Gormlin default — ${windowCause(measurement)}. Compaction runs against this default window.`;
    default: return '';
  }
}

/** A quiet one-time notice next to the meter, keyed by its cause, or undefined. */
export function contextWindowNotice(measurement: ContextWindowMeasurement): { readonly key: string; readonly text: string } | undefined {
  const model = measurement.model_id || 'This model';
  if (measurement.window_source === 'planned_request') {
    return { key: `planned:${measurement.window_tokens}:${measurement.window_evidence?.observation_reason ?? 'unconfirmed'}`, text: `${model}: ${plannedWindowText(measurement)}` };
  }
  if (measurement.window_source_reason === 'ollama_kv_cache_memory_cap' && measurement.window_tokens !== null &&
    measurement.window_model_limit_tokens !== undefined) {
    return { key: `ollama-kv-cache:${measurement.window_tokens}:${measurement.window_model_limit_tokens}`,
      text: `${model}: the last observed runner window was ${measurement.window_tokens.toLocaleString()} of ${measurement.window_model_limit_tokens.toLocaleString()} tokens: the KV cache for the full window would not fit in this machine’s memory.` };
  }
  if (measurement.window_source_reason === 'ollama_default_window' && measurement.window_tokens !== null) {
    return { key: `ollama-default-window:${measurement.window_tokens}`,
      text: `${model}: the last observed runner window was Ollama’s own default of ${measurement.window_tokens.toLocaleString()} tokens: Gormlin could not size its window safely. Set a Context window in Admin to choose one.` };
  }
  if (measurement.window_source_reason === 'ollama_kv_cache_cap_unreported' && measurement.window_tokens !== null) {
    return { key: 'ollama-kv-cache-unreported',
      text: `${model}: the last observed runner window was its trained ${measurement.window_tokens.toLocaleString()}-token context. Gormlin could not estimate the KV-cache memory cap because model facts were unavailable.` };
  }
  if (measurement.window_source === 'gormlin_default') {
    const reason = measurement.window_source_reason ?? 'model_input_limit_unavailable';
    const tokens = measurement.window_tokens?.toLocaleString() ?? 'not reported';
    return { key: `default:${reason}`, text: unreportedReasons.has(reason)
      ? `${model}’s context limit isn’t reported; compacting at Gormlin’s default (${tokens} tokens).`
      : `${model}: ${windowCause(measurement)}; compacting at Gormlin’s default (${tokens} tokens) meanwhile.` };
  }
  if (measurement.budget_reason === 'usable_budget_unavailable' && measurement.input_tokens !== null) {
    return { key: 'compaction-off', text: `Automatic compaction is off for ${model}: the context compaction settings leave no usable budget for this window. Check Admin → General → Context compaction.` };
  }
  const tier = measurement.window_price_tier_tokens;
  if (measurement.window_long_context_opt_in && tier !== undefined && measurement.input_tokens !== null && measurement.input_tokens > tier) {
    return { key: `long-context:${tier}`, text: `${model} is past ${tier.toLocaleString()} input tokens: ${measurement.window_source_vendor ?? 'the provider'} bills these requests at its long-context rate. Change this under Context window in Token usage.` };
  }
  return undefined;
}

function windowLabel(measurement: ContextWindowMeasurement): string {
  if (measurement.window_capped === 'long_context_pricing_tier') return 'long-context price-tier window';
  switch (measurement.window_source) {
    case 'vendor_documented': return measurement.window_source_derived ? 'derived documented input limit' : 'documented input limit';
    case 'native_provider': return 'observed runtime window';
    case 'planned_request': return 'unconfirmed planned window';
    case 'configured_window': return 'configured window';
    case 'gormlin_default': return 'Gormlin default window';
    default: return 'raw provider input limit';
  }
}

function usableText(measurement: ContextWindowMeasurement): string {
  if (measurement.usable_tokens === null) return 'usable context budget unavailable';
  const capped = measurement.budget_reason === 'reserve_capped_at_half_window'
    ? ' (capped at half this window so automatic compaction keeps room to work)' : '';
  return `${measurement.usable_tokens.toLocaleString()} usable tokens after a ${measurement.reserve_tokens?.toLocaleString() ?? 'not reported'} token reserve${capped}`;
}

export function contextMeasurementText(measurement: ContextWindowMeasurement, options: { readonly nativeAgent?: boolean } = {}): string {
  const scope = windowScopeText(measurement);
  const unknown = windowUnknownText(measurement);
  if (unknown && (measurement.status === 'observed' || measurement.status === 'estimated')) return [scope, unknown, plannedWindowText(measurement)].filter(Boolean).join(' ');
  const source = [scope, windowSourceText(measurement)].filter(Boolean).join(' ');
  const text = measurementText(measurement);
  if (measurement.status !== 'observed' && measurement.status !== 'estimated') {
    // Ordinary routes compact on Gormlin's own estimate of the prepared request
    // until the provider reports usage (message.context_preparation_decision
    // logs measurement_source=local_estimate).
    return options.nativeAgent || measurement.reason === 'conversation_not_selected' ? text
      : `${text} Until the provider reports usage, automatic compaction uses Gormlin’s own estimate of this conversation.`;
  }
  return source ? `${source} ${text}` : text;
}

function measurementText(measurement: ContextWindowMeasurement): string {
  const budget = budgetText(measurement);
  if (measurement.status === 'estimated' && measurement.input_tokens !== null && measurement.window_tokens !== null) {
    const how = measurement.measurement_source === 'next_request_estimate'
      ? 'No usable provider count is available; this is Gormlin’s estimate of the next prepared request (instructions, advertised tools, saved summary and uncovered provider-view history).'
      : measurement.reason === 'cross_model_estimate'
      ? 'Estimated from the last observed request, which used a different model or account; the selected model has not been measured yet.'
      : measurement.reason === 'in_progress_estimate'
        ? 'Estimated from an earlier observed request while the latest request is still running; the selected model has not been measured yet.'
        : 'Estimated from an earlier observed request because the latest request did not report complete input usage.';
    const usable = usableText(measurement);
    return `${how} Not an observation for this model: ${measurement.input_tokens.toLocaleString()} input tokens; selected model ${windowLabel(measurement)} ${measurement.window_tokens.toLocaleString()} tokens; ${usable}${measurement.model_id ? ` for ${measurement.model_id}` : ''}${measurement.observed_at ? `; input count observed at ${measurement.observed_at}` : ''}.`;
  }
  if (measurement.status === 'observed' && measurement.input_tokens !== null && measurement.window_tokens !== null) {
    const pending = measurement.newer_attempt_id
      ? `A newer request is running without usable usage yet${measurement.newer_admitted_at ? ` (accepted ${measurement.newer_admitted_at})` : ''}. Showing the previous measured request, not current live occupancy. ` : '';
    const provenance = measurement.reason === 'last_provider_request_historical' || measurement.reason === 'last_native_turn_historical'
      ? 'Input usage is retained from the saved provider request. ' : '';
    const windowEvidence = measurement.reason === 'last_provider_request_retained_window'
      ? `The model limit is retained from an earlier request in this same operation (${measurement.window_attempt_id})${measurement.window_observed_at ? `, observed at ${measurement.window_observed_at}` : ''}; input usage is from the latest request. `
      : measurement.reason === 'last_provider_request_inventory_window'
        ? `Input usage is from the last request; the model limit is from the last successful inventory observation${measurement.window_observed_at ? ` at ${measurement.window_observed_at}` : ''}. `
        : measurement.window_observed_at ? `Model limit observed at ${measurement.window_observed_at}. ` : '';
    // measurement_source names the occupancy evidence; window_source names the window.
    const source = measurement.measurement_source !== 'native_provider' ? ''
      : measurement.window_source === undefined || measurement.window_source === 'native_provider'
        ? 'Context window and input usage came from the exact native provider turn. '
        : 'Input usage came from the exact native provider turn. ';
    const usable = usableText(measurement);
    const estimate = contextPercentEstimated(measurement) ? 'Percentage estimated from an unconfirmed planned window; input count is observed. ' : '';
    return `${pending}${source}${provenance}${windowEvidence}${estimate}Last observed request: ${measurement.input_tokens.toLocaleString()} input tokens; ${windowLabel(measurement)} ${measurement.window_tokens.toLocaleString()} tokens; ${budget ? `${budget} ` : ''}${usable}${measurement.model_id ? ` for ${measurement.model_id}` : ''}${measurement.observed_at ? ` at ${measurement.observed_at}` : ''}.`;
  }
  return `Context ${measurement.status}: ${unmeasuredReasons[measurement.reason] ?? `The host recorded ${measurement.reason.replace(/_/g, ' ')}.`}${budget ? ` ${budget}` : ''}`;
}

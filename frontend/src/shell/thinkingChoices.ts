import type { EffortChoice, ModelCapabilities, ThinkingValue } from '../bridge/modelCapabilities';

export type ThinkingSource = 'chat_override' | 'agent_default' | 'admin_default' | 'advertised_default' | 'first_value'
  | 'no_thinking' | 'no_selectable_values' | 'facts_unavailable';

/** What the Effort chip shows for a model whose provider reports its own thinking control. */
export interface ThinkingResolution {
  readonly options: readonly EffortChoice[];
  readonly selected: string;
  readonly source: ThinkingSource;
  readonly advertised: readonly string[];
}

export const NO_THINKING_VALUE = '__no_thinking';
const cap = (text: string): string => text.charAt(0).toUpperCase() + text.slice(1);
const labelOf = (item: ThinkingValue): string => item.type === 'boolean' ? (item.value === 'true' ? 'On' : 'Off') : cap(item.value);
const isOllama = (routeTypeId: string | undefined): boolean => (routeTypeId ?? '').startsWith('RT-OLLAMA-');

/**
 * Ollama advertises its thinking control per model (/api/show). Returns null when the
 * composer should keep the generic effort menu (other providers, or facts not observed).
 * The selected value is what the host sends (internal/provider/ollama/request_thinking.go):
 * a valid chat override, else the agent or Admin level when it is an advertised value,
 * else nothing is sent and Ollama applies the model's advertised default (or, without one,
 * the first value that turns thinking on). Stale overrides (e.g. provider_default) are ignored.
 */
export function resolveThinkingChip(routeTypeId: string | undefined, capabilities: ModelCapabilities | undefined,
  inventoryObserved: boolean, chatOverride: string, inherited?: { readonly value: string; readonly source: 'agent' | 'admin' }): ThinkingResolution | null {
  if (!isOllama(routeTypeId)) return null;
  const thinking = capabilities?.thinking;
  const values = thinking?.values ?? [];
  if (values.length === 0) {
    if (!inventoryObserved) return null;
    const selectable = thinking?.supported === true;
    if (thinking === undefined) {
      // No thinking facts at all: Ollama's model details were not read, which is not "no support".
      return { options: [{ value: NO_THINKING_VALUE, label: 'Model default',
        disabledReason: 'Gormlin could not read this model\'s thinking facts from Ollama, so no think setting is sent and Ollama applies the model\'s own default. Refresh models in Admin › Providers to read them again.' }],
      selected: NO_THINKING_VALUE, source: 'facts_unavailable', advertised: [] };
    }
    const reason = selectable
      ? 'Ollama reports thinking for this model but advertises no selectable values.'
      : 'Ollama reports no thinking support for this model, so no think setting is sent.';
    return { options: [{ value: NO_THINKING_VALUE, label: selectable ? 'Model-managed' : 'No thinking', disabledReason: reason }],
      selected: NO_THINKING_VALUE, source: selectable ? 'no_selectable_values' : 'no_thinking', advertised: [] };
  }
  const options = values.map((item) => ({ value: item.value, label: labelOf(item) }));
  const advertised = values.map((item) => item.value);
  const has = (value: string | undefined): value is string => value !== undefined && advertised.includes(value);
  if (chatOverride !== '' && has(chatOverride)) return { options, selected: chatOverride, source: 'chat_override', advertised };
  // Any chat override wins on the host (seam.ResolveEffort), even one Ollama does not
  // advertise; that sends nothing, so the inherited level only applies without one.
  if (chatOverride === '' && inherited && has(inherited.value)) {
    return { options, selected: inherited.value, source: inherited.source === 'agent' ? 'agent_default' : 'admin_default', advertised };
  }
  const advertisedDefault = thinking?.default?.value;
  if (has(advertisedDefault)) return { options, selected: advertisedDefault, source: 'advertised_default', advertised };
  const on = values.find((item) => item.type === 'string' || item.value === 'true') ?? values[0];
  return { options, selected: on.value, source: 'first_value', advertised };
}

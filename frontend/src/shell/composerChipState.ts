import type { RouteModelChoice } from './routeModelChoice';
import type { ResolvedPermissionTier } from '../bridge/permissionTierProjection';
import { resolveThinkingChip, type ThinkingResolution } from './thinkingChoices';
import { poolEffortChip } from './poolEffortChip';
import { levelsBasisNote, noEffortReason, unsentSettingNote } from './effortBasisNote';
import { advertisedEffort, effortChoices, resolveConcreteEffort, type AdvertisedEffort, type ConcreteEffortSource, type EffortChoice, type ModelCapabilities } from '../bridge/modelCapabilities';

export const NO_EFFORT_VALUE = '__no_effort';

export interface EffortResolution {
  readonly advertised: AdvertisedEffort;
  readonly selected: string;
  readonly source: ConcreteEffortSource;
  /** Where the levels came from, as the host logs effort_basis: a basis kind, "provider" or "none". */
  readonly basis: string;
}

/** The agent/Admin default with the chat override left out, as read back by the host. */
export interface InheritedEffort { readonly value: string; readonly source: 'agent' | 'admin' }

export interface ComposerChipState {
  /** The concrete level shown (and sent): the one the host's request-settings capture resolves to. */
  readonly effortLevel: string | null;
  readonly effortOverride: string;
  readonly effortSource: 'chat' | 'agent' | 'admin' | 'model' | 'fallback';
  /** Set when the model's own advertised thinking control replaces the generic effort menu. */
  readonly thinking: ThinkingResolution | null;
  /** Set for non-Ollama routes; feeds composer.effort_resolved. */
  readonly effort: EffortResolution | null;
  readonly effortOptions: readonly EffortChoice[];
  /** The Go-resolved permission tier shown for the next turn, or null when unavailable. */
  readonly accessTier: ResolvedPermissionTier | null;
}

/**
 * Effort readback: a model with advertised levels always shows one concrete level (never a "default"
 * entry), chosen by resolveConcreteEffort, the same rule the host applies when it captures the request.
 * A model with none shows a disabled "No effort control" whose tooltip names the cause. Each option's
 * note says where Gormlin got the levels and whether a configured effort is not sent as set.
 * Access reflects the Go-resolved permission tier that send.go freezes for the next turn.
 */
export function composerChipState(effort: string | null, effortOverride: string, effortSource: ComposerChipState['effortSource'], routeChoice?: RouteModelChoice | null, capabilities?: ModelCapabilities, inventoryObserved = false, inherited?: InheritedEffort, accessTier?: ResolvedPermissionTier | null, poolEffort?: readonly string[]): ComposerChipState {
  const access = accessTier ?? null;
  const pool = routeChoice?.pool_id ? poolEffortChip(poolEffort, NO_EFFORT_VALUE) : null;
  if (pool) return { ...pool, accessTier: access };
  const fallback: InheritedEffort = inherited ?? { value: effortSource === 'chat' ? '' : (effort ?? ''), source: effortSource === 'agent' ? 'agent' : 'admin' };
  const thinking = resolveThinkingChip(routeChoice?.route_type_id, capabilities, inventoryObserved, effortOverride, fallback);
  if (thinking) {
    const source = thinking.source === 'chat_override' ? 'chat' : thinking.source === 'agent_default' ? 'agent'
      : thinking.source === 'admin_default' ? 'admin' : 'model';
    return { effortLevel: thinking.selected, effortOverride: thinking.selected, thinking, effort: null, effortOptions: thinking.options,
      effortSource: source, accessTier: access };
  }
  const advertised = advertisedEffort(capabilities);
  const modelId = routeChoice?.vendor_model_id ?? '';
  const basis = capabilities?.effort?.basis;
  const basisName = basis?.kind ?? (capabilities?.effort ? 'provider' : 'none');
  if (advertised.levels.length === 0) {
    const reason = [noEffortReason(modelId, basis, inventoryObserved || capabilities !== undefined),
      unsentSettingNote(effortOverride, fallback, '', [])].filter(Boolean).join(' ');
    return { effortLevel: NO_EFFORT_VALUE, effortOverride: NO_EFFORT_VALUE, thinking: null, effortSource: 'model',
      effort: { advertised, selected: '', source: 'none', basis: basisName },
      effortOptions: [{ value: NO_EFFORT_VALUE, label: 'No effort control', disabledReason: reason }], accessTier: access };
  }
  const resolved = resolveConcreteEffort(advertised, effortOverride, fallback.value, fallback.source);
  const note = [levelsBasisNote(modelId, basis, advertised.levels),
    unsentSettingNote(effortOverride, fallback, resolved.value, advertised.levels)].filter(Boolean).join(' ');
  return { effortLevel: resolved.value, effortOverride: resolved.value, thinking: null,
    effort: { advertised, selected: resolved.value, source: resolved.source, basis: basisName },
    effortOptions: effortChoices(capabilities).map((choice) => note ? { ...choice, note } : choice),
    effortSource: resolved.source === 'none' ? 'model' : resolved.source, accessTier: access };
}

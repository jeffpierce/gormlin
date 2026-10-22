import type { ProviderTopologyPayload } from '../bridge/providerAdminWire';
import type { RouteModelChoice } from './routeModelChoice';
import type { ComposerModelOption } from './useComposerModelOptions';

export interface AgentModelPreference {
  readonly agentId: string;
  readonly modelId: string;
  readonly configRevision: number;
}

export interface AgentPreferenceChoice {
  readonly conversationId: string;
  readonly agentId: string;
  readonly choice: RouteModelChoice;
}

export interface AgentPreferenceResolution {
  readonly choice: AgentPreferenceChoice | null;
  readonly reason: string;
}

const none: AgentPreferenceResolution = { choice: null, reason: '' };
const coordinateKey = (choice: RouteModelChoice) => JSON.stringify([
  choice.account_id, choice.route_instance_id, choice.execution_mode, choice.vendor_model_id,
]);

// A model name may fill only the model part of a qualified Chat option. It
// cannot silently choose an account, payer, route, or execution mode.
export function resolveAgentModelPreference(options: readonly ComposerModelOption[], view: ProviderTopologyPayload | null,
  preference: AgentModelPreference | null, conversationId: string | null, agentId: string | null,
  inventoryReady: boolean, stale: boolean): AgentPreferenceResolution {
  if (!preference || !conversationId || !agentId || preference.agentId !== agentId || !preference.modelId.trim()) return none;
  if (!inventoryReady || stale || !view || preference.configRevision !== view.config_revision
    || view.runtime_state !== 'active' || view.runtime_revision !== view.config_revision) return none;
  const candidates = new Map<string, RouteModelChoice>();
  for (const option of options) {
    const choice = option.routeModel;
    if (!choice || option.modelId !== preference.modelId || option.unavailableReason
      || option.key.startsWith('saved:') || choice.explicit_unverified
      || choice.configuration_revision !== view.config_revision) continue;
    const route = view.routes.find((item) => item.route_instance_id === choice.route_instance_id
      && item.account_id === choice.account_id && item.route_type_id === choice.route_type_id);
    if (!route?.enabled || route.generation !== choice.route_generation
      || route.credential_reference_id !== choice.credential_reference_id
      || route.billing_lane_id !== choice.billing_lane_id || !route.execution_modes.includes(choice.execution_mode)
      || !view.accounts.some((account) => account.account_id === choice.account_id && account.enabled)
      || !view.resources.some((resource) => resource.route_instance_id === choice.route_instance_id
        && resource.generation === choice.route_generation && resource.active
        && resource.credential_generation === choice.credential_generation)) continue;
    candidates.set(coordinateKey(choice), choice);
  }
  if (candidates.size === 1) return {
    choice: { conversationId, agentId, choice: candidates.values().next().value! }, reason: '',
  };
  return { choice: null, reason: candidates.size > 1
    ? `Preferred model ${preference.modelId} is available through several accounts, routes, or modes. Choose one here.`
    : `Preferred model ${preference.modelId} is not in a current active route. Refresh models or choose one here.` };
}

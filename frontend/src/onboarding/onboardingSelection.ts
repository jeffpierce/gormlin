import type { ProviderTopologyPayload, ProviderTopologyRoute } from '../bridge/providerAdminWire';
import { validRouteModelChoice, type RouteModelChoice } from '../bridge/routeModelChoiceWire';
import type { SourceModelsReply } from '../bridge/sourceModelsWire';
import type { ProviderRouteId } from '../providers/providerRoutes';

const fail = (): never => { throw Object.assign(new Error('The exact provider route observation is incomplete.'), { code: 'onboarding_route_identity_unobserved' }); };
export function onboardingModelSelection(inventory: SourceModelsReply, route: ProviderTopologyRoute, model: string,
  mode: RouteModelChoice['execution_mode']): RouteModelChoice {
  if (!inventory.inventory_observed || !inventory.models.some((row) => row.id === model)
    || inventory.account_id !== route.account_id || inventory.route_instance_id !== route.route_instance_id
    || inventory.route_type_id !== route.route_type_id || inventory.credential_reference_id !== route.credential_reference_id
    || !route.execution_modes.includes(mode) || !route.billing_lane_id || !route.enabled) return fail();
  const choice: RouteModelChoice = { account_id: route.account_id, route_instance_id: route.route_instance_id,
    route_type_id: route.route_type_id, credential_reference_id: route.credential_reference_id, billing_lane_id: route.billing_lane_id,
    vendor_model_id: model, execution_mode: mode, route_generation: inventory.route_generation,
    credential_generation: inventory.credential_generation, configuration_revision: inventory.config_revision,
    observation_id: inventory.observation_id };
  if (!validRouteModelChoice(choice)) return fail();
  return choice;
}
export function desiredDefaultPresent(choice: RouteModelChoice | null, topology: ProviderTopologyPayload): boolean {
  return Boolean(choice && topology.routes.some((route) => route.enabled && route.account_id === choice.account_id
    && route.route_instance_id === choice.route_instance_id && route.route_type_id === choice.route_type_id
    && route.credential_reference_id === choice.credential_reference_id && route.billing_lane_id === choice.billing_lane_id
    && route.execution_modes.includes(choice.execution_mode)));
}
/** Presentation route for an existing canonical desired descriptor. */
export function onboardingProviderRoute(type: string): ProviderRouteId | undefined {
  switch (type) {
    case 'anthropic.subscription.messages': return 'claude-subscription';
    case 'anthropic.api.messages': return 'claude-api';
    case 'openai.subscription.app-server': return 'openai-codex';
    case 'openai.api.http': return 'openai-api';
    case 'gemini.api.generate-content': return 'gemini-api';
    case 'ollama.subscription.cloud-http': return 'ollama-cloud';
    case 'ollama.subscription.local-relay': return 'ollama-signed-in';
    case 'ollama.local.proxy': return 'ollama-local';
    default: return undefined;
  }
}

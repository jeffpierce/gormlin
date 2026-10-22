import type { HostClient } from './client';
import type { ProviderTopologyPayload, ProviderTopologyRoute } from './providerAdminWire';
import type { RouteModelChoice } from './routeModelChoiceWire';
import type { SourceModelsReply } from './sourceModelsWire';
import { publishRouteModelInventory } from './routeModelInventoryEvents';
import { isChatCapableModel } from '../shell/composerModelReason';

export function routeChoiceFor(modelId: string, route: ProviderTopologyRoute, reply: SourceModelsReply,
  mode: 'ordinary' | 'native_agent', explicitUnverified = false): RouteModelChoice | undefined {
  return route.billing_lane_id && reply.observation_id && reply.credential_generation
    && reply.config_revision && reply.route_generation && reply.credential_reference_id
    && reply.account_id === route.account_id && reply.route_instance_id === route.route_instance_id
    && reply.route_type_id === route.route_type_id && reply.route_generation === route.generation
    && reply.credential_reference_id === route.credential_reference_id
    ? { account_id: route.account_id, route_instance_id: route.route_instance_id,
      route_type_id: route.route_type_id, route_generation: route.generation,
      credential_reference_id: route.credential_reference_id, credential_generation: reply.credential_generation,
      configuration_revision: reply.config_revision, billing_lane_id: route.billing_lane_id,
      vendor_model_id: modelId, execution_mode: mode, observation_id: reply.observation_id,
      ...(explicitUnverified ? { explicit_unverified: true as const } : {}) } satisfies RouteModelChoice
    : undefined;
}

// Typed choices keep desired identity even when inventory/resources are unavailable.
// Actual credential generation is supplied by the exact runtime lease at use.
export function unverifiedRouteChoiceFor(modelId: string, route: ProviderTopologyRoute,
  view: ProviderTopologyPayload, mode: 'ordinary' | 'native_agent', reply?: SourceModelsReply): RouteModelChoice | undefined {
  if (!view.accounts.some(account => account.account_id === route.account_id && account.enabled)
    || !route.enabled || !route.billing_lane_id || !route.execution_modes.includes(mode)
    || !route.credential_reference_id) return undefined;
  if (reply?.config_revision === view.config_revision) {
    const observed = routeChoiceFor(modelId, route, reply, mode, true);
    if (observed) return observed;
  }
  const resource = view.resources.find(item => item.route_instance_id === route.route_instance_id
    && item.generation === route.generation && item.active);
  return { account_id: route.account_id, route_instance_id: route.route_instance_id,
    route_type_id: route.route_type_id, route_generation: route.generation,
    credential_reference_id: route.credential_reference_id,
    credential_generation: resource?.credential_generation ?? 0, configuration_revision: view.config_revision,
    billing_lane_id: route.billing_lane_id, vendor_model_id: modelId, execution_mode: mode,
    observation_id: '', explicit_unverified: true };
}

export type HeartbeatChoice = RouteModelChoice & { readonly observation_at: string };
export type HeartbeatChoiceOption = { readonly key: string; readonly label: string; readonly choice: HeartbeatChoice; readonly manual?: boolean };
export const heartbeatManualKey = (choice: Pick<RouteModelChoice, 'account_id' | 'route_instance_id' | 'execution_mode'>): string =>
  JSON.stringify(['manual', choice.account_id, choice.route_instance_id, choice.execution_mode]);
export const heartbeatChoiceKey = (choice: Pick<RouteModelChoice, 'account_id' | 'route_instance_id' | 'vendor_model_id' | 'execution_mode'>): string =>
  JSON.stringify([choice.account_id, choice.route_instance_id, choice.vendor_model_id, choice.execution_mode]);

function activeRoutes(view: ProviderTopologyPayload): ProviderTopologyRoute[] {
  return view.routes.filter((route) => route.enabled && Boolean(route.billing_lane_id)
    && view.accounts.some((account) => account.account_id === route.account_id && account.enabled)
    && view.resources.some((resource) => resource.route_instance_id === route.route_instance_id
      && resource.generation === route.generation && resource.active));
}

// DAG and scheduled work share this host-owned route-inventory fanout; Chat
// uses the same routeChoiceFor projection when rendering its live picker.
// A failed route reports its own cause without hiding healthy route choices.
export async function routeModelChoices(client: HostClient, view: ProviderTopologyPayload): Promise<{
  readonly options: HeartbeatChoiceOption[]; readonly errors: string[];
}> {
  const results = await Promise.all(activeRoutes(view).map(async (route) => {
    try {
      const reply = await client.listSourceModels({ command_id: crypto.randomUUID(), account_id: route.account_id,
        route_instance_id: route.route_instance_id });
      if (reply.account_id !== route.account_id || reply.route_instance_id !== route.route_instance_id
        || reply.route_type_id !== route.route_type_id || reply.route_generation !== route.generation
        || reply.config_revision !== view.config_revision || reply.credential_reference_id !== route.credential_reference_id
        || !reply.credential_generation || !reply.observation_id) {
        return { options: [] as HeartbeatChoiceOption[], error: `${route.label}: route or credential observation is stale.` };
      }
      publishRouteModelInventory(reply);
      const options: HeartbeatChoiceOption[] = [];
      for (const mode of route.execution_modes) {
        if (reply.inventory_observed) for (const model of reply.models.filter(isChatCapableModel)) {
          const choice = routeChoiceFor(model.id, route, reply, mode);
          if (choice) options.push({ key: heartbeatChoiceKey(choice),
            label: `${route.label} · ${model.display_name ?? model.id} · ${mode}`, choice: { ...choice, observation_at: reply.observed_at } });
        }
        const manual = routeChoiceFor('manual-model-entry', route, reply, mode, true);
        if (manual) options.push({ key: heartbeatManualKey(manual), label: `${route.label} · enter model ID · ${mode}`,
          choice: { ...manual, observation_at: reply.observed_at }, manual: true });
      }
      return { options, error: options.length ? '' : `${route.label}: exact route observation is unavailable.` };
    } catch (error) {
      return { options: [] as HeartbeatChoiceOption[], error: `${route.label}: ${error instanceof Error ? error.message : 'model listing was unavailable'}` };
    }
  }));
  return { options: results.flatMap((result) => result.options), errors: results.map((result) => result.error).filter(Boolean) };
}

import type { HostClient } from '../bridge/client';
import type { ConfigView } from '../bridge/configClient';
import { modelInventoryCauseText, modelInventoryReuseText } from '../bridge/modelInventoryText';

// Explicit Admin refresh updates modeldiscovery's retained route observations.
// Admin and Alerts then read the same host-owned target projection; Alerts never
// calls this command on its polling read.
export interface InventoryRefreshResult {
  readonly issues: readonly string[];
  readonly notices: readonly string[];
}

export async function refreshRequestPolicyInventories(client: HostClient, config: ConfigView, force = false): Promise<InventoryRefreshResult> {
  const topology = await client.readProviderTopology();
  if (topology.config_revision !== config.revision) {
    throw new Error('Provider settings changed while refreshing models. Refresh saved configuration.');
  }
  const issues: string[] = [], notices: string[] = [];
  for (const route of topology.routes) {
    if (!route.enabled || !topology.accounts.some((account) => account.account_id === route.account_id && account.enabled)) continue;
    const commandId = crypto.randomUUID();
    try {
      const reply = await client.listSourceModels({ command_id: commandId,
        account_id: route.account_id, route_instance_id: route.route_instance_id,
        ...(force ? { force: true } : {}) });
      const reuseNote = modelInventoryReuseText(reply);
      if (reuseNote) notices.push(`${route.label}: ${reuseNote}`);
      if (!reply.inventory_observed) issues.push(`${route.label}: ${modelInventoryCauseText(reply.cause_type, reply.cause_detail)}`);
      else if (reply.config_revision !== config.revision || reply.route_generation !== route.generation ||
        reply.credential_reference_id !== route.credential_reference_id) issues.push(`${route.label}: model listing belongs to an older route.`);
    } catch (cause) {
      issues.push(`${route.label}: ${cause instanceof Error ? cause.message : 'model listing failed'}`);
    }
  }
  return { issues, notices };
}

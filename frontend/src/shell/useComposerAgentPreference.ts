import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopologyPayload } from '../bridge/providerAdminWire';
import { subscribeProviderModelInvalidation } from '../bridge/providerModelInvalidationEvents';
import type { Inventory } from './composerModelInventory';
import { resolveAgentModelPreference, type AgentModelPreference, type AgentPreferenceResolution } from './agentModelPreference';
import type { ComposerModelOption } from './composerModelOptionTypes';

type RemovedPreference = { readonly agentId: string; readonly modelId: string; readonly accountId: string; readonly cause: 'account_removed' | 'account_disabled' };

export function useComposerAgentPreference(client: HostClient, options: readonly ComposerModelOption[], view: ProviderTopologyPayload | null,
  preference: AgentModelPreference | null, conversationId: string | null, agentId: string | null,
  inventoryReady: boolean, stale: boolean, inventories: ReadonlyMap<string, Inventory>): AgentPreferenceResolution {
  const [removed, setRemoved] = useState<RemovedPreference | null>(null);
  useEffect(() => subscribeProviderModelInvalidation((event) => {
    if ((event.cause === 'account_enabled' || event.cause === 'account_added') && removed?.accountId === event.accountId) {
      setRemoved(null);
      return;
    }
    if ((event.cause !== 'account_removed' && event.cause !== 'account_disabled') || !view || !preference) return;
    const listedForAccount = view.routes.some((route) => route.account_id === event.accountId
      && inventories.get(route.route_instance_id)?.reply?.models.some((model) => model.id === preference.modelId));
    if (listedForAccount) setRemoved({ agentId: preference.agentId, modelId: preference.modelId,
      accountId: event.accountId, cause: event.cause });
  }), [client, inventories, preference, removed?.accountId, view]);
  const resolved = resolveAgentModelPreference(options, view, preference, conversationId, agentId, inventoryReady, stale);
  if (removed?.agentId === agentId && removed.modelId === preference?.modelId) return {
    choice: null, reason: removed.cause === 'account_removed'
      ? `Preferred model ${removed.modelId} unavailable: its provider was removed. Choose another model here.`
      : `Preferred model ${removed.modelId} unavailable: its provider account is disabled. Choose another model here.`,
  };
  return resolved;
}

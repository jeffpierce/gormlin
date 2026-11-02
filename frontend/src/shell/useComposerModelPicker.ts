import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import { poolRouteChoice } from '../bridge/routeModelChoiceClient';
import { ROUTE_POOLS_CHANGED, type RoutePool } from '../bridge/routePoolsClient';
import type { RouteModelChoice } from './routeModelChoice';
import type { ComposerModelOption } from './composerModelOptionTypes';
import { useComposerModelOptions } from './useComposerModelOptions';

export const poolOptionKey = (poolId: string) => `pool:${poolId}`;

/** A pool as a model-menu row. Selecting it stores a pool reference where a model would go. */
export function poolModelOption(pool: RoutePool): ComposerModelOption {
  const members = pool.members.map((member) => member.route_model.vendor_model_id).join(' → ');
  return { key: poolOptionKey(pool.pool_id), accountId: 'route-pools', shortname: 'Pool', routeId: 'route-pools',
    routeLabel: 'Route pools', modelId: pool.name, label: pool.name, mode: 'ordinary', routeModel: poolRouteChoice(pool.pool_id),
    modelNote: `Picks one member per message: ${members}` };
}

/** The composer's model options plus the operator's route pools (Admin › Route pools). */
export function useComposerModelPicker(client: HostClient, topology: ProviderTopologyObservation, refreshTopology: () => Promise<unknown>,
  selectedChoice: RouteModelChoice | null, selectRouteModel: (choice: RouteModelChoice) => void,
  activeConversationId: string | null, activeAgentId: string | null, allowPreference: boolean) {
  const picker = useComposerModelOptions(client, topology, refreshTopology, selectedChoice, selectRouteModel, activeConversationId, activeAgentId, allowPreference);
  const [pools, setPools] = useState<readonly RoutePool[]>([]);
  useEffect(() => {
    let live = true;
    const load = () => { void client.routePoolsList().then((list) => { if (live) setPools(list); }).catch(() => { if (live) setPools([]); }); };
    load();
    window.addEventListener(ROUTE_POOLS_CHANGED, load);
    return () => { live = false; window.removeEventListener(ROUTE_POOLS_CHANGED, load); };
  }, [client]);
  const options = useMemo(() => {
    const poolRows = pools.map(poolModelOption);
    // A saved pool choice that no longer exists must read as missing, not as a removed provider.
    const missing = selectedChoice?.pool_id && !pools.some((pool) => pool.pool_id === selectedChoice.pool_id)
      ? [{ ...poolModelOption({ pool_id: selectedChoice.pool_id, name: 'Deleted pool', members: [] }), key: `saved:${poolOptionKey(selectedChoice.pool_id)}`,
        unavailableReason: 'This pool no longer exists. Choose a model or another pool.' }] : [];
    return [...picker.options.filter((option) => !option.routeModel?.pool_id), ...poolRows, ...missing];
  }, [picker.options, pools, selectedChoice]);
  return { ...picker, options };
}

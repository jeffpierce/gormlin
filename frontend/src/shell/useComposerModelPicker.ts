import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import { AUTO_POOL_ID, poolRouteChoice } from '../bridge/routeModelChoiceClient';
import { ROUTE_POOLS_CHANGED, type RoutePool } from '../bridge/routePoolsClient';
import { modelDisplayName } from './modelDisplayName';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { RouteModelChoice } from './routeModelChoice';
import type { ComposerModelOption } from './composerModelOptionTypes';
import { autoBases, useAutoRouteOptions, type AutoBase } from './useAutoRouteOptions';
import { useComposerModelOptions, type SelectRouteModel } from './useComposerModelOptions';

export const poolOptionKey = (poolId: string) => `pool:${poolId}`;

/** A pool as a model-menu row. Selecting it stores a pool reference where a model would go. */
export function poolModelOption(pool: RoutePool): ComposerModelOption {
  const members = pool.members.map((member) => `${member.level ?? '?'} ${modelDisplayName(member.route_model.vendor_model_id)}`).join(' · ');
  return { key: poolOptionKey(pool.pool_id), accountId: 'route-pools', shortname: 'Pool', routeId: 'route-pools',
    routeLabel: 'Route pools', modelId: pool.name, label: pool.name, mode: 'ordinary', routeModel: poolRouteChoice(pool.pool_id),
    modelNote: `Picks a level per message: ${members}`, poolEffort: pool.members.map((member) => member.effort ?? '') };
}

/** The saved pool choice when the pool list does not hold it: still reading, unreadable, or deleted. A list that could not
 * be read is the host's own failure (logged where the read failed); the saved choice stays as it is, unstamped. */
function savedPoolOption(poolId: string, read: PoolRead | null): ComposerModelOption {
  const row = { ...poolModelOption({ pool_id: poolId, name: 'Route pool', members: [] }), key: `saved:${poolOptionKey(poolId)}` };
  if (!read) return { ...row, modelNote: 'Reading route pools…', inventoryStatus: 'reading' };
  if (read.cause) return row;
  return { ...row, label: 'Deleted pool', unavailableReason: 'This pool no longer exists. Choose a model or another pool.' };
}

type PoolRead = { readonly pools: readonly RoutePool[]; readonly cause: string };

/** The composer's model options plus Auto (where it can run) and the operator's route pools (Admin › Route pools).
 * autoNeedsSetup says an account has models for Auto and only the decision model is missing; refreshAuto reads Auto again. */
export function useComposerModelPicker(client: HostClient, topology: ProviderTopologyObservation, refreshTopology: () => Promise<unknown>,
  selectedChoice: RouteModelChoice | null, selectRouteModel: SelectRouteModel,
  activeConversationId: string | null, activeAgentId: string | null, allowPreference: boolean) {
  const [read, setRead] = useState<PoolRead | null>(null);
  useEffect(() => {
    let live = true;
    const load = () => { void client.routePoolsList().then((pools) => { if (live) setRead({ pools, cause: '' }); })
      .catch((error: unknown) => {
        const cause = error instanceof Error && error.message ? error.message : 'unreadable';
        reportActiveUIEvent({ level: 'warn', event: 'composer.route_pools.read_failed', surface: 'chat', cause });
        if (live) setRead({ pools: [], cause });
      }); };
    load();
    window.addEventListener(ROUTE_POOLS_CHANGED, load);
    return () => { live = false; window.removeEventListener(ROUTE_POOLS_CHANGED, load); };
  }, [client]);
  // The account routes the menu lists models on (from the last option list) and the observations of those lists:
  // when either changes, the Auto rows are rebuilt and read again, so an Auto read that raced the first listing after
  // start does not leave Auto out of the menu.
  const [bases, setBases] = useState<readonly AutoBase[]>([]);
  const [routeObservation, setRouteObservation] = useState('');
  const auto = useAutoRouteOptions(client, topology.view, bases, selectedChoice, routeObservation);
  const savedPoolId = selectedChoice?.pool_id === AUTO_POOL_ID ? undefined : selectedChoice?.pool_id;
  // Auto and the pool rows join the route rows inside the one option list, so the menu, the chip and choose() all see the same rows.
  const poolRows = useMemo(() => {
    const rows = [...auto.options, ...(read?.pools ?? []).map(poolModelOption)];
    return savedPoolId && !rows.some((row) => row.routeModel?.pool_id === savedPoolId) ? [...rows, savedPoolOption(savedPoolId, read)] : rows;
  }, [auto.options, read, savedPoolId]);
  const picker = useComposerModelOptions(client, topology, refreshTopology, selectedChoice, selectRouteModel, activeConversationId, activeAgentId, allowPreference, poolRows);
  const listed = picker.options.filter((option) => option.routeModel && !option.routeModel.pool_id && !option.unavailableReason);
  const observed = [...new Set(listed.map((option) => option.routeModel?.observation_id ?? ''))].sort().join(',');
  const nextBases = autoBases(listed, selectedChoice);
  const basesKey = JSON.stringify(nextBases);
  useEffect(() => { setRouteObservation(observed); }, [observed]);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { setBases(nextBases); }, [basesKey]);
  return { ...picker, autoNeedsSetup: auto.needsSetup, refreshAuto: auto.refresh };
}

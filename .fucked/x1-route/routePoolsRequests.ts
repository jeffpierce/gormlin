import type { RouteModelChoice } from './routeModelChoiceClient';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export const ROUTE_POOLS_SCHEMA = 'gormlin.routing.pools.v1';
/** Fired on window after Admin changes a pool, so open model menus reload the list. */
export const ROUTE_POOLS_CHANGED = 'gormlin:route-pools-changed';
/** Tier a member serves; empty means standard. */
export type PoolTier = '' | 'quick' | 'standard' | 'deep';

export interface RoutePoolMember {
  /** The exact account, route and model (the same fields a model chip choice carries). */
  readonly route_model: RouteModelChoice;
  /** Empty inherits the usual effort sources, "auto" lets the chooser pick, otherwise a fixed level. */
  readonly effort?: string;
  readonly tier?: PoolTier;
}

export interface RoutePool {
  readonly pool_id: string;
  readonly name: string;
  /** "next" is the opt-in "on failure, try the next member"; empty or "fail" fails the turn. */
  readonly on_failure?: 'fail' | 'next' | '';
  readonly members: readonly RoutePoolMember[];
}

function parsePools(value: unknown): readonly RoutePool[] {
  const pools = (value as { pools?: unknown } | null)?.pools;
  if (!Array.isArray(pools)) throw new Error('The host returned an incomplete route-pool list.');
  return pools as RoutePool[];
}

export function routePoolsRequests(request: Request) {
  const call = async (kind: 'query' | 'command', payload: Record<string, unknown>) =>
    parsePools(await request(kind, ROUTE_POOLS_SCHEMA, payload, [ROUTE_POOLS_SCHEMA]));
  return {
    routePoolsList: (): Promise<readonly RoutePool[]> => call('query', { action: 'list' }),
    /** Saves (empty pool_id creates) and returns the full list; the host refuses a bad pool with its cause. */
    routePoolSave: (pool: RoutePool): Promise<readonly RoutePool[]> =>
      call('command', { action: 'save', command_id: crypto.randomUUID(), pool }),
    routePoolDelete: (poolId: string): Promise<readonly RoutePool[]> =>
      call('command', { action: 'delete', command_id: crypto.randomUUID(), pool_id: poolId }),
  };
}

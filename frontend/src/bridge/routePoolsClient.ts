import { SchemaPools } from './generated/routePools.gen';
import type { Member, Pool, PoolsReply, PoolsRequest } from './generated/routePools.gen';

export type { PoolTier } from './generated/routePools.gen';
/** One exact account, route and model (the same fields a model chip choice carries), its effort and its tier. */
export type RoutePoolMember = Member;
export type RoutePool = Pool;

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** Fired on window after Admin changes a pool, so open model menus reload the list. */
export const ROUTE_POOLS_CHANGED = 'gormlin:route-pools-changed';

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function routePoolsRequests(request: Request) {
  const call = async (kind: 'query' | 'command', payload: PoolsRequest): Promise<readonly RoutePool[]> =>
    ((await request(kind, SchemaPools, { ...payload }, [SchemaPools])) as PoolsReply).pools;
  return {
    routePoolsList: (): Promise<readonly RoutePool[]> => call('query', { action: 'list' }),
    /** Saves (empty pool_id creates) and returns the full list; the host refuses a bad pool with its cause. */
    routePoolSave: (pool: RoutePool): Promise<readonly RoutePool[]> =>
      call('command', { action: 'save', command_id: crypto.randomUUID(), pool }),
    routePoolDelete: (poolId: string): Promise<readonly RoutePool[]> =>
      call('command', { action: 'delete', command_id: crypto.randomUUID(), pool_id: poolId }),
  };
}

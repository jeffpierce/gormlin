import { SchemaPools } from './generated/routePools.gen';
import type { AutoView, DeciderStatus, Member, Pool, PoolsReply, PoolsRequest, RouteModelIntent } from './generated/routePools.gen';

export type { PoolRole } from './generated/routePools.gen';
/** One exact account, route and model (the same fields a model chip choice carries), its effort and its role. */
export type RoutePoolMember = Member;
export type RoutePool = Pool;
/** Auto for one account route: its efficient and capable members by published price, the decision model's status,
 * or the exact reason it cannot route. */
export type RouteAutoView = AutoView;
/** The local decision model (tev1 on the operator's Ollama): ready, or why not, and the latest Download. */
export type RouteDeciderStatus = DeciderStatus;

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** Fired on window after Admin changes a pool, so open model menus reload the list. */
export const ROUTE_POOLS_CHANGED = 'gormlin:route-pools-changed';

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function routePoolsRequests(request: Request) {
  const ask = async (kind: 'query' | 'command', payload: PoolsRequest): Promise<PoolsReply> =>
    (await request(kind, SchemaPools, { ...payload }, [SchemaPools])) as PoolsReply;
  const call = async (kind: 'query' | 'command', payload: PoolsRequest): Promise<readonly RoutePool[]> => (await ask(kind, payload)).pools;
  return {
    routePoolsList: (): Promise<readonly RoutePool[]> => call('query', { action: 'list' }),
    /** Saves (empty pool_id creates) and returns the full list; the host refuses a bad pool with its cause. */
    routePoolSave: (pool: RoutePool): Promise<readonly RoutePool[]> =>
      call('command', { action: 'save', command_id: crypto.randomUUID(), pool }),
    routePoolDelete: (poolId: string): Promise<readonly RoutePool[]> =>
      call('command', { action: 'delete', command_id: crypto.randomUUID(), pool_id: poolId }),
    /** Auto for the account route of an Auto choice (pool_id "auto"), built by the host from that route's models. */
    routePoolAuto: async (choice: RouteModelIntent): Promise<RouteAutoView> => {
      const reply = await ask('query', { action: 'auto', route_model: choice });
      if (!reply.auto) throw new Error('the host reply carried no Auto view');
      return reply.auto;
    },
    /** The operator's Download action: the host starts pulling the pinned decision model through the local Ollama. */
    routePoolPullDecisionModel: async (): Promise<RouteDeciderStatus> => {
      const reply = await ask('command', { action: 'pull_decision_model', command_id: crypto.randomUUID() });
      if (!reply.decider) throw new Error('the host reply carried no decision model status');
      return reply.decider;
    },
  };
}

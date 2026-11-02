import { SchemaConversationTurnRoutes } from './generated/turnRoute.gen';
import type { TurnRoute, TurnRouteReply } from './generated/turnRoute.gen';

/** The host refuses a read naming more operations than this. */
export const MAX_TURN_ROUTE_OPERATIONS = 512;

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function turnRouteRequests(request: Request) {
  return {
    async readTurnRoutes(conversationID: string, operationIDs: readonly string[]): Promise<readonly TurnRoute[]> {
      const ids = operationIDs.slice(-MAX_TURN_ROUTE_OPERATIONS);
      const reply = await request('query', SchemaConversationTurnRoutes, { conversation_id: conversationID, operation_ids: ids }, [SchemaConversationTurnRoutes], 10_000) as TurnRouteReply;
      return reply.turns;
    },
  };
}

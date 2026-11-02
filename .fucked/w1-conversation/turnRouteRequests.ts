import { parseAllowance, type Allowance } from './allowanceWire';

/**
 * gormlin.conversation.turn-routes.v1: which account/payer and model answered
 * each past turn, read from the usage attempt recorded when that turn was
 * admitted. It is history, not today's configuration: a renamed or removed
 * account still shows what billed the turn.
 */
export const TURN_ROUTES = 'gormlin.conversation.turn-routes.v1' as const;
export const MAX_TURN_ROUTE_OPERATIONS = 512;

export interface TurnRoute {
  readonly operation_id: string;
  readonly attempts: number;
  readonly account_id: string;
  readonly account_label: string;
  readonly billing_lane_id: string;
  readonly intended_class: string;
  readonly model_binding_id: string;
  readonly vendor_model_id: string;
  readonly route_type_id: string;
  readonly execution_mode: string;
  readonly accounts_changed: boolean;
  /** The subscription allowance the provider reported with the answer; absent when it reported none. */
  readonly allowance?: Allowance;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const malformed = (): never => { throw new Error('The host returned turn routes Gormlin cannot read.'); };
const text = (value: unknown, max = 512): string => typeof value === 'string' && value.length <= max ? value : malformed();

function parseTurn(value: unknown): TurnRoute {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return malformed();
  const x = value as Record<string, unknown>;
  const attempts = typeof x.attempts === 'number' && Number.isSafeInteger(x.attempts) && x.attempts > 0 ? x.attempts : malformed();
  return {
    operation_id: text(x.operation_id, 256), attempts, account_id: text(x.account_id, 256), account_label: text(x.account_label),
    billing_lane_id: text(x.billing_lane_id, 256), intended_class: text(x.intended_class, 128), model_binding_id: text(x.model_binding_id, 256),
    vendor_model_id: text(x.vendor_model_id, 256), route_type_id: text(x.route_type_id, 256), execution_mode: text(x.execution_mode, 64),
    accounts_changed: x.accounts_changed === true, allowance: parseAllowance(x.allowance),
  };
}

export function turnRouteRequests(request: Request) {
  return {
    async readTurnRoutes(conversationID: string, operationIDs: readonly string[]): Promise<readonly TurnRoute[]> {
      const ids = operationIDs.slice(-MAX_TURN_ROUTE_OPERATIONS);
      const raw = await request('query', TURN_ROUTES, { conversation_id: conversationID, operation_ids: ids }, [TURN_ROUTES], 10_000);
      if (raw === null || typeof raw !== 'object') return malformed();
      const x = raw as Record<string, unknown>;
      if (x.schema_version !== TURN_ROUTES || x.conversation_id !== conversationID) return malformed();
      return Array.isArray(x.turns) ? x.turns.map(parseTurn) : malformed();
    },
  };
}

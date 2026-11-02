import { SchemaPlanDecide, SchemaPlanState } from './generated/plan.gen';
import type { ConversationPlanState, PlanDecided, PlanDecision } from './generated/plan.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** Bounds the host enforces; the card applies the same ones before sending. */
export const PLAN_MAX_CHARS = 20000;
export const PLAN_MAX_REASON_CHARS = 2000;

export interface PlanClient {
  planState(conversationId: string): Promise<ConversationPlanState>;
  decidePlan(decision: PlanDecision): Promise<PlanDecided>;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here.
export function planRequests(request: Request): PlanClient {
  return {
    async planState(conversationId) { return (await request('query', SchemaPlanState, { conversation_id: conversationId }, [SchemaPlanState])) as ConversationPlanState; },
    async decidePlan(decision) { return (await request('command', SchemaPlanDecide, { ...decision }, [SchemaPlanDecide])) as PlanDecided; },
  };
}

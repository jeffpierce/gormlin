import { PLAN, type ConversationPlanState, type PlanClient, type PlanDecided, type PlanRecord, type TodoItem } from './planWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const object = (value: unknown): Record<string, unknown> | null => value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null;
const STATES = ['proposed', 'approved', 'rejected', 'superseded'];
const STATUSES = ['pending', 'in_progress', 'done'];

function record(value: unknown): PlanRecord {
  const r = object(value);
  if (!r || typeof r.tool_call_id !== 'string' || !r.tool_call_id || !STATES.includes(String(r.state)) ||
    typeof r.plan !== 'string' || typeof r.at !== 'string' ||
    (r.edited_plan !== undefined && typeof r.edited_plan !== 'string') || (r.reason !== undefined && typeof r.reason !== 'string')) {
    throw new Error('The host returned a malformed plan.');
  }
  return r as unknown as PlanRecord;
}
function todoItem(value: unknown): TodoItem {
  const t = object(value);
  if (!t || typeof t.text !== 'string' || !STATUSES.includes(String(t.status))) throw new Error('The host returned a malformed todo item.');
  return t as unknown as TodoItem;
}
function state(value: unknown): ConversationPlanState {
  const s = object(value);
  if (!s || !Array.isArray(s.plans) || !Array.isArray(s.todo) || typeof s.return_tier !== 'string') {
    throw new Error('The host plan state is malformed.');
  }
  return { plans: s.plans.map(record), todo: s.todo.map(todoItem), return_tier: s.return_tier,
    ...(s.plans_truncated === true ? { plans_truncated: true } : {}), ...(typeof s.todo_at === 'string' ? { todo_at: s.todo_at } : {}) };
}

export function planRequests(request: Request): PlanClient {
  return {
    planState: (conversationId) => request('query', PLAN.state, { conversation_id: conversationId }, [PLAN.state]).then(state),
    decidePlan: (decision): Promise<PlanDecided> => request('command', PLAN.decide, { ...decision }, [PLAN.decide]).then((value) => {
      const d = object(value);
      if (!d || typeof d.message !== 'string') throw new Error('The host plan decision is malformed.');
      const settled = record(d.record);
      if (settled.tool_call_id !== decision.tool_call_id) throw new Error('The host decision did not match this plan.');
      return { record: settled, message: d.message };
    }),
    recordPlanReturnTier: (conversationId, tier) => request('command', PLAN.returnTier,
      { conversation_id: conversationId, tier }, [PLAN.returnTier]).then(() => undefined),
  };
}

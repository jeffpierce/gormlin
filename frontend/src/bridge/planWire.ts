export const PLAN = {
  state: 'gormlin.plan.state.v1',
  decide: 'gormlin.plan.decide.v1',
  returnTier: 'gormlin.plan.return_tier.v1',
} as const;

/** Bounds the host enforces; the card applies the same ones before sending. */
export const PLAN_MAX_CHARS = 20000;
export const PLAN_MAX_REASON_CHARS = 2000;

export type PlanState = 'proposed' | 'approved' | 'rejected' | 'superseded';
export type TodoStatus = 'pending' | 'in_progress' | 'done';

export interface PlanRecord {
  readonly tool_call_id: string;
  readonly state: PlanState;
  readonly plan: string;
  readonly edited_plan?: string;
  readonly reason?: string;
  readonly at: string;
}
export interface TodoItem {
  readonly text: string;
  readonly status: TodoStatus;
}
export interface ConversationPlanState {
  readonly plans: readonly PlanRecord[];
  readonly plans_truncated?: boolean;
  readonly todo: readonly TodoItem[];
  readonly todo_at?: string;
  /** Explicit tier Approve restores; empty means the default applies again. */
  readonly return_tier: string;
}
export interface PlanDecision {
  readonly conversation_id: string;
  readonly tool_call_id: string;
  readonly decision: 'approve' | 'reject';
  readonly edited_plan?: string;
  readonly reason?: string;
  /** Set only while the conversation is in Plan: Approve then moves it out. */
  readonly config_revision: number | null;
}
export interface PlanDecided {
  readonly record: PlanRecord;
  /** The message the agent is sent; the host words it. */
  readonly message: string;
}
export interface PlanClient {
  planState(conversationId: string): Promise<ConversationPlanState>;
  decidePlan(decision: PlanDecision): Promise<PlanDecided>;
  recordPlanReturnTier(conversationId: string, tier: string): Promise<void>;
}

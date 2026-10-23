export type GoalState = 'active' | 'paused' | 'stopped' | 'blocked' | 'budget_exhausted' | 'completed';
export type GoalAction = 'create' | 'revise' | 'progress' | 'block' | 'complete' | 'pause' | 'stop' | 'resume' | 'boundary_observation';
export type GoalBudgetKind = 'elapsed_time' | 'observed_tokens' | 'spend';
export type GoalBudgetBasis = 'estimated_api_cost' | 'actual_billed_cost';

export interface GoalCoordinate {
  readonly conversation_id: string;
  readonly standing_agent_id: string;
  readonly head_id: string;
  readonly generation: number;
}

export interface GoalTargetSuccessor {
  readonly rollover_command_id: string;
  readonly predecessor: GoalCoordinate;
  readonly successor: GoalCoordinate;
  readonly committed_at: string;
}

export interface GoalBudget {
  readonly budget_id: string;
  readonly kind: GoalBudgetKind;
  readonly limit: string;
  readonly unit: string;
  readonly basis?: GoalBudgetBasis;
}

export interface GoalBudgetObservation {
  readonly budget_id: string;
  readonly state: string;
  readonly observed_value?: string | null;
  readonly unit: string;
  readonly coverage: string;
  readonly observed_at: string;
  readonly reason?: string;
  readonly vendor_ids?: readonly string[];
}

export interface GoalProgress {
  readonly summary: string;
  readonly evidence_refs?: readonly string[];
  readonly reported_at: string;
}

export interface GoalCompletion {
  readonly summary: string;
  readonly evidence_refs?: readonly string[];
}

export interface GoalBlocker {
  readonly kind: string;
  readonly cause: string;
  readonly missing_coverage?: readonly string[];
}

export interface GoalUsageCounters {
  readonly input_tokens: number | null;
  readonly output_tokens: number | null;
  readonly cache_read_tokens: number | null;
  readonly cache_write_tokens: number | null;
  readonly cache_write_5m_tokens: number | null;
  readonly cache_write_1h_tokens: number | null;
  readonly reasoning_tokens: number | null;
  readonly total_tokens: number | null;
}

export interface GoalPricingEstimate {
  readonly estimate_id: string;
  readonly amount: string | null;
  readonly valued_subtotal?: string | null;
  readonly currency: string | null;
  readonly coverage: string;
  readonly snapshot_id?: string;
  readonly calculation_version: string;
  readonly calculated_at: string;
}

export interface GoalUsageValuation {
  readonly attempt_id: string;
  readonly measurement_fingerprint?: string;
  readonly state: string;
  readonly kind?: string;
  readonly reason?: string;
  readonly estimate?: GoalPricingEstimate;
}

export interface GoalAccountingAttempt {
  readonly membership: { attempt_id: string; goal_revision: number; work_role: string };
  readonly operation_id: string;
  readonly trace_id: string;
  readonly dispatch_ordinal: number;
  readonly effect_at?: string;
  readonly dispatched_at?: string;
  readonly finished_at?: string;
  readonly evidence_count: number;
  readonly first_evidence_id?: string;
  readonly latest_evidence_id?: string;
  readonly last_observation_id?: string;
  readonly last_observed_at?: string;
  readonly usage_evidence_class?: string;
  readonly reason?: string;
  readonly vendor_id?: string;
  readonly account_id?: string;
  readonly route_id?: string;
  readonly route_generation?: number;
  readonly model_id?: string;
  readonly billing_lane_id?: string;
  readonly intended_class?: string;
  readonly outcome: string;
  readonly no_effect_qualified: boolean;
  readonly coverage: string;
  readonly counters: GoalUsageCounters;
  readonly valuations: readonly GoalUsageValuation[];
}

export interface GoalAccountingSpend {
  readonly kind: string;
  readonly vendor_ids?: readonly string[];
  readonly currency?: string;
  readonly valued_subtotal?: string | null;
  readonly amount?: string | null;
  readonly coverage: string;
  readonly reason?: string;
  readonly estimate_ids: readonly string[];
}

export interface GoalAccountingView {
  readonly observed_at: string;
  readonly goal_revision: number;
  readonly elapsed_seconds: string | null;
  readonly counters: GoalUsageCounters;
  readonly coverage: string;
  readonly reason?: string;
  readonly attempts: readonly GoalAccountingAttempt[];
  readonly role_totals: readonly { work_role: string; counters: GoalUsageCounters; coverage: string }[];
  readonly breakdowns: readonly {
    work_role: string; vendor_id?: string; account_id?: string; route_id?: string;
    route_generation?: number; model_id?: string; billing_lane_id?: string;
    attempt_ids: readonly string[]; counters: GoalUsageCounters; coverage: string;
  }[];
  readonly spend: readonly GoalAccountingSpend[];
  readonly unallocated_attempt_ids: readonly string[];
  readonly efficiency: { state: string; reason?: string };
}

export interface GoalAccountingSnapshot {
  readonly snapshot_id: string;
  readonly goal_id: string;
  readonly completion_receipt_id: string;
  readonly goal_revision: number;
  readonly evidence_fingerprint: string;
  readonly previous_snapshot_id?: string;
  readonly state: string;
  readonly reason?: string;
  readonly created_at: string;
  readonly accounting: GoalAccountingView;
}

export interface GoalReceipt {
  readonly receipt_id: string;
  readonly command_id: string;
  readonly goal_id: string;
  readonly revision: number;
  readonly state: GoalState;
  readonly action: GoalAction;
  readonly actor: string;
  readonly source_operation_id?: string;
  readonly source_command_id?: string;
  readonly source_conversation_id?: string;
  readonly source_human_message_id?: string;
  readonly observed_goal_revision: number;
  readonly created_at: string;
  readonly cancellationObservation: string;
  readonly follow_up_failure?: { readonly code: string; readonly cause: string };
  readonly completion?: GoalCompletion;
  readonly blocker?: GoalBlocker;
  readonly operation_refs?: readonly { operation_id: string; work_origin_id?: string; role: string }[];
  readonly child_origin_refs?: readonly { work_origin_id: string; parent_operation_id?: string; state: string }[];
}

export interface GoalView {
  readonly goal_id: string;
  readonly revision: number;
  readonly state: GoalState;
  readonly spec: {
    objective: string;
    completion_criteria: readonly string[];
    constraints: readonly string[];
    permissions: readonly string[];
    budgets?: readonly GoalBudget[];
  };
  readonly target: {
    principal_id: string;
    standing_agent_id: string;
    original: GoalCoordinate;
    current: GoalCoordinate;
    successor_links: readonly GoalTargetSuccessor[];
    chain_state: string;
    chain_reason?: string;
  };
  readonly progress: readonly GoalProgress[];
  readonly blocker?: GoalBlocker;
  readonly budget_observations: readonly GoalBudgetObservation[];
  readonly child_origin_refs: readonly { work_origin_id: string; parent_operation_id?: string; state: string }[];
  readonly usage_memberships: readonly { attempt_id: string; goal_revision: number; work_role: string }[];
  readonly accounting?: GoalAccountingView;
  readonly completion_accounting: readonly GoalAccountingSnapshot[];
  readonly child_work_origins: readonly string[];
  readonly operation_refs: readonly { operation_id: string; work_origin_id?: string; role: string }[];
  readonly usage_attempt_ids: readonly string[];
  readonly unallocated_usage_attempt_ids: readonly string[];
  readonly receipts: readonly GoalReceipt[];
  readonly continuations: readonly {
    decision_id: string; goal_id: string; goal_revision: number; boundary_operation_id: string;
    outcome: string; target: GoalView['target']; budget_observations: readonly GoalBudgetObservation[]; recorded_at: string;
    boundary_command_id?: string; reason?: string; existing_inbox_items?: readonly string[]; continuation_command_id?: string;
    recovery_observations?: readonly {
      disposition: string; cause_code?: string; cause?: string; target: GoalCoordinate;
      route?: { account_id: string; route_instance_id: string; route_type_id: string; billing_lane_id: string;
        vendor_model_id: string; execution_mode: string; configuration_revision: number };
      observed_at: string;
    }[];
    admission?: { goal_id: string; decision_id: string; goal_revision: number; inbox_item_id: string; operation_id: string; receipt_id: string };
    inbox_binding?: { goal_id: string; decision_id: string; inbox_item_id: string };
  }[];
  readonly cancellations: readonly { operation_id: string; state: string; cause?: string; observed_at: string }[];
  readonly history_has_more: boolean;
  readonly created_at: string;
  readonly updated_at: string;
}

export interface GoalReadReply {
  readonly owner_revision: number;
  readonly goals: readonly GoalView[];
  readonly next_cursor?: string;
}

export interface GoalCommand {
  readonly schema_version: 'gormlin.goals.apply.v1';
  readonly command_id: string;
  readonly action: GoalAction;
  readonly goal_id?: string;
  readonly goal_revision?: number;
  readonly spec?: {
    objective: string;
    completion_criteria: readonly string[];
    constraints: readonly string[];
    permissions: readonly string[];
    budgets?: readonly GoalBudget[];
    target: unknown;
  };
}

export interface GoalsClient {
  readGoals(scope: { conversation_id: string; standing_agent_id: string }, options?: { allPages?: boolean }): Promise<GoalReadReply>;
  applyGoal(scope: { conversation_id: string; standing_agent_id: string }, command: GoalCommand): Promise<GoalReceipt>;
}

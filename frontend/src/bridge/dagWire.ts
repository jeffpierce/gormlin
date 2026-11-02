import type { DAGWorkerReport, DAGWorktree } from './dagWorkerWire';
import type { RouteModelChoice } from './routeModelChoiceWire';
import type { StandingAgentRefusal } from './requestPolicyWire';

export type DAGTaskState = 'pending' | 'ready' | 'running' | 'completed' | 'failed' | 'cancelled' | 'held' | 'interrupted';
export type DAGTaskAction = 'cancel' | 'retry';

export interface DAGTaskSpec {
  readonly key: string;
  readonly title: string;
  readonly standing_agent_id: string;
  readonly model_binding_id?: string;
  readonly route_model?: RouteModelChoice & { readonly observation_at: string };
  readonly instructions: string;
  readonly depends_on: readonly string[];
}
export interface DAGDefinition { readonly title: string; readonly tasks: readonly DAGTaskSpec[] }
export interface DAGCreateCommand {
  readonly attachment_id: string; readonly attachment_revision: number; readonly conversation_id: string;
  readonly command_id: string; readonly expected_head_id: string; readonly expected_generation: number;
  readonly parent_binding_id?: string;
  readonly parent_route_model?: RouteModelChoice & { readonly observation_at: string };
  readonly definition: DAGDefinition;
}
export interface DAGTaskCommand {
  readonly command_id: string; readonly action: DAGTaskAction; readonly run_id: string;
  readonly task_id: string; readonly expected_attempt_id: string;
  readonly acknowledge_unknown_outcome?: boolean;
  readonly native_abandon_receipt_id?: string;
  readonly orphan_release_receipt_id?: string;
  readonly expected_source_operation_id?: string;
}
export interface DAGQuery {
  readonly run_id?: string; readonly before_sequence?: number; readonly limit?: number;
  readonly holds_after_sequence?: number; readonly hold_limit?: number; readonly include_settled_holds?: boolean;
}
export interface DAGRunStopCommand {
  readonly command_id: string; readonly action: 'stop_run'; readonly run_id: string;
  readonly expected_run_revision: number;
}
export interface DAGTaskCounts {
  readonly total: number; readonly completed: number; readonly active: number;
  readonly held: number; readonly failed: number; readonly cancelled: number;
  readonly pending: number; readonly interrupted: number;
}
export interface DAGAgentSummary {
  readonly dismissal?: DAGLaneDismissal;
  readonly standing_agent_id: string; readonly definition_revision?: number;
  readonly definition_refusal?: StandingAgentRefusal;
  readonly display_name?: string; readonly enabled?: boolean;
}
export interface DAGLaneDismissal {
  readonly allowed: boolean;
  readonly reason: 'settled' | 'work_unsettled';
  readonly activity_token: string;
}

export interface DAGHoldProposal { readonly proposal_id?: string; readonly summary: string; readonly resolution: string }
export interface DAGHoldRuling {
  readonly ruling_id: string; readonly receipt_id: string; readonly command_id: string; readonly action: string;
  readonly reply?: string; readonly proposal_id?: string; readonly created_at: string; readonly received_at?: string;
}
export interface DAGHoldSnapshot {
  readonly hold_id: string; readonly sequence: number; readonly generation: number; readonly run_id: string;
  readonly task_id: string; readonly attempt_id: string; readonly work_origin_id: string; readonly operation_id: string;
  readonly tool_call_id: string; readonly child: DAGConversationCoordinate; readonly state: string;
  readonly question: string; readonly evidence?: string; readonly order: string; readonly proposal?: DAGHoldProposal;
  readonly ruling?: DAGHoldRuling; readonly created_at: string; readonly updated_at: string;
  readonly worker_available: boolean; readonly can_reply: boolean; readonly can_approve: boolean;
  readonly can_cancel: boolean; readonly unavailable_reason?: string; readonly approval_unavailable_reason?: string;
}
export type DAGHoldAction = 'reply' | 'approve_proposal' | 'cancel';
export interface DAGHoldRulingCommand {
  readonly command_id: string; readonly trace_id: string; readonly run_id: string; readonly task_id: string;
  readonly expected_attempt_id: string; readonly hold_id: string; readonly expected_hold_generation: number;
  readonly action: DAGHoldAction; readonly reply?: string; readonly proposal_id?: string;
}
export interface DAGHoldMutation {
  readonly schema_version: string; readonly command_id: string; readonly trace_id: string; readonly receipt_id: string;
  readonly run_id: string; readonly task_id: string; readonly attempt_id: string; readonly hold_id: string;
  readonly hold_generation: number; readonly ruling_id?: string; readonly revision: number; readonly applied: boolean;
  readonly disposition: string; readonly error?: { readonly code: string; readonly message: string };
}

export interface DAGConversationCoordinate {
  readonly conversation_id: string; readonly standing_agent_id: string; readonly head_id: string; readonly generation: number;
}
export interface DAGResultSource {
  readonly kind: string; readonly operation_id: string; readonly receipt_id: string;
  readonly decision_command_id?: string; readonly recovery_event_id?: string;
}
export type DAGOutcome = 'completed' | 'failed' | 'cancelled' | 'held' | 'interrupted';
export interface DAGResultRef { readonly result_id: string; readonly receipt_id: string; readonly sequence: number; readonly source: DAGResultSource; readonly outcome: DAGOutcome }
export interface DAGDependencyRef { readonly task_id: string; readonly attempt_id: string; readonly result_id: string; readonly receipt_id: string }
export interface DAGNativeAbandonRetryReceipt {
  readonly source_attempt_id: string; readonly source_operation_id: string; readonly abandon_receipt_id: string;
  readonly acknowledge_unknown_outcome: true;
}
export interface DAGOrdinaryOrphanRetryReceipt {
  readonly source_attempt_id: string; readonly source_operation_id: string; readonly orphan_release_receipt_id: string;
  readonly acknowledge_unknown_outcome: true;
}
export interface DAGAttemptSnapshot {
  readonly attempt_id: string; readonly ordinal: number; readonly state: DAGTaskState;
  readonly work_origin_id: string; readonly child: DAGConversationCoordinate; readonly child_receipt_id: string;
  readonly config_revision: number; readonly operation_id?: string; readonly results: readonly DAGResultRef[];
  readonly dependencies: readonly DAGDependencyRef[]; readonly cancel_requested: boolean; readonly cancel_response?: string;
  readonly reason?: string; readonly created_at: string; readonly native_abandon_retry?: DAGNativeAbandonRetryReceipt; readonly ordinary_orphan_retry?: DAGOrdinaryOrphanRetryReceipt;
  readonly worktree?: DAGWorktree; readonly reports?: readonly DAGWorkerReport[];
}
export interface DAGTaskSnapshot {
  readonly task_id: string; readonly spec: DAGTaskSpec; readonly state: DAGTaskState; readonly reason?: string;
  readonly current_attempt_id?: string; readonly attempts: readonly DAGAttemptSnapshot[];
  readonly effective_result_id?: string;
}
export interface DAGRunSummary {
  readonly stop_requested?: boolean; readonly progress?: DAGTaskCounts;
  readonly run_id: string; readonly sequence: number; readonly title: string; readonly state: DAGTaskState;
  readonly revision: number; readonly parent: DAGConversationCoordinate; readonly created_at: string;
}
export interface DAGLogEntry { readonly sequence: number; readonly task_id?: string; readonly attempt_id?: string; readonly command_id?: string; readonly receipt_id?: string; readonly event: string; readonly reason?: string; readonly outcome?: DAGOutcome; readonly created_at: string }
export interface DAGBindingIntent {
  readonly model_binding_id: string; readonly account_id: string; readonly route_instance_id: string; readonly route_type_id: string;
  readonly vendor_model_id: string; readonly execution_mode: string; readonly credential_reference_id: string;
  readonly credential_source_id: string; readonly billing_lane_id: string;
}
export type DAGRouteModelChoice = RouteModelChoice & { readonly observation_at: string };
export interface DAGRunSnapshot extends DAGRunSummary {
	readonly workspace?: import('./dagWorkspaceWire').DAGRunWorkspace;
  readonly definition_digest: string; readonly parent_binding: DAGBindingIntent;
  readonly parent_route_model?: DAGRouteModelChoice;
  readonly tasks: readonly DAGTaskSnapshot[]; readonly logs: readonly DAGLogEntry[]; readonly logs_pruned_through: number;
  readonly log_export?: DAGLogExportReceipt;
}
export interface DAGLogExportCommand { readonly command_id: string; readonly run_id: string; readonly expected_run_revision: number }
export interface DAGLogExportReceipt {
  readonly schema_version: string; readonly command_id: string; readonly receipt_id: string;
  readonly run_id: string; readonly run_revision: number; readonly created_at: string; readonly first_sequence: number;
  readonly last_sequence: number; readonly entry_count: number; readonly pruned_through: number; readonly digest: string;
  readonly size: number; readonly media_type: 'application/json'; readonly uri: string; readonly path: string;
}
export interface DAGSnapshot {
  readonly configuration_revision?: number; readonly agents?: readonly DAGAgentSummary[];
  readonly generated_at: string; readonly holds: readonly DAGHoldSnapshot[]; readonly holds_has_more: boolean; readonly next_hold_sequence?: number;
  readonly schema_version: string; readonly revision: number; readonly runs: readonly DAGRunSummary[];
  readonly run?: DAGRunSnapshot; readonly has_more: boolean; readonly next_before_sequence?: number;
}
export interface DAGMutation {
  readonly native_abandon_retry?: DAGNativeAbandonRetryReceipt; readonly ordinary_orphan_retry?: DAGOrdinaryOrphanRetryReceipt;
  readonly schema_version: string; readonly command_id: string; readonly receipt_id: string; readonly run_id: string;
  readonly task_id?: string; readonly attempt_id?: string; readonly revision: number; readonly disposition: string;
}

export interface DAGClient {
  readonly stopDAGRun: (command: DAGRunStopCommand) => Promise<DAGMutation>;
  readonly queryDAG: (query: DAGQuery) => Promise<DAGSnapshot>;
  readonly createDAG: (command: DAGCreateCommand) => Promise<DAGMutation>;
  readonly controlDAG: (command: DAGTaskCommand) => Promise<DAGMutation>;
  readonly ruleDAGHold: (command: DAGHoldRulingCommand) => Promise<DAGHoldMutation>;
  readonly exportDAGLog: (command: DAGLogExportCommand) => Promise<DAGLogExportReceipt>;
}

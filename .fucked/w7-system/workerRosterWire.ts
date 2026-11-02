import type { ProviderRouteWait } from './generated/globalWork.gen';

export const WORKER_ROSTER_SCHEMA = 'gormlin.worker.roster.read.v1';
export type WorkerRosterState = 'unavailable' | 'admitted' | 'queued' | 'running' | 'operator_wait' | 'cancelling' | 'completed' | 'failed' | 'cancelled' | 'held' | 'interrupted';
export interface WorkerRosterError {
  readonly code: string; readonly phase: string; readonly retryability: string; readonly fallback: string;
  readonly resumption: string; readonly presentation: string; readonly message: string;
  readonly cause_type?: string;
  readonly underlying_cause: { readonly source: string; readonly type: string; readonly message: string; readonly provider_status?: string; readonly provider_request_id?: string; readonly retry_after_ms?: number; readonly cause_chain?: readonly string[] };
}
export interface WorkerRosterRow {
  readonly work_origin_id: string; readonly admission_operation_id: string; readonly operation_id?: string;
  readonly conversation_id: string; readonly standing_agent_id: string; readonly parent_conversation_id: string;
  readonly current_target?: { readonly conversation_id: string; readonly standing_agent_id: string; readonly head_id: string; readonly generation: number };
  readonly invocation_sequence?: number; readonly rollover_pending?: boolean; readonly rollover_command_id?: string;
  readonly root_conversation_id: string; readonly title: string; readonly metadata_revision: number; readonly requested_model?: string; readonly actual_model?: string;
  readonly state: WorkerRosterState; readonly reason: string; readonly created_at: string; readonly accepted_at?: string; readonly finished_at?: string;
  readonly error?: WorkerRosterError;
  readonly upstream?: { readonly run_id: string; readonly task_id: string; readonly attempt_id: string };
  /** The running child's current provider-route wait (cooldown or queue). */
  readonly provider_wait?: ProviderRouteWait;
}
export interface WorkerRosterPage { readonly rows: readonly WorkerRosterRow[]; readonly next_cursor?: string; readonly observed_at: string; readonly available: boolean }
export interface WorkerRosterClient { readWorkerRoster(cursor?: string, parentConversationId?: string): Promise<WorkerRosterPage>; stopChild(workOriginId: string, operationId?: string): Promise<{ readonly disposition: string; readonly cancel_outcome?: string }> }

export type LiveControlAction = 'stop' | 'steer' | 'detach';
export type LiveProviderState = Readonly<{
  participant_id: string; revision: number; phase: '' | 'pending_thread' | 'pending_turn' | 'live' | 'stopping' | 'terminal' | 'uncertain';
  can_steer: boolean; can_interrupt: boolean; reason: string;
  provider_session: Readonly<Record<string, unknown>>;
}>;
export type JobWaiterTarget = Readonly<{ job_id: string; job_attempt_id: string; waiter_id: string; revision: number }>;

// Preserve the entire host object, including coordinates this consumer does not
// display. Never build a mutation target from the selected operation or provider IDs.
export type LiveControlTarget = Readonly<Record<string, unknown>> & Readonly<{
  operation_id: string; usage_attempt_id: string; control_generation: number; provider: LiveProviderState;
  host?: Readonly<{ phase: string; can_queue_steer: boolean; queued_corrections: number; provider_attempt_finished: boolean }>;
  foreground_waiters?: readonly JobWaiterTarget[];
}>;
export type LiveControlResult = Readonly<{
  state: string; local_cancellation_requested: boolean; issued: boolean; acknowledged: boolean;
  terminal_observed: boolean; no_effect: boolean; terminal_status?: string; reason?: string;
  returned_turn_id?: string; finished_at?: string; request_handed_off?: boolean;
  steer_delivery?: Readonly<{ mode: string; queue_sequence: number; queued_at: string; boundary?: string;
    source_usage_attempt_id: string; delivery_usage_attempt_id?: string; delivery_invocation_id?: string; handed_at?: string }>;
  detach?: Readonly<{ job: Readonly<Record<string, unknown>>; waiter: JobWaiterTarget; action: Readonly<Record<string, unknown>>; replayed: boolean }>;
}>;
export type LiveControlCommand = Readonly<{
  command_id: string; receipt_id: string; action: LiveControlAction; target: LiveControlTarget;
  state: string; text?: string; waiter?: JobWaiterTarget; created_at: string; updated_at: string; result?: LiveControlResult; replayed: boolean;
}>;
export type LiveControlReceipt = Readonly<{
  command_id: string; receipt_id: string; action: LiveControlAction; target: LiveControlTarget;
  state: string; text?: string; waiter?: JobWaiterTarget; result: LiveControlResult; created_at: string; updated_at?: string; finished_at?: string;
}>;
export type LiveControlReply = Readonly<{
  command_id?: string; target?: LiveControlTarget; command?: LiveControlCommand;
  receipts?: readonly LiveControlReceipt[]; error?: Readonly<{ code: string; message: string }>;
}>;
export type LiveControlInput = Readonly<{
  command_id: string; target: LiveControlTarget; action: LiveControlAction; text?: string; waiter?: JobWaiterTarget;
}>;
export type LiveControlHistoryQuery = Readonly<{ operation_id: string; usage_attempt_id?: string; limit?: number }>;
export interface LiveControlClient {
  queryLiveControl(operationId: string): Promise<LiveControlReply>;
  controlLive(command: LiveControlInput): Promise<LiveControlReply>;
  readLiveControl(commandId: string): Promise<LiveControlReply>;
  liveControlHistory(query: LiveControlHistoryQuery): Promise<LiveControlReply>;
}

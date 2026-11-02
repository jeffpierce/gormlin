import type { HostReady } from '../bridge/client';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import { Schema } from '../bridge/schemas';

export const RECOVERY_INSPECT = Schema.RecoveryInspect;
export const RECOVERY_CONTINUE = Schema.RecoveryContinue;
export const RECOVERY_PREVIEW = Schema.RecoveryPreview;
export const RECOVERY_ADOPT = Schema.RecoveryAdopt;
export const RECOVERY_STOP = Schema.RecoveryStop;

export type RecoveryAction = 'check_state' | 'continue_saved' | 'preview_completed' | 'adopt_completed' | 'stop_provider';

export type RecoveryCoordinate = NonNullable<HostReady['bindings'][number]> & {
  readonly route_instance_id?: string;
  readonly route_generation?: number;
};

export interface RecoveryInspectPayload {
  readonly conversation_id: string;
  readonly expected_head_id: string;
  readonly expected_generation: number;
  readonly attempt_operation_id?: string;
}

export interface RecoveryContinuePayload {
  readonly command_id: string;
  readonly conversation_id: string;
  readonly expected_head_id: string;
  readonly expected_generation: number;
  readonly attempt_operation_id: string;
  readonly observation_id: string;
}

export interface RecoveryPreviewPayload extends RecoveryInspectPayload {
  readonly attempt_operation_id: string;
}

export interface RecoveryAdoptPayload extends RecoveryContinuePayload {
  readonly snapshot_id: string;
}

export type RecoveryStopPayload = RecoveryContinuePayload;

export interface RecoveryAttemptView {
  readonly attempt_operation_id: string;
  readonly attempt_command_id: string;
  readonly binding: RecoveryCoordinate | null;
  readonly route_model?: RouteModelChoice | null;
  readonly attempted_input: unknown | null;
  readonly input_available: boolean;
  readonly local_outcome: string;
  readonly provider_session: {
    readonly provider_session_id: string;
    readonly provider_turn_id?: string;
    readonly provider_generation?: number | null;
  };
  readonly observation_id: string;
  readonly observed_at: string;
  readonly remote_state: string;
  readonly remote_tip_turn_id: string;
  readonly qualified: boolean;
  readonly reason_code: string;
  readonly message: string;
  readonly available_actions: readonly RecoveryAction[];
}

export interface RecoveryTypedError {
  readonly code?: string;
  readonly message?: string;
}

export interface RecoveryInspectReply {
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly attempts: readonly RecoveryAttemptView[];
  readonly error?: RecoveryTypedError | null;
}

export interface RecoveryContinueReply {
  readonly command_id: string;
  readonly recovery_event_id: string;
  readonly outcome: 'continued_saved' | 'held' | string;
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly attempt: RecoveryAttemptView;
  readonly error?: RecoveryTypedError | null;
}

export interface RecoveryPreviewReply {
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly attempt: RecoveryAttemptView;
  readonly snapshot_id: string;
  readonly projection_complete: boolean;
  readonly response: unknown | null;
  readonly unsupported_item_types: readonly string[];
  readonly error?: RecoveryTypedError | null;
}

export interface RecoveryAdoptReply {
  readonly command_id: string;
  readonly recovery_event_id: string;
  readonly recovery_operation_id: string;
  readonly receipt_id: string;
  readonly outcome: 'adopted_completed' | 'held' | string;
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly attempt: RecoveryAttemptView;
  readonly error?: RecoveryTypedError | null;
}

export interface RecoveryStopReply {
  readonly command_id: string;
  readonly recovery_event_id: string;
  readonly stop_operation_id: string;
  readonly outcome: 'stopped' | 'terminal_observed' | 'held' | string;
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly interrupt_requested: boolean;
  readonly interrupt_acknowledged: boolean;
  readonly terminal_notification: boolean;
  readonly attempt: RecoveryAttemptView;
  readonly error?: RecoveryTypedError | null;
}

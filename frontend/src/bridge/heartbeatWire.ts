import type { ConversationCoordinate } from './conversationWire';
import type { RouteModelChoice } from './routeModelChoiceWire';

export const HEARTBEAT_CONTROL = 'gormlin.heartbeat.control.v1';
export type HeartbeatRouteModel = RouteModelChoice & { readonly observation_at: string;
  readonly observation_provenance?: '' | 'retained' | 'unavailable' };
export interface HeartbeatBinding {
  readonly model_binding_id: string; readonly account_id: string; readonly route_instance_id: string;
  readonly route_type_id: string; readonly vendor_model_id: string; readonly execution_mode: string;
  readonly credential_reference_id: string; readonly credential_source_id: string; readonly billing_lane_id: string;
}
export interface HeartbeatPrepared {
  readonly destination: ConversationCoordinate; readonly binding?: HeartbeatBinding;
  readonly route_model?: HeartbeatRouteModel; readonly config_revision: number;
}
export type HeartbeatSettings = {
  readonly binding?: HeartbeatBinding; readonly route_model?: HeartbeatRouteModel;
  readonly standing_agent_id: string; readonly destination: ConversationCoordinate;
  readonly expected_config_revision: number; readonly interval_seconds?: number; readonly cron?: string;
  readonly prompt: { readonly blocks: readonly { readonly type: string; readonly text?: string }[] };
  readonly enabled: boolean;
}
/** Why a disabled schedule is disabled; Resume all re-enables only 'pause_all' ones. */
export type HeartbeatPausedBy = 'operator' | 'pause_all';
export interface HeartbeatBulkResult { readonly changed: number; readonly schedule_ids: readonly string[] }
export type HeartbeatSchedule = Omit<HeartbeatSettings, 'route_model' | 'binding'> & {
  readonly binding?: HeartbeatBinding; readonly route_model?: HeartbeatRouteModel;
  readonly schema_version: string; readonly schedule_id: string; readonly revision: number;
  readonly next_due_at: string; readonly last_due_sequence: number; readonly last_hold_reason?: string;
  readonly last_occurrence_id?: string; readonly last_wake_origin_id?: string;
  readonly paused_by?: HeartbeatPausedBy;
};
export type HeartbeatExecutionState = 'enrolled' | 'queued' | 'running' | 'operator_wait' | 'cancelling' | 'completed' | 'failed' | 'cancelled' | 'held' | 'interrupted' | 'stopped' | 'removed' | 'delivery_failed' | 'unavailable' | 'partial' | 'observation_failed';
export interface HeartbeatExecutionObservation {
  readonly state: HeartbeatExecutionState; readonly scope: 'this_host'; readonly observed_at: string;
  readonly reason?: string; readonly operation_id?: string; readonly invocation_id?: string; readonly receipt_id?: string;
}
export interface HeartbeatOccurrence {
  readonly occurrence_id: string; readonly schedule_id: string; readonly due_sequence: number; readonly due_at: string;
  readonly state: 'pending' | 'enrolled' | 'held'; readonly resolution?: string; readonly hold_reason?: string;
  readonly wake_origin_id?: string; readonly resolution_reference_id?: string; readonly resolution_revision: number;
  readonly execution?: HeartbeatExecutionObservation;
  readonly binding?: HeartbeatBinding; readonly route_model?: HeartbeatRouteModel;
}
export type HeartbeatCreate = HeartbeatSettings & { readonly command_id: string; readonly first_due_at: string };
export type HeartbeatUpdate = HeartbeatSettings & { readonly command_id: string; readonly schedule_id: string; readonly expected_revision: number; readonly next_due_at?: string };
export interface HeartbeatRelease { readonly command_id: string; readonly occurrence_id: string; readonly expected_resolution_revision: number }

import type { ModelBindingId, ExecutionMode } from './schemas';

/** Display context is projected from the current sanitized provider topology. */
export interface HostBinding {
  readonly model_binding_id: ModelBindingId; readonly account_id: string; readonly route_type_id: string;
  readonly vendor_model_id: string | null; readonly execution_mode: ExecutionMode; readonly label: string;
  readonly account_label?: string; readonly billing_lane_id: string; readonly billing_lane_label?: string;
  readonly route_instance_id: string; readonly route_label?: string; readonly intended_class: string;
}

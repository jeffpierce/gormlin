import type { ExecutionMode } from './schemas';
import type { HostBinding } from './hostBindingWire';

export interface ExpectedBinding {
  readonly model_binding_id: string; readonly account_id: string; readonly route_instance_id: string;
  readonly route_type_id: string; readonly vendor_model_id: string; readonly execution_mode: ExecutionMode; readonly billing_lane_id: string;
}

export function expectedBindingOf(binding: HostBinding): ExpectedBinding | null {
  if (!binding.model_binding_id || !binding.account_id || !binding.route_instance_id || !binding.route_type_id
    || !binding.vendor_model_id || !binding.execution_mode || !binding.billing_lane_id) return null;
  return { model_binding_id: binding.model_binding_id, account_id: binding.account_id,
    route_instance_id: binding.route_instance_id, route_type_id: binding.route_type_id,
    vendor_model_id: binding.vendor_model_id, execution_mode: binding.execution_mode,
    billing_lane_id: binding.billing_lane_id };
}

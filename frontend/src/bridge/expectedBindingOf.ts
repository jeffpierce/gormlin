import type { BindingIntent } from './generated/expectedBinding.gen';
import type { HostBinding } from './hostBindingWire';

/** The identity the page observed when it picked a binding, or null while any part is still unknown. */
export function expectedBindingOf(binding: HostBinding): BindingIntent | null {
  if (!binding.model_binding_id || !binding.account_id || !binding.route_instance_id || !binding.route_type_id
    || !binding.vendor_model_id || !binding.execution_mode || !binding.billing_lane_id) return null;
  return { model_binding_id: binding.model_binding_id, account_id: binding.account_id,
    route_instance_id: binding.route_instance_id, route_type_id: binding.route_type_id,
    vendor_model_id: binding.vendor_model_id, execution_mode: binding.execution_mode,
    billing_lane_id: binding.billing_lane_id };
}

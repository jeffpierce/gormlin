import type { HostBinding } from './hostBindingWire';
import type { ProviderTopology, ProviderTopologyRuntimeBinding } from './generated/providers.gen';
import type { BindingCoordinate } from './generated/providers.gen';

export function modelCoordinate(b: ProviderTopologyRuntimeBinding): BindingCoordinate {
  return { model_binding_id: b.model_binding_id, account_id: b.account_id, route_instance_id: b.route_instance_id,
    route_type_id: b.route_type_id, route_generation: b.route_generation, vendor_model_id: b.vendor_model_id, execution_mode: b.execution_mode };
}
export const sameModelCoordinate = (a: BindingCoordinate, b: BindingCoordinate) =>
  (Object.keys(a) as (keyof BindingCoordinate)[]).every((key) => a[key] === b[key]);
export const currentProviderTopology = (view: ProviderTopology) =>
  view.runtime_state === 'active' && view.config_revision > 0 && view.config_revision === view.runtime_revision;

export function activatedModelBases(view: ProviderTopology): readonly ProviderTopologyRuntimeBinding[] {
  if (!currentProviderTopology(view)) return [];
  const seen = new Set<string>();
  return view.runtime_bindings.filter((runtime) => {
    const configured = view.bindings.find((b) => b.model_binding_id === runtime.model_binding_id);
    const route = view.routes.find((r) => r.route_instance_id === runtime.route_instance_id);
    const account = view.accounts.find((a) => a.account_id === runtime.account_id);
    if (seen.has(runtime.model_binding_id) || !configured?.enabled || configured.status !== 'activated'
      || !sameModelCoordinate(modelCoordinate(runtime), configured) || configured.billing_lane_id !== runtime.billing_lane_id
      || configured.credential_reference_id !== runtime.credential_reference_id
      || !account?.enabled || !route?.enabled || route.account_id !== runtime.account_id
      || route.generation !== runtime.route_generation || route.route_type_id !== runtime.route_type_id
      || route.credential_reference_id !== runtime.credential_reference_id) return false;
    seen.add(runtime.model_binding_id); return true;
  });
}

export function baseBindingLabel(view: ProviderTopology, binding: ProviderTopologyRuntimeBinding): string {
  const label = view.bindings.find((b) => b.model_binding_id === binding.model_binding_id)?.label || binding.model_binding_id;
  const route = view.routes.find((r) => r.route_instance_id === binding.route_instance_id)?.label || binding.route_instance_id;
  const payer = view.billing_lanes.find((l) => l.billing_lane_id === binding.billing_lane_id)?.label || binding.billing_lane_id;
  return `${label} · ${binding.account_label || binding.account_id} · ${route} · ${payer} · ${binding.execution_mode}`;
}

export function chatBindingsFromTopology(view: ProviderTopology): readonly HostBinding[] {
  if (!currentProviderTopology(view)) throw new Error('Chat models were not refreshed: provider configuration and active runtime do not match. Resolve the provider hold, then refresh.');
  return activatedModelBases(view).map((runtime) => {
    const configured = view.bindings.find((b) => b.model_binding_id === runtime.model_binding_id)!;
    return { model_binding_id: runtime.model_binding_id as HostBinding['model_binding_id'], account_id: runtime.account_id,
      route_type_id: runtime.route_type_id, vendor_model_id: runtime.vendor_model_id, execution_mode: runtime.execution_mode,
      label: configured.label, account_label: runtime.account_label, billing_lane_id: runtime.billing_lane_id,
      billing_lane_label: view.billing_lanes.find((l) => l.billing_lane_id === runtime.billing_lane_id)?.label,
      route_instance_id: runtime.route_instance_id, route_label: view.routes.find((r) => r.route_instance_id === runtime.route_instance_id)?.label,
      intended_class: runtime.intended_class };
  });
}

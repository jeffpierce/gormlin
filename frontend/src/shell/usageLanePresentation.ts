import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { RouteModelChoice } from '../bridge/routeModelChoiceWire';

export interface SelectedBindingLaneHint {
  readonly intendedClass?: string;
  readonly accountLabel?: string;
  readonly billingLaneId?: string;
  readonly billingLaneLabel?: string;
}

export function selectedRouteLane(topology: ProviderTopologyObservation | undefined, choice: RouteModelChoice | undefined): SelectedBindingLaneHint | undefined {
  const view = topology?.view;
  if (!choice || !view || topology?.stale || view.runtime_state !== 'active' ||
    view.config_revision !== view.runtime_revision) return undefined;
  const route = view.routes.find((item) => item.route_instance_id === choice.route_instance_id &&
    item.account_id === choice.account_id && item.route_type_id === choice.route_type_id &&
    item.credential_reference_id === choice.credential_reference_id &&
    item.billing_lane_id === choice.billing_lane_id && item.enabled);
  const account = view.accounts.find((item) => item.account_id === choice.account_id && item.enabled);
  const lane = view.billing_lanes.find((item) => item.billing_lane_id === choice.billing_lane_id);
  if (!route || !account || !lane || !lane.intended_class) return undefined;
  return { intendedClass: lane.intended_class, accountLabel: account.label,
    billingLaneId: lane.billing_lane_id, billingLaneLabel: lane.label };
}

export function currentBillingLaneLabel(topology: ProviderTopologyObservation | undefined, laneId: string): string | undefined {
  const view = topology?.view;
  if (!view || topology?.stale || view.runtime_state !== 'active' || view.config_revision !== view.runtime_revision) return undefined;
  return view.billing_lanes.find((lane) => lane.billing_lane_id === laneId)?.label;
}

import type { RouteModelIntent } from './generated/routeModelChoice.gen';

/** Exact nonsecret route/model coordinate revalidated by the host at message admission.
 * A route-pool reference sets pool_id and leaves every other field empty. */
export type RouteModelChoice = RouteModelIntent;

export function sameRouteModel(a: RouteModelChoice, b: RouteModelChoice): boolean {
  if (a.pool_id || b.pool_id) return a.pool_id === b.pool_id;
  return a.account_id === b.account_id && a.route_instance_id === b.route_instance_id
    && a.route_type_id === b.route_type_id && a.route_generation === b.route_generation
    && a.credential_reference_id === b.credential_reference_id && a.credential_generation === b.credential_generation
    && a.configuration_revision === b.configuration_revision && a.billing_lane_id === b.billing_lane_id
    && a.vendor_model_id === b.vendor_model_id && a.execution_mode === b.execution_mode
    && a.explicit_unverified === b.explicit_unverified && a.pool_id === b.pool_id;
}

/** Operator choice: route generations and observations are refreshed evidence. */
export function sameRouteModelSelection(a: RouteModelChoice, b: RouteModelChoice): boolean {
  if (a.pool_id || b.pool_id) return a.pool_id === b.pool_id;
  return a.account_id === b.account_id && a.route_instance_id === b.route_instance_id
    && a.route_type_id === b.route_type_id && a.credential_reference_id === b.credential_reference_id
    && a.billing_lane_id === b.billing_lane_id && a.vendor_model_id === b.vendor_model_id
    && a.execution_mode === b.execution_mode && a.explicit_unverified === b.explicit_unverified && a.pool_id === b.pool_id;
}

/** A route-pool reference as a model choice. */
export function poolRouteChoice(poolId: string): RouteModelChoice {
  return { pool_id: poolId, account_id: '', route_instance_id: '', route_type_id: '', route_generation: 0,
    credential_reference_id: '', credential_generation: 0, configuration_revision: 0, billing_lane_id: '',
    vendor_model_id: '', execution_mode: 'ordinary', observation_id: '' };
}

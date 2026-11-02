/** Exact nonsecret route/model coordinate revalidated at message admission. */
export interface RouteModelChoice {
  readonly account_id: string;
  readonly route_instance_id: string;
  readonly route_type_id: string;
  readonly route_generation?: number;
  readonly credential_reference_id: string;
  readonly credential_generation?: number;
  readonly configuration_revision?: number;
  readonly billing_lane_id: string;
  readonly vendor_model_id: string;
  readonly execution_mode: 'ordinary' | 'native_agent';
  readonly observation_id?: string;
  /** Explicit operator escape when this route's latest inventory failed. */
  readonly explicit_unverified?: true;
  /** Set only on a route-pool reference: every other field is then empty and the host picks a member per message. */
  readonly pool_id?: string;
}

const bounded = (value: unknown): value is string => typeof value === 'string'
  && value.length > 0 && value.length <= 1024 && !/[\u0000-\u001f]/.test(value);
const optionalGeneration = (value: unknown): boolean => value === undefined
  || (Number.isSafeInteger(value) && (value as number) >= 0);

/** Host-owned choices may omit generation and observation metadata; the route
 * and payer identity are the operator's semantic selection. */
export function validRouteModelChoice(value: unknown): value is RouteModelChoice {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const choice = value as Record<string, unknown>;
  if (choice.pool_id !== undefined) return bounded(choice.pool_id);
  return bounded(choice.account_id) && bounded(choice.route_instance_id) && bounded(choice.route_type_id)
    && bounded(choice.credential_reference_id) && bounded(choice.billing_lane_id) && bounded(choice.vendor_model_id)
    && (choice.observation_id === undefined || bounded(choice.observation_id)
      || (choice.explicit_unverified === true && choice.observation_id === ''))
    && optionalGeneration(choice.route_generation) && optionalGeneration(choice.credential_generation)
    && optionalGeneration(choice.configuration_revision)
    && (choice.explicit_unverified === undefined || choice.explicit_unverified === true)
    && (choice.execution_mode === 'ordinary' || choice.execution_mode === 'native_agent');
}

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
  return { pool_id: poolId, account_id: '', route_instance_id: '', route_type_id: '', credential_reference_id: '',
    billing_lane_id: '', vendor_model_id: '', execution_mode: 'ordinary' };
}

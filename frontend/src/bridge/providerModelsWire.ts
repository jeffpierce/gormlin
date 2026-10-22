import type { ModelCapabilities } from './modelCapabilities';

export const MODEL_READ = 'gormlin.provider.models.read.v1' as const;
export const MODEL_REFRESH = 'gormlin.provider.models.refresh.v1' as const;

export interface ModelRouteBinding {
  readonly model_binding_id: string; readonly account_id: string; readonly route_instance_id: string;
  readonly route_type_id: string; readonly route_generation: number; readonly vendor_model_id: string;
  readonly execution_mode: 'ordinary' | 'native_agent';
}
export interface DiscoveredModel {
  readonly id: string; readonly display_name?: string; readonly methods?: readonly string[];
  readonly input_token_limit?: number; readonly output_token_limit?: number;
  readonly digest?: string; readonly remote_model?: string; readonly remote_host?: string;
  readonly unavailable_reason?: string;
  readonly capabilities?: ModelCapabilities;
  readonly line?: string;
  readonly released_at?: string;
  /** Provider catalog object creation time; distinct from a release date. */
  readonly created_at?: string;
  readonly lifecycle?: string;
}
export interface ModelObservation {
  readonly observation_id: string; readonly started_at: string; readonly finished_at?: string;
  readonly configuration_revision: number; readonly binding: ModelRouteBinding;
  readonly credential_reference: string; readonly credential_generation: number;
  readonly outcome: 'success' | 'failed' | 'unavailable'; readonly cause: string;
  readonly models?: readonly DiscoveredModel[]; readonly model_count: number; readonly provider_request_id?: string;
}
export interface ModelSnapshot {
  readonly requested_binding: ModelRouteBinding; readonly observed_configuration_revision: number;
  readonly current: boolean; readonly refreshing: boolean; readonly stale: boolean;
  readonly latest_attempt?: ModelObservation; readonly last_success?: ModelObservation;
}
export interface ModelReply {
  readonly schema_version: typeof MODEL_READ | typeof MODEL_REFRESH;
  readonly snapshot: ModelSnapshot; readonly refresh?: ModelObservation;
}

// The bridge sends inventory only in last_success. Refresh and latest_attempt
// are receipts without models, even when that same observation succeeded.
export function currentModelInventory(reply: ModelReply): ModelObservation | undefined {
  const { snapshot } = reply;
  const attempt = reply.refresh ?? snapshot.latest_attempt;
  const inventory = snapshot.last_success;
  if (!snapshot.current || snapshot.stale || !attempt || !inventory
    || attempt.outcome !== 'success' || inventory.outcome !== 'success'
    || attempt.observation_id !== inventory.observation_id
    || attempt.configuration_revision !== inventory.configuration_revision
    || snapshot.observed_configuration_revision !== inventory.configuration_revision
    || attempt.credential_reference !== inventory.credential_reference
    || attempt.credential_generation !== inventory.credential_generation) return undefined;
  const coordinate = snapshot.requested_binding;
  if ((Object.keys(coordinate) as (keyof ModelRouteBinding)[]).some((key) =>
    coordinate[key] !== attempt.binding[key] || coordinate[key] !== inventory.binding[key])) return undefined;
  return inventory;
}

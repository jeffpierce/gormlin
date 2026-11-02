import type { CompatRouteView } from './compatProbeWire';
import type { NativeHomeAffinity } from './nativeHomeWire';
import type { OllamaPlanCreditPlan, PlanCreditProjection } from './planCreditWire';
export const PROVIDER_TOPOLOGY_SCHEMA = 'gormlin.provider.topology.read.v2' as const;

export type ProviderTopologyState =
  | 'configured' | 'active' | 'held' | 'closed' | 'unavailable' | 'revision_mismatch';
export type ProviderBindingStatus = 'configured' | 'activated' | 'held';
export type ProviderExecutionMode = 'ordinary' | 'native_agent';
export type ProviderRouteReadiness = 'ready' | 'needs_attention' | 'not_checked';
export type ProviderCredentialEvidence = 'resolved' | 'missing' | 'failed';
export interface ProviderRouteReadinessEvidence {
  readonly credential: ProviderCredentialEvidence;
  readonly last_listing_at?: string;
  readonly last_listing_ok?: boolean;
  readonly last_listing_model_count?: number;
  readonly last_reply_at?: string;
  readonly last_reply_ok?: boolean;
}

export interface ProviderTopologyVendor {
  readonly vendor_id: string; readonly label: string; readonly enabled: boolean;
}
export interface ProviderTopologyAccount {
  readonly account_id: string; readonly vendor_id: string; readonly label: string;
  readonly purpose: string; readonly enabled: boolean;
  /** The account's hosted image generation opt-in (Admin > Providers); absent means off. */
  readonly image_generation?: boolean;
  readonly plan_credit_plan?: OllamaPlanCreditPlan;
  readonly plan_credit_billing_day?: number;
  readonly plan_credit_custom_amount?: string;
  readonly plan_credit?: PlanCreditProjection;
}
export interface ProviderTopologyBillingLane {
  readonly billing_lane_id: string; readonly label: string; readonly intended_class: string;
}
/** Where a credential is read from, never the credential itself. */
export type ProviderCredentialSourceClass = 'environment' | 'pasted_key' | 'sign_in_file' | 'local_endpoint';
export interface ProviderTopologyCredential {
  readonly credential_reference_id: string; readonly account_id: string;
  readonly source_id: string; readonly enabled: boolean;
  readonly source_class?: ProviderCredentialSourceClass;
  readonly source_kind?: string;
  /** The variable NAME an environment source reads. */
  readonly environment_name?: string;
  /** The directory a sign-in file source reads (a Codex home or the Claude Code config directory). */
  readonly sign_in_location?: string;
  /** A Codex sign-in's observed state. */
  readonly sign_in_state?: 'chatgpt' | 'not_signed_in' | 'not_chatgpt' | 'unreadable';
  /** Short non-reversible fingerprint of the ChatGPT login it last held, and since when. */
  readonly sign_in_login?: string;
  readonly sign_in_login_since?: string;
  readonly sign_in_previous_login?: string;
  readonly sign_in_login_changed_at?: string;
  /** One sentence naming a payer problem with this sign-in, and its closed cause. */
  readonly sign_in_notice?: string;
  /** When a sign-in file's current access token stops being accepted (RFC 3339); expiry_cause says why it could not be read. Absent for keys, which do not expire. */
  readonly access_expires_at?: string;
  readonly expiry_cause?: string;
  readonly sign_in_notice_cause?: 'not_signed_in' | 'not_chatgpt' | 'unreadable' | 'shared_sign_in' | 'shared_login' | 'login_changed';
}
export interface ProviderTopologyRoute {
  readonly route_instance_id: string; readonly account_id: string; readonly route_type_id: string;
  readonly credential_reference_id: string; readonly label: string; readonly enabled: boolean;
  readonly generation: number; readonly billing_lane_id?: string;
  readonly execution_modes: readonly ProviderExecutionMode[];
  readonly availability?: 'active' | 'unavailable' | 'disabled' | 'pending';
  readonly unavailable_cause?: string;
  readonly unavailable_message?: string;
  readonly unavailable_at?: string;
  readonly readiness: ProviderRouteReadiness;
  readonly evidence: ProviderRouteReadinessEvidence;
  readonly cause?: string;
  /** Set only on an RT-OPENAI-COMPAT-HTTP route: non-secret registration plus stored dialect. */
  readonly compat?: CompatRouteView;
}
export interface ProviderTopologyBinding {
  readonly model_binding_id: string; readonly route_instance_id: string; readonly account_id: string;
  readonly route_type_id: string; readonly route_generation: number; readonly vendor_model_id: string;
  readonly execution_mode: ProviderExecutionMode; readonly billing_lane_id: string; readonly label: string;
  readonly enabled: boolean; readonly status: ProviderBindingStatus; readonly hold_cause?: string;
  readonly credential_reference_id?: string; readonly credential_generation?: number;
  readonly resolver_revision?: number; readonly source_revision?: number;
  readonly reference_revision?: number; readonly grant_revision?: number;
  readonly pin_id?: string; readonly pin_revision?: number; readonly subject_namespace?: string;
}
export type ProviderTopologyNativeHome = NativeHomeAffinity;
export interface ProviderTopologyRuntimeBinding {
  readonly model_binding_id: string; readonly account_id: string; readonly route_instance_id: string;
  readonly route_type_id: string; readonly route_generation: number; readonly vendor_model_id: string;
  readonly execution_mode: ProviderExecutionMode; readonly vendor_id: string; readonly account_label: string;
  readonly billing_lane_id: string; readonly intended_class: string; readonly configured_auth_source: string;
  readonly credential_reference_id: string; readonly credential_generation: number; readonly pin_id: string;
  readonly pin_revision: number; readonly expected_auth_class: string;
  readonly native_home: ProviderTopologyNativeHome; readonly credential_expires_at?: string;
}
export interface ProviderTopologyResource {
  readonly route_instance_id: string; readonly generation: number; readonly status: string;
  readonly credential_generation?: number;
  readonly active: boolean; readonly candidate_pins: number; readonly lease_count: number;
  readonly retirement_failed: boolean;
}
export interface ProviderTopologyHold { readonly target_id: string; readonly cause: string }

export interface ProviderTopologyPayload {
  readonly schema_version: string; readonly config_revision: number; readonly runtime_revision: number;
  readonly runtime_state: ProviderTopologyState; readonly vendors: readonly ProviderTopologyVendor[];
  readonly accounts: readonly ProviderTopologyAccount[];
  readonly billing_lanes: readonly ProviderTopologyBillingLane[];
  readonly credentials: readonly ProviderTopologyCredential[];
  readonly routes: readonly ProviderTopologyRoute[]; readonly bindings: readonly ProviderTopologyBinding[];
  readonly runtime_bindings: readonly ProviderTopologyRuntimeBinding[];
  readonly resources: readonly ProviderTopologyResource[]; readonly holds: readonly ProviderTopologyHold[];
}

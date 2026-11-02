/** Versioned D03 usage-summary wire types. Dates are RFC3339 UTC strings. */
import type { Allowance } from '../bridge/allowanceWire';
import type { RouteModelChoice } from '../bridge/routeModelChoiceWire';
import type { PricingEstimate } from '../pricing/pricingWire';
import type { BillingSummary } from './billingWire';
import type { UsageWindowValuation } from './usageWindowValuationWire';
import type { UsagePlanCredit } from '../bridge/planCreditWire';
export interface UsageCounters {
  readonly input_tokens: number | null;
  readonly output_tokens: number | null;
  readonly cache_read_tokens: number | null;
  readonly cache_write_tokens: number | null;
  readonly reasoning_tokens: number | null;
  readonly total_tokens: number | null;
}

export interface UsageFilter {
  readonly account_id?: string;
  readonly route_instance_id?: string;
  readonly model_binding_id?: string;
  readonly billing_lane_id?: string;
  readonly conversation_id?: string;
}

export interface UsageSummaryRequest {
  readonly calendar_date?: 'today' | string;
  readonly calendar_timezone?: 'local' | 'UTC';
  readonly selected_binding_id?: string;
  readonly context_conversation_id?: string;
  readonly selected_route_model?: RouteModelChoice;
  readonly window_start?: string;
  readonly window_end?: string;
  readonly filter: UsageFilter;
  readonly limit?: number;
  readonly cursor?: string;
  readonly expected_revision?: string;
}

export interface UsageBindingMetadata {
  readonly vendor_id: string;
  readonly account_label: string;
  readonly billing_lane_id: string;
  readonly intended_class: string;
  readonly configured_auth_source: string;
}

export interface UsageBindingCoordinate {
  readonly model_binding_id: string;
  readonly account_id: string;
  readonly route_instance_id: string;
  readonly route_type_id: string;
  readonly route_generation: number;
  readonly vendor_model_id: string;
  readonly execution_mode: 'ordinary' | 'native_agent' | string;
}

export interface ProviderSession {
  readonly provider_session_id: string;
  readonly provider_turn_id?: string;
  readonly provider_generation: number | null;
}

export interface UsageAttribution {
  readonly attempt_id: string;
  readonly operation_id: string;
  readonly trace_id: string;
  readonly command_id: string;
  readonly message_id: string;
  readonly message_generation: number;
  readonly conversation_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly standing_agent_id: string;
  readonly agent_run_id: string | null;
  readonly dispatch_ordinal: number;
  readonly requested_binding: UsageBindingCoordinate;
  readonly selected_binding: UsageBindingCoordinate;
  readonly metadata: UsageBindingMetadata;
  readonly credential_reference_id: string;
  readonly credential_generation: number;
  readonly credential_source: string;
  readonly effective_auth_source: string | null;
  readonly auth_evidence_class: string;
  readonly config_revision: string | number | null;
  readonly native_context_mode: string;
  readonly source_receipt_id: string;
  readonly provider_session: ProviderSession | null;
  readonly admitted_at: string;
  readonly historical: boolean;
}

export interface UsageObservation {
  readonly source: string;
  readonly source_key: string;
  readonly scope: string;
  readonly counters: UsageCounters;
  readonly last: UsageCounters | null;
  /** Numeric allowlisted facts; the UI deliberately does not render this body. */
  readonly raw_facts: unknown;
  readonly provider_request_id: string;
  readonly provider_session: ProviderSession | null;
  readonly observed_at: string;
  readonly evidence_class: string;
  readonly complete: boolean;
  readonly reason: string;
}

export interface UsageTotals {
  readonly counters: UsageCounters;
  readonly token_coverage?: { readonly input_gap_attempts: number; readonly output_gap_attempts: number; readonly pending_attempts: number };
  readonly attempts: number;
  readonly calls: number | null;
  readonly unmarked_calls: number;
  readonly effect_attempts: number;
  readonly complete_attempts: number;
  readonly partial_attempts: number;
  readonly unobserved_attempts: number;
}

export interface UsageBucket {
  readonly vendor_id: string;
  readonly account_id: string;
  readonly account_label: string;
  readonly route_instance_id: string;
  readonly route_generation: number;
  readonly route_type_id: string;
  readonly model_binding_id: string;
  readonly vendor_model_id: string;
  readonly billing_lane_id: string;
  readonly intended_class: string;
  readonly observed_billing_classification: string | null;
  readonly billing_evidence_class: string;
  readonly money_amount: string | null;
  readonly money_currency: string | null;
  readonly totals: UsageTotals;
}

export interface UsageAttemptView {
  readonly attribution: UsageAttribution;
  readonly effect_at: string | null;
  readonly dispatched_at: string | null;
  readonly finished_at: string | null;
  readonly outcome: string;
  readonly coverage: string;
  readonly reason: string;
  readonly counters: UsageCounters;
  readonly evidence_count: number;
  readonly last_source: string;
  readonly last_observed_at: string | null;
  readonly last_observation_id?: string;
  readonly usage_evidence_class: string;
  readonly receipt_id: string;
  readonly provider_request_id: string;
  readonly first_evidence_id: string;
  readonly latest_evidence_id: string;
  readonly provider_session: ProviderSession | null;
  readonly native_continuation: { readonly mode: string; readonly reason: string } | null;
  readonly last_observation: UsageObservation | null;
}

export interface UsageTypedError {
  readonly code: string;
  readonly phase: string;
  readonly retryability: string;
  readonly fallback: string;
  readonly resumption: string;
  readonly presentation: string;
  readonly message: string;
  readonly underlying_cause: unknown;
}

export interface UsageSummaryReply {
  readonly lanes?: readonly UsageGroup[];
  readonly calendar_date: string;
  readonly calendar_timezone: 'local' | 'UTC' | string;
  readonly providers: readonly UsageGroup[];
  readonly agents: readonly UsageGroup[];
  readonly sessions: readonly UsageGroup[];
  readonly live: UsageLiveProjection;
  readonly context_window: ContextWindowMeasurement;
  readonly revision: string;
  readonly as_of: string;
  readonly window_start: string;
  readonly window_end: string;
  readonly timezone: string;
  readonly filter: UsageFilter;
  readonly totals: UsageTotals;
  readonly buckets: readonly UsageBucket[];
  readonly attempts: readonly UsageAttemptView[];
  readonly valuation?: UsageValuationReply;
  readonly valuation_reason?: string;
  readonly window_valuation?: UsageWindowValuation;
  readonly window_valuation_reason?: string;
  readonly plan_credits?: readonly UsagePlanCredit[];
  readonly allowances: readonly AccountAllowance[];
  readonly plan_credit_reason?: string;
  readonly billing?: BillingSummary;
  readonly next_cursor: string;
  readonly error?: UsageTypedError | null;
  /** Client-side request scope attached only after response validation. */
  readonly validated_context_scope?: ValidatedContextScope;
}

export interface UsageAttemptValuation {
  readonly attempt_id: string;
  readonly measurement_fingerprint?: string;
  readonly state: 'estimated' | 'not_applicable' | 'unavailable';
  readonly kind?: 'api_equivalent' | 'estimated_api_cost';
  readonly reason?: string;
  readonly estimate?: PricingEstimate;
}

export interface UsageValuationReply {
  readonly observed_at: string;
  readonly attempts: readonly UsageAttemptValuation[];
}

export interface ValidatedContextScope {
  readonly conversation_id?: string;
  readonly selected_binding_id?: string;
  readonly selected_route_model?: RouteModelChoice;
}

export type ContextWindowSource = 'route_inventory' | 'native_provider' | 'vendor_documented' | 'configured_window' | 'gormlin_default';

export interface ContextWindowMeasurement {
  readonly budget_source?: 'current_configuration' | 'accepted_operation' | 'historical_request' | 'unavailable';
  readonly budget_reason?: string;
  readonly budget_config_revision?: string;
  readonly budget_operation_id?: string;
  readonly budget_standing_agent_id?: string;
  /** Discriminates provider-native context facts from route inventory joins. */
  readonly measurement_source?: 'route_inventory' | 'native_provider' | 'conversation_estimate';
  /** 'estimated': input tokens come from an earlier request on a different model. */
  readonly status: 'observed' | 'estimated' | 'pending' | 'failed' | 'unavailable';
  readonly reason: string;
  readonly conversation_id?: string;
  readonly input_tokens: number | null;
  /** Raw input window, from the source named by window_source. */
  readonly window_tokens: number | null;
  /** Where window_tokens came from, in the host's resolution order. */
  readonly window_source?: ContextWindowSource;
  /** Why a higher-priority window source was not used. */
  readonly window_source_reason?: string;
  /** Vendor whose documentation supplied a vendor_documented window. */
  readonly window_source_vendor?: string;
  /** The documented window is the page's context window minus max output (no stated maximum input). */
  readonly window_source_derived?: boolean;
  /** 'long_context_pricing_tier': window_tokens is the vendor's long-context price tier, not the model limit. */
  readonly window_capped?: 'long_context_pricing_tier';
  /** Model's trained limit when a window is capped or operator-overridden; price tier fields remain optional. */
  readonly window_model_limit_tokens?: number;
  readonly window_price_tier_tokens?: number;
  readonly window_long_context_opt_in?: boolean;
  /** Agent-configured context budget; never a provider observation. */
  readonly configured_window_tokens?: number | null;
  /** Policy-usable context after preserving reply and controlled-compaction reserve. */
  readonly usable_tokens: number | null;
  readonly reserve_tokens: number | null;
  readonly attempt_id?: string;
  /** Admission supplying this operation's retained model limit. */
  readonly window_attempt_id?: string;
  readonly window_observed_at?: string | null;
  readonly observation_id?: string;
  /** Inventory observation recorded with the request that produced usage. */
  readonly request_observation_id?: string;
  /** Native source evidence; not a model inventory coordinate. */
  readonly provider_observation_id?: string;
  readonly provider_session_id?: string;
  readonly provider_turn_id?: string;
  readonly model_id?: string;
  readonly selected_binding_id?: string;
  readonly observed_at?: string | null;
  readonly newer_attempt_id?: string;
  readonly newer_admitted_at?: string | null;
}

export interface UsageGroup {
  readonly id: string;
  readonly totals: UsageTotals;
  readonly buckets: readonly UsageBucket[];
  readonly started_at: string | null;
  readonly ended_at: string | null;
}

export interface UsageLiveProjection {
  readonly as_of: string;
  readonly scope: string;
  readonly active_sessions: number | null;
  readonly active_operations: number | null;
  readonly selected_binding: UsageBindingCoordinate | null;
  readonly selected_metadata: UsageBindingMetadata | null;
  readonly reason: string;
}

/** One subscription account's newest reported allowance; `allowance` is absent when none was ever reported. */
export interface AccountAllowance {
  readonly account_id: string;
  readonly account_label: string;
  readonly vendor_id: string;
  readonly observed_at?: string;
  readonly allowance?: Allowance;
}

export interface SubscriptionPeriodScope {
  readonly account_id: string;
  readonly vendor_id: string;
  readonly period_start: string;
  readonly period_end: string;
}

export interface SubscriptionChargeEvidence extends SubscriptionPeriodScope {
  readonly evidence_id: string;
  readonly command_id: string;
  readonly recorded_by_principal: string;
  readonly supersedes_evidence_id?: string;
  readonly amount: string;
  readonly currency: string;
  readonly evidence_source: string;
  readonly recorded_at: string;
}

export interface SubscriptionChargeHistoryReply extends SubscriptionPeriodScope {
  readonly evidence: readonly SubscriptionChargeEvidence[];
  readonly next_cursor?: string;
}

export interface SubscriptionChargeInput extends SubscriptionPeriodScope {
  readonly command_id: string;
  readonly amount: string;
  readonly currency: string;
  readonly evidence_source: string;
  readonly supersedes_evidence_id?: string;
}

export interface SubscriptionAPICurrencyValue {
  readonly currency: string;
  readonly service_tier: string;
  readonly service_tier_basis: string;
  readonly pricing_snapshot_ids: readonly string[];
  readonly known_subtotal: string;
  readonly priced_attempts: number;
  readonly complete_amount_attempts: number;
  readonly partial_amount_attempts: number;
  readonly unknown_amount_attempts: number;
}

export interface SubscriptionPeriodComparisonReply extends SubscriptionPeriodScope {
  readonly usage_revision: string;
  readonly usage_captured_at: string;
  readonly local_usage_scan_complete: boolean;
  readonly local_observation_limitation: string;
  readonly observed_attempts: number;
  readonly mismatched_account_attempts: number;
  readonly mismatched_vendor_attempts: number;
  readonly complete_attempts: number;
  readonly partial_attempts: number;
  readonly unknown_attempts: number;
  readonly historical_attempts: number;
  readonly counters: {
    readonly input_tokens: number | null;
    readonly output_tokens: number | null;
    readonly cache_read_tokens: number | null;
    readonly cache_write_tokens: number | null;
    readonly cache_write_5m_tokens: number | null;
    readonly cache_write_1h_tokens: number | null;
    readonly reasoning_tokens: number | null;
    readonly total_tokens: number | null;
  };
  readonly api_equivalent_attempts: number;
  readonly api_equivalent_unknown_attempts: number;
  readonly api_equivalent_by_currency: readonly SubscriptionAPICurrencyValue[];
  readonly charge_evidence?: SubscriptionChargeEvidence;
  readonly charge_evidence_reason?: string;
}

export interface SubscriptionComparisonClient {
  recordSubscriptionCharge(input: SubscriptionChargeInput): Promise<SubscriptionChargeEvidence>;
  subscriptionChargeHistory(scope: SubscriptionPeriodScope, cursor?: string): Promise<SubscriptionChargeHistoryReply>;
  compareSubscriptionPeriod(scope: SubscriptionPeriodScope): Promise<SubscriptionPeriodComparisonReply>;
}

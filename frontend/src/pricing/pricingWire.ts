export type PricingVendor = 'openai' | 'anthropic' | 'gemini' | 'ollama';

export const pricingVendorName = (vendor: PricingVendor): string =>
  vendor === 'openai' ? 'OpenAI' : vendor === 'anthropic' ? 'Anthropic' : vendor === 'ollama' ? 'Ollama' : 'Gemini';

export interface PricingRefreshPolicy {
  readonly enabled: boolean;
  readonly check_interval_seconds: number;
  readonly max_age_seconds: number;
}

export interface PricingStatus {
  readonly observation_id?: string;
  readonly vendor_id: PricingVendor;
  readonly source_url: string;
  readonly state: string;
  readonly last_observed_at?: string;
  readonly last_success_at?: string;
  readonly effective_date?: string;
  readonly content_sha256?: string;
  readonly parser_version?: string;
  readonly snapshot_id?: string;
  readonly failure_code?: string;
  readonly failure_cause?: string;
}

export interface PricingRate {
  readonly vendor_id: string;
  readonly vendor_model_id?: string;
  readonly model_display_name: string;
  readonly model_observation_id?: string;
  readonly model_documentation_url?: string;
  readonly service_tier: string;
  readonly rate_period?: string;
  readonly off_peak_window?: {
    readonly weekday_peak_start_minute_utc: number;
    readonly weekday_peak_end_minute_utc: number;
    readonly weekend_off_peak_all_day: boolean;
  };
  readonly context_band?: string;
  readonly context_min_inclusive?: number;
  readonly context_max_exclusive?: number;
  readonly category: string;
  readonly currency: string;
  readonly price_per_million_tokens?: string;
  readonly available: boolean;
  readonly source_locator: string;
}

export interface PricingSnapshot {
  readonly snapshot_id: string;
  readonly vendor_id: PricingVendor;
  readonly source_url: string;
  readonly content_sha256: string;
  readonly observed_at: string;
  readonly effective_date?: string;
  readonly parser_version: string;
  readonly calculation_version: string;
  readonly currency: string;
  readonly rates: readonly PricingRate[];
}

export type PricingSnapshotMetadata = Omit<PricingSnapshot, 'rates'>;

export interface PricingEstimate {
  readonly estimate_id: string;
  readonly attempt_id: string;
  readonly measurement_fingerprint?: string;
  readonly original_estimate_id?: string;
  readonly vendor_id: string;
  readonly vendor_model_id: string;
  readonly model_display_name: string;
  readonly service_tier: string;
  readonly service_tier_basis?: string;
  readonly kind: string;
  readonly amount: string | null;
  readonly valued_subtotal?: string;
  readonly currency: string | null;
  readonly coverage: string;
  readonly missing_categories: readonly string[];
  readonly pricing_snapshot_id?: string;
  readonly calculation_version: string;
  readonly calculated_at: string;
  readonly components: readonly PricingComponent[];
}

export interface PricingComponent {
  readonly category: string;
  readonly observed_tokens?: number;
  readonly price_per_million_tokens?: string;
  readonly amount?: string;
  readonly currency?: string;
  readonly coverage: string;
  readonly rate_period?: string;
  readonly rate_basis?: string;
  readonly reason?: string;
  /** Per-item pricing (one generated image at its published price). */
  readonly units?: number;
  readonly unit?: string;
  readonly unit_price?: string;
}

export interface PricingClient {
  pricingStatus(): Promise<{
    readonly observed_at: string;
    readonly refresh_policy?: PricingRefreshPolicy;
    readonly sources: readonly PricingStatus[];
  }>;
  pricingSnapshots(vendor_id: PricingVendor, cursor?: string): Promise<{
    readonly vendor_id: string;
    readonly snapshots: readonly PricingSnapshotMetadata[];
    readonly next_cursor: string;
  }>;
  pricingSnapshot(snapshot_id: string): Promise<PricingSnapshot>;
  pricingEstimate(estimate_id: string): Promise<PricingEstimate>;
  refreshPricing(vendor_id: PricingVendor): Promise<{ readonly status: PricingStatus; readonly snapshot?: PricingSnapshot }>;
  recalculatePricing(estimate_id: string, snapshot_id: string): Promise<PricingEstimate>;
}

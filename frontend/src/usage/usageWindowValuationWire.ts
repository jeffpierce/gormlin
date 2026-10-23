export interface UsageWindowValuationTotal {
  readonly currency?: string;
  readonly attempt_count: number;
  readonly valued_attempts: number;
  readonly unpriced_attempts: number;
  /** Valued attempts whose estimate is partial; also counted in
   * unpriced_attempts. Absent from hosts before this field. */
  readonly partial_attempts?: number;
  readonly unpriced_reasons?: readonly string[];
  readonly valued_subtotal: string;
  readonly amount?: string;
  readonly coverage: 'complete' | 'partial' | 'unavailable';
}

export interface UsageModelValuation {
  readonly vendor_id: string;
  readonly account_id: string;
  readonly route_instance_id: string;
  readonly vendor_model_id: string;
  readonly model_display_name?: string;
  readonly intended_class: string;
  readonly kind: 'estimated_api_cost' | 'api_equivalent';
  readonly service_tier?: string;
  readonly currency?: string;
  readonly attempt_count: number;
  readonly valued_attempts: number;
  readonly unpriced_attempts: number;
  /** See UsageWindowValuationTotal.partial_attempts. */
  readonly partial_attempts?: number;
  readonly unpriced_reasons?: readonly string[];
  readonly valued_subtotal: string;
  readonly amount?: string;
  readonly coverage: 'complete' | 'partial' | 'unavailable';
}

/** Host-valued summary group (ids match UsageGroup.id for that dimension). */
export interface UsageGroupValuation extends UsageWindowValuationTotal {
  readonly dimension: 'provider' | 'agent' | 'session' | 'lane';
  readonly id: string;
  readonly vendor_ids: readonly string[];
  readonly rate_vendor_ids: readonly string[];
  readonly kind: 'estimated_api_cost' | 'api_equivalent';
}

export interface UsageWindowValuation {
  readonly observed_at: string;
  readonly estimated_api_cost?: UsageWindowValuationTotal;
  readonly api_equivalent?: UsageWindowValuationTotal;
  readonly models: readonly UsageModelValuation[];
  /** Absent from hosts older than per-group valuation. */
  readonly groups?: readonly UsageGroupValuation[];
}

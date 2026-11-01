export type EfficiencyState = 'eligible' | 'incomplete' | 'unavailable' | 'incomparable' | 'unconfigured';

export interface EfficiencyBaselineToken { readonly metric: string; readonly value: string; readonly evidence_refs: readonly string[] }
export interface EfficiencyBaselineMoney { readonly kind: string; readonly currency: string; readonly value: string; readonly evidence_refs: readonly string[] }
export interface EfficiencyRubric {
  readonly rubric_id: string; readonly version: number; readonly previous_version?: number; readonly name: string;
  readonly comparable_scope_key: string; readonly complexity_label: string;
  readonly token_baseline?: EfficiencyBaselineToken; readonly money_baseline?: EfficiencyBaselineMoney;
  readonly principal_id: string; readonly actor: string; readonly created_at: string;
}
export interface EfficiencyAcceptance {
  readonly acceptance_id: string; readonly command_id: string; readonly action: 'accept' | 'revoke' | 'rework';
  readonly goal_id: string; readonly goal_revision: number; readonly spec_digest: string;
  readonly completion_receipt_id?: string; readonly comparable_scope_key?: string; readonly complexity_label?: string;
  readonly summary?: string; readonly evidence_refs: readonly string[]; readonly related_acceptance_id?: string;
  readonly supersedes_acceptance_id?: string; readonly principal_id: string; readonly actor: string;
  readonly source_conversation_id?: string; readonly created_at: string;
}
export interface EfficiencyMetric {
  readonly state: EfficiencyState; readonly metric?: string; readonly kind?: string; readonly currency?: string;
  readonly baseline?: string | null; readonly observed?: string | null; readonly ratio?: string | null;
  readonly coverage: string; readonly reason?: string; readonly accounting_snapshot_ids: readonly string[];
}
export interface EfficiencyCompletion {
  readonly goal_id: string; readonly goal_revision: number; readonly spec_digest: string;
  readonly completion_receipt_id: string; readonly accounting_snapshot_ids: readonly string[];
}
export interface EfficiencyAssessment {
  readonly assessment_id: string; readonly command_id: string; readonly acceptance_id: string; readonly rubric_id: string;
  readonly rubric_version: number; readonly goal_id: string; readonly goal_revision: number; readonly spec_digest: string;
  readonly completion_receipt_id: string; readonly comparable_scope_key: string; readonly complexity_label: string;
  readonly evidence_fingerprint: string; readonly eligibility: EfficiencyState; readonly eligibility_reason?: string;
  readonly token: EfficiencyMetric; readonly money: EfficiencyMetric;
  readonly linked_completions: readonly EfficiencyCompletion[]; readonly created_at: string;
}
export interface EfficiencyHistory {
  readonly owner_revision: number; readonly rubrics: readonly EfficiencyRubric[];
  readonly acceptances: readonly EfficiencyAcceptance[]; readonly assessments: readonly EfficiencyAssessment[];
  readonly next_cursor?: string;
}

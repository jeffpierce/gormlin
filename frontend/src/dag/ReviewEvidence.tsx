import type { DAGAttemptSnapshot } from '../bridge/generated/dag.gen';

// What a reviewer's rejection did to an attempt: the level it ran at, the
// escalation that caused it (reviewer, level step, model, reasons), and the
// reviewer's own verdict with what the host did about it.
export function ReviewEvidence({ attempt, className }: { readonly attempt: DAGAttemptSnapshot; readonly className: string }) {
  const { level, escalation, review_verdict: verdict } = attempt;
  if (level === undefined && !escalation && !verdict) return null;
  return <section aria-label="Review evidence">
    {level !== undefined && <p className={className}>Routing level {level}</p>}
    {escalation && <p className={className} role="status">{escalation.actor === 'operator' || escalation.actor === 'agent' ? `Retry ordered by the ` : 'Escalated by reviewer rejection'}: {escalation.to_level < 0 ? 'pinned model' : `level ${escalation.from_level < 0 ? 'unknown' : escalation.from_level} → ${escalation.to_level}`} · model {escalation.model} · account {escalation.account_id} · reviewer attempt {escalation.reviewer_attempt_id} · reasons: {escalation.reasons}</p>}
    {verdict && <p className={className}>Review verdict: {verdict.decision}{verdict.outcome ? ` · host ${verdict.outcome}${verdict.outcome_reason ? ` (${verdict.outcome_reason})` : ''}` : ''} · of attempt {verdict.reviewed_attempt_id} · reasons: {verdict.reasons || 'none given'}</p>}
  </section>;
}

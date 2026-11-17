import type { DAGAttemptSnapshot, DAGOperatorReceipt } from '../bridge/generated/dag.gen';

/** Who may rule on a review hold, in plain words. */
const rulers: Readonly<Record<string, string>> = { operator: 'the operator', parent_agent: 'the agent that started this run' };
const rulingVerbs: Readonly<Record<string, string>> = { accept_anyway: 'Accepted', retry_at: 'Retry ordered', cancel_task: 'Cancelled', retry: 'Started again' };

/** "Accepted by the agent that started this run: <reason>". */
function rulingText(ruling: DAGOperatorReceipt): string {
  return `${rulingVerbs[ruling.action] ?? 'Ruled'} by ${rulers[ruling.actor] ?? ruling.actor}${ruling.ruling_reason ? `: ${ruling.ruling_reason}` : ''}`;
}

// What a reviewer's rejection did to an attempt: the level it ran at, the
// escalation that caused it (reviewer, level step, model, reasons), the
// reviewer's own verdict with what the host did about it, and a ruling on its
// review hold with who ruled and why.
export function ReviewEvidence({ attempt, className }: { readonly attempt: DAGAttemptSnapshot; readonly className: string }) {
  const { level, escalation, review_verdict: verdict, operator_ruling: ruling } = attempt;
  if (level === undefined && !escalation && !verdict && !ruling) return null;
  const orderedBy = escalation?.actor ? rulers[escalation.actor] : undefined;
  return <section aria-label="Review evidence">
    {level !== undefined && <p className={className}>Routing level {level}</p>}
    {escalation && <p className={className} role="status">{orderedBy ? `Retry ordered by ${orderedBy}` : 'Escalated by reviewer rejection'}: {escalation.to_level < 0 ? 'pinned model' : `level ${escalation.from_level < 0 ? 'unknown' : escalation.from_level} → ${escalation.to_level}`} · model {escalation.model} · account {escalation.account_id} · reviewer attempt {escalation.reviewer_attempt_id} · reasons: {escalation.reasons}</p>}
    {verdict && <p className={className}>Review verdict: {verdict.decision}{verdict.outcome ? ` · host ${verdict.outcome}${verdict.outcome_reason ? ` (${verdict.outcome_reason})` : ''}` : ''} · of attempt {verdict.reviewed_attempt_id} · reasons: {verdict.reasons || 'none given'}</p>}
    {ruling && <p className={className} role="status">{rulingText(ruling)}</p>}
  </section>;
}

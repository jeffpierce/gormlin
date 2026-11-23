import type { DAGAttemptSnapshot, DAGOperatorReceipt } from '../bridge/generated/dag.gen';

/** Who may rule on a review hold, in plain words. */
const rulers: Readonly<Record<string, string>> = { operator: 'the operator', parent_agent: 'an agent that started or supervises this run' };
const rulingVerbs: Readonly<Record<string, string>> = { accept_anyway: 'Accepted', retry_at: 'Retry ordered', cancel_task: 'Cancelled', retry: 'Started again' };

/** "Accepted by an agent that started or supervises this run: <reason>". */
function rulingText(ruling: DAGOperatorReceipt): string {
  return `${rulingVerbs[ruling.action] ?? 'Ruled'} by ${rulers[ruling.actor] ?? ruling.actor}${ruling.ruling_reason ? `: ${ruling.ruling_reason}` : ''}`;
}

// What a reviewer's rejection did to an attempt: the escalation that caused it
// (level step, model, account, reasons), the reviewer's own verdict with what
// came of it, and a ruling on its review hold with who ruled and why.
export function ReviewEvidence({ attempt, className }: { readonly attempt: DAGAttemptSnapshot; readonly className: string }) {
  const { escalation, review_verdict: verdict, operator_ruling: ruling } = attempt;
  const orderedBy = escalation?.actor ? rulers[escalation.actor] : undefined;
  // The level alone is routing bookkeeping; the escalation line says the levels when a rejection moved them.
  if (!escalation && !verdict && !ruling) return null;
  return <section aria-label="Review evidence">
    {escalation && <p className={className} role="status">{orderedBy ? `Retry ordered by ${orderedBy}` : 'Escalated by reviewer rejection'}: {escalation.to_level < 0 ? 'pinned model' : escalation.from_level < 0 ? `level ${escalation.to_level}` : `level ${escalation.from_level} → ${escalation.to_level}`} · model {escalation.model} · account {escalation.account_id}{escalation.reasons ? ` · ${escalation.reasons}` : ''}</p>}
    {verdict && <p className={className}>Review verdict: {verdict.decision}{verdict.outcome ? ` · ${verdict.outcome}${verdict.outcome_reason ? ` (${verdict.outcome_reason})` : ''}` : ''}{verdict.reasons ? ` · ${verdict.reasons}` : ''}</p>}
    {ruling && <p className={className} role="status">{rulingText(ruling)}</p>}
  </section>;
}

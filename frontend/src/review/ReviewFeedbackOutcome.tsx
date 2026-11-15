import type { ReviewFeedbackReceipt, ReviewProposal } from '../bridge/generated/review.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

export function ReviewFeedbackOutcome({ feedback, replacement, onSelect }: {
  readonly feedback?: ReviewFeedbackReceipt;
  readonly replacement?: ReviewProposal;
  readonly onSelect: (id: string) => void;
}) {
  const observed = feedback?.execution_state;
  const complete = observed === 'completed' || observed === 'recovered_completed';
  const interrupted = observed === 'interrupted';
  const state = replacement || complete ? 'completed' : observed === 'failed' || interrupted ? 'failed'
    : observed === 'cancelled' ? 'cancelled' : observed === 'held' ? 'holding'
      : observed === 'started' || observed === 'accepted' ? 'running'
        : feedback ? (feedback.provider_operation_id ? 'running' : 'pending') : 'no-data';
  const label = replacement ? 'A revised change is available.' : feedback?.execution_stage === 'admission' ? `Feedback was not admitted to the provider: ${observed || 'no execution state reported'}.` : complete ? 'Feedback turn completed; no revised proposal has been observed yet.'
    : observed === 'failed' ? 'Feedback turn failed.' : observed === 'cancelled' ? 'Feedback turn was cancelled.'
        : interrupted ? 'Feedback was interrupted and will not be replayed automatically. Inspect the proposing conversation before requesting changes again.'
          : observed === 'held' ? 'Feedback turn is held.' : feedback?.provider_operation_id ? `Feedback turn: ${observed || 'outcome not yet observed'}`
        : feedback ? 'Feedback queued for the proposing conversation.' : 'Changes requested; delivery details are not in this observation.';
  return <div className="reviewPane__outcome" role="status">
    <StatusIndicator state={stateFor(state)} /><span>{label}</span>
    {feedback?.execution_detail && <span>{feedback.execution_detail}</span>}
    {replacement && <button type="button" onClick={() => onSelect(replacement.proposal_id)}>Review revised change</button>}
    {feedback && <details className="reviewPane__feedbackDetails"><summary>Feedback delivery details</summary>
      <dl><dt>Receipt</dt><dd><code>{feedback.receipt_id}</code></dd>
        <dt>Work origin</dt><dd><code>{feedback.work_origin_id}</code></dd>
        <dt>Queue / enrollment</dt><dd>{feedback.wake_sequence} / {feedback.enrollment_sequence}</dd>
        {feedback.execution_code && <><dt>Reason code</dt><dd><code>{feedback.execution_code}</code></dd></>}
        {feedback.decision_id && <><dt>Admission decision</dt><dd><code>{feedback.decision_id}</code></dd></>}
        {feedback.outcome_receipt_id && <><dt>Outcome receipt</dt><dd><code>{feedback.outcome_receipt_id}</code></dd></>}
        <dt>Provider operation</dt><dd>{feedback.provider_operation_id ? <code>{feedback.provider_operation_id}</code> : 'Not observed yet'}</dd></dl>
    </details>}
  </div>;
}

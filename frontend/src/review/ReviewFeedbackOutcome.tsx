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
  const label = replacement ? 'A revised change is available.' : feedback?.execution_stage === 'admission' ? 'Your feedback did not reach the agent.' : complete ? 'The agent finished; no revised change yet.'
    : observed === 'failed' ? 'The agent could not act on your feedback.' : observed === 'cancelled' ? 'The feedback turn was cancelled.'
        : interrupted ? 'The agent was interrupted before finishing. Open its conversation before requesting changes again.'
          : observed === 'held' ? 'The feedback turn is held.' : observed === 'started' || observed === 'accepted' ? 'The agent is working on your feedback.'
        : feedback ? 'Feedback sent to the agent.' : 'Changes requested.';
  return <div className="reviewPane__outcome" role="status">
    <StatusIndicator state={stateFor(state)} /><span>{label}</span>
    {feedback?.execution_detail && <span>{feedback.execution_detail}</span>}
    {replacement && <button type="button" onClick={() => onSelect(replacement.proposal_id)}>Review revised change</button>}
  </div>;
}

import { CodedMessage } from '../shell/CodedMessage';
import { useId, useRef, useState, type FormEvent } from 'react';
import type { BridgeFailure } from '../bridge/client';
import { isRunSetReview } from '../bridge/reviewProposal';
import type { ReviewActionReceipt, ReviewProposal } from '../bridge/generated/review.gen';
import { Modal } from '../primitives/modal';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import './feedback.css';
import type { ReviewCommandJournal } from './useReviewCommandJournal';

export interface ReviewFeedbackButtonProps {
  readonly proposal: ReviewProposal;
  readonly runId: string;
  readonly journal: ReviewCommandJournal;
  readonly stale: boolean;
  readonly onRefresh: () => void;
}

const limit = 64 * 1024;
const bytes = (value: string): number => new TextEncoder().encode(value).byteLength;
const messageOf = (cause: unknown): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause) return String(cause.message);
  return 'No response to Request changes was received. Retry preserves this command identity.';
};
const isReviewValidationRefusal = (cause: unknown): cause is BridgeFailure =>
  typeof cause === 'object' && cause !== null && 'code' in cause && (cause as BridgeFailure).code === 'ERR-REVIEW-INVALID';
const feedbackState = (receipt: ReviewActionReceipt) => {
  const observed = receipt.feedback?.execution_state;
  if (observed === 'completed' || observed === 'recovered_completed') return 'completed' as const;
  if (observed === 'interrupted' || receipt.state === 'interrupted') return 'failed' as const;
  if (observed === 'failed' || receipt.state === 'failed') return 'failed' as const;
  if (observed === 'cancelled') return 'cancelled' as const;
  if (observed === 'held') return 'holding' as const;
  if (observed === 'started' || observed === 'accepted') return 'running' as const;
  if ((receipt.state === 'queued' && !receipt.feedback?.provider_operation_id) || (receipt.feedback && !receipt.feedback.provider_operation_id)) return 'pending' as const;
  return 'running' as const;
};
const feedbackLabel = (receipt: ReviewActionReceipt): string => {
  const observed = receipt.feedback?.execution_state;
  if (receipt.feedback?.execution_stage === 'admission') return `Feedback was not admitted to the provider: ${observed || 'no execution state reported'}.`;
  if (observed === 'completed' || observed === 'recovered_completed') return 'Feedback turn completed; no revised proposal has been observed yet.';
  if (observed === 'interrupted' || receipt.state === 'interrupted') return 'Feedback was interrupted and will not be replayed automatically. Inspect the proposing conversation before requesting changes again.';
  if (receipt.state === 'queued' && !observed && !receipt.feedback?.provider_operation_id) return 'Feedback queued';
  return observed ? `Feedback turn: ${observed}` : `Feedback outcome observed: ${receipt.state || 'no state reported'}`;
};

export function ReviewFeedbackButton({ proposal, runId, journal, stale, onRefresh }: ReviewFeedbackButtonProps) {
  const buttonRef = useRef<HTMLButtonElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const flight = useRef(false);
  const [error, setError] = useState('');
  const [submittedReceipt, setSubmittedReceipt] = useState<ReviewActionReceipt | null>(null);
  const entries = journal.find(proposal.proposal_id, 'request_changes');
  const withReceipt = entries.filter((entry) => entry.receipt !== undefined);
  const relevantEntry = submittedReceipt ? entries.find((entry) => entry.command.command_id === submittedReceipt.command_id) : withReceipt[withReceipt.length - 1];
  const receipt = submittedReceipt ?? relevantEntry?.receipt ?? null;
  const fieldId = `review-feedback-${useId()}`;
  const errorId = `${fieldId}-error`;
  const invalidState = stale || proposal.state !== 'proposed';
  const validation = draft.trim() === '' ? 'Feedback is required.' : bytes(draft) > limit ? 'Feedback must be no more than 64 KiB in UTF-8.' : '';

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (flight.current) return;
    if (invalidState) return;
    if (validation !== '') { setError(validation); return; }
    flight.current = true; setBusy(true); setError('');
    try {
      setSubmittedReceipt(await journal.submit({ action: 'request_changes', proposal, feedback: draft }, runId));
      onRefresh();
    } catch (cause) {
      if (isReviewValidationRefusal(cause)) {
        setError(`${messageOf(cause)} Correct the feedback and try again.`);
      } else {
        setError(messageOf(cause));
      }
    } finally { flight.current = false; setBusy(false); }
  };

  const submitDisabled = busy || invalidState || validation !== '';
  return <>
    <button ref={buttonRef} type="button" aria-disabled={invalidState || undefined} aria-label={invalidState ? `Request changes unavailable ${stale ? 'while the retained change is stale' : 'for this proposal state'}` : undefined} onClick={() => { if (!invalidState) setOpen(true); }}>Request changes</button>
    <Modal open={open} onClose={() => setOpen(false)} title="Request changes" returnFocusRef={buttonRef} initialFocusRef={textareaRef} className="reviewFeedback__modal">
      <form className="reviewFeedback" onSubmit={(event) => void submit(event)}>
        <p className="reviewFeedback__context"><strong>{proposal.intent || 'This review proposal'}</strong> needs your requested changes before it can move forward.</p>
        <label className="reviewFeedback__label" htmlFor={fieldId}>Feedback<textarea ref={textareaRef} id={fieldId} value={draft} disabled={busy} onChange={(event) => { setDraft(event.target.value); setError(''); }} aria-describedby={error ? errorId : undefined} /></label>
        {error && <p id={errorId} className="reviewFeedback__error" role="alert"><CodedMessage text={error} /></p>}
        {submittedReceipt && <div className="reviewFeedback__receipt" role="status"><div className="reviewFeedback__receiptState"><StatusIndicator state={stateFor(feedbackState(submittedReceipt))} /><strong>{feedbackLabel(submittedReceipt)}</strong></div>{(submittedReceipt.feedback?.execution_detail || submittedReceipt.error) && <span>{submittedReceipt.feedback?.execution_detail || submittedReceipt.error}</span>}</div>}
        <details className="reviewFeedback__details"><summary>Proposal and delivery details</summary><dl className="reviewFeedback__identity"><div><dt>Proposal</dt><dd><code>{proposal.proposal_id}</code></dd></div><div><dt>Revision</dt><dd>{proposal.revision}</dd></div><div><dt>Digest</dt><dd><code>{proposal.digest || 'not observed'}</code></dd></div>{isRunSetReview(proposal) ? <div><dt>Source set</dt><dd><code>{proposal.origin.run_review_set.source_set.source_set_id}</code></dd></div> : <div><dt>Task</dt><dd><code>{proposal.task_id || 'not observed'}</code></dd></div>}{relevantEntry && <div><dt>Command</dt><dd><code>{relevantEntry.command.command_id}</code></dd></div>}{receipt?.feedback && <><div><dt>Receipt</dt><dd><code>{receipt.feedback.receipt_id}</code></dd></div><div><dt>Work origin</dt><dd><code>{receipt.feedback.work_origin_id}</code></dd></div><div><dt>Operation</dt><dd><code>{receipt.feedback.operation_id}</code></dd></div><div><dt>Wake / enrollment</dt><dd>{receipt.feedback.wake_sequence} / {receipt.feedback.enrollment_sequence}</dd></div>{receipt.feedback.provider_operation_id && <div><dt>Provider operation</dt><dd><code>{receipt.feedback.provider_operation_id}</code></dd></div>}</>}</dl></details>
        <div className="reviewFeedback__actions"><button type="button" onClick={() => setOpen(false)}>{busy ? 'Close' : 'Cancel'}</button><button type="submit" className="reviewFeedback__send" disabled={submitDisabled}>{busy ? 'Sending feedback…' : 'Send feedback'}</button></div>
      </form>
    </Modal>
  </>;
}

export default ReviewFeedbackButton;

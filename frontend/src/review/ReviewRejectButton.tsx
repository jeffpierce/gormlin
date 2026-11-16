import { CodedMessage } from '../shell/CodedMessage';
import { useId, useRef, useState, type FormEvent } from 'react';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import { Modal } from '../primitives/modal';
import { byteLength, MAX_REASON_BYTES } from './reviewJournalCodec';
import './feedback.css';
import type { ReviewCommandJournal } from './useReviewCommandJournal';

export interface ReviewRejectButtonProps {
  readonly proposal: ReviewProposal;
  readonly runId: string;
  readonly journal: ReviewCommandJournal;
  readonly stale: boolean;
  readonly onRefresh: () => void;
}

/** Ends a proposed change for good, with an optional reason. Operator-only: the worker's review tool cannot send this. */
export function ReviewRejectButton({ proposal, runId, journal, stale, onRefresh }: ReviewRejectButtonProps) {
  const buttonRef = useRef<HTMLButtonElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const flight = useRef(false);
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const fieldId = `review-reject-${useId()}`;
  const unavailable = stale || proposal.state !== 'proposed';
  const tooLong = byteLength(reason) > MAX_REASON_BYTES;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (flight.current || unavailable) return;
    if (tooLong) { setError('The reason must be no more than 4 KiB in UTF-8.'); return; }
    flight.current = true; setBusy(true); setError('');
    try {
      const trimmed = reason.trim();
      await journal.submit({ action: 'reject', proposal, ...(trimmed === '' ? {} : { reason: trimmed }) }, runId);
      setOpen(false); setReason(''); onRefresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'No response to Reject change was received. Retry preserves this command identity.');
    } finally { flight.current = false; setBusy(false); }
  };

  return <>
    <button ref={buttonRef} type="button" aria-disabled={unavailable || undefined} aria-label={unavailable ? `Reject change unavailable ${stale ? 'while the retained change is stale' : 'for this proposal state'}` : undefined} onClick={() => { if (!unavailable) setOpen(true); }}>Reject change</button>
    <Modal open={open} onClose={() => setOpen(false)} title="Reject change" returnFocusRef={buttonRef} initialFocusRef={textareaRef} className="reviewFeedback__modal">
      <form className="reviewFeedback" onSubmit={(event) => void submit(event)}>
        <p className="reviewFeedback__context"><strong>{proposal.intent || 'This review proposal'}</strong> will end as rejected. Nothing is committed.</p>
        <label className="reviewFeedback__label" htmlFor={fieldId}>Reason (optional)<textarea ref={textareaRef} id={fieldId} value={reason} disabled={busy} onChange={(event) => { setReason(event.target.value); setError(''); }} /></label>
        {error && <p className="reviewFeedback__error" role="alert"><CodedMessage text={error} /></p>}
        <div className="reviewFeedback__actions"><button type="button" onClick={() => setOpen(false)}>Cancel</button><button type="submit" className="reviewFeedback__send" disabled={busy || unavailable || tooLong}>{busy ? 'Rejecting…' : 'Reject change'}</button></div>
      </form>
    </Modal>
  </>;
}

export default ReviewRejectButton;

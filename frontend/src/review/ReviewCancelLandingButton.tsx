import { CodedMessage } from '../shell/CodedMessage';
import { useRef, useState } from 'react';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewCommandJournal } from './useReviewCommandJournal';

/**
 * Stops an approved change's landing while the host can still leave the repository as it was. The host decides:
 * it refuses once the change is being applied, and the change's own state shows the outcome.
 */
export function ReviewCancelLandingButton({ proposal, runId, journal, onRefresh }: { readonly proposal: ReviewProposal; readonly runId: string; readonly journal: ReviewCommandJournal; readonly onRefresh: () => void }) {
  const [busy, setBusy] = useState(false);
  const [requested, setRequested] = useState(false);
  const [error, setError] = useState('');
  const flight = useRef(false);
  const cancel = async () => {
    if (busy || flight.current) return;
    flight.current = true; setBusy(true); setError('');
    try {
      const receipt = await journal.submit({ action: 'cancel_landing', proposal }, runId);
      setRequested(receipt.state === 'cancel_requested');
      if (receipt.error) setError(receipt.error);
      onRefresh();
    }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'No reply was received to the cancel request.'); }
    finally { flight.current = false; setBusy(false); }
  };
  return <>
    <button type="button" disabled={busy || requested} onClick={() => void cancel()}>{busy ? 'Cancelling…' : requested ? 'Cancel requested' : 'Cancel landing'}</button>
    {error && <span role="alert" className="reviewPane__error"><CodedMessage text={error} /></span>}
  </>;
}

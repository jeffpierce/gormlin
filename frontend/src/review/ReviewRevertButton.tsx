import { CodedMessage } from '../shell/CodedMessage';
import { useRef, useState } from 'react';
import { isRunSetReview } from '../bridge/reviewProposal';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import type { ReviewCommandJournal } from './useReviewCommandJournal';
import { busyControlProps } from '../primitives/keyboard/busyActivation';

export function ReviewRevertButton({ proposal, runId, journal, onRefresh }: { readonly proposal: ReviewProposal; readonly runId: string; readonly journal: ReviewCommandJournal; readonly onRefresh: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const flight = useRef(false);
  const disabled = busy;
  const revert = async () => {
    if (disabled || flight.current) return;
    flight.current = true; setBusy(true); setError('');
    try { await journal.submit({ action: 'revert', proposal }, runId); onRefresh(); }
    catch (cause) { setError(cause instanceof Error ? cause.message : 'No revert response was received. Retry preserves this command identity.'); }
    finally { flight.current = false; setBusy(false); }
  };
  return <>
    <button type="button" {...busyControlProps(busy)} onClick={() => void revert()} title={isRunSetReview(proposal) ? 'Create inverse commits for the exact landed repositories; preserve unrelated work' : 'Create an inverse commit for this exact landed change; preserve unrelated work'}>{busy ? 'Queuing revert…' : 'Revert this change'}</button>
    {error && <span role="alert" className="reviewPane__error"><CodedMessage text={error} /></span>}
  </>;
}

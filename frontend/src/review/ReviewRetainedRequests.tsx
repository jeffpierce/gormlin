import { CodedMessage } from '../shell/CodedMessage';
import { useState } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import { isUnresolved, type ReviewCommandJournal, type ReviewJournalAction, type ReviewJournalEntry } from './useReviewCommandJournal';
import { useReviewControlFlight } from './useReviewControlFlight';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import './review.css';

const ACTION_LABEL: Record<ReviewJournalAction, string> = {
  approve: 'Approve change', request_changes: 'Request changes', reject: 'Reject change', open_editor: 'Open in editor', revert: 'Revert this change',
  reconcile: 'Recover interrupted landing', repair_index: 'Synchronize approved index entries', reconcile_revert: 'Recover interrupted revert', repair_revert: 'Complete retained inverse',
  cancel_landing: 'Cancel landing',
};

/** Shape+colour only. The word shown beside it is the specific, observed label below. */
function receiptState(entry: ReviewJournalEntry): PresentationState {
  const state = entry.receipt?.state;
  if (state === undefined) return stateFor('pending');
  if (state === 'interrupted') return stateFor('interrupted');
  if (state === 'partial') return stateFor('holding');
  if (state === 'failed') return stateFor('failed');
  if (state === 'completed' || state === 'rejected' || state === 'launched' || state === 'reconciled') return stateFor('completed');
  if (state === 'queued' || state === 'ref_pending' || state === 'cancel_requested') return stateFor('pending');
  if (state === 'cancelled') return stateFor('cancelled');
  return stateFor('running'); // running, launching, reconciling, repairing_index, repairing_revert
}
function receiptLabel(entry: ReviewJournalEntry): string {
  const receipt = entry.receipt;
  if (!receipt) return 'Saved request — outcome not observed';
  if (receipt.state === 'partial') return ['revert', 'reconcile_revert', 'repair_revert'].includes(receipt.action) ? 'Change partially reverted' : 'Change partially landed';
  if (receipt.state === 'interrupted') return 'Host reported an interrupted outcome';
  if (receipt.state === 'queued') return 'Queued by the host';
  if (receipt.state === 'cancel_requested') return 'Cancel requested';
  if (receipt.state === 'cancelled') return 'Landing cancelled';
  if (receipt.state === 'reconciling') return 'Recovery in progress';
  if (receipt.state === 'reconciled') return 'Recovery complete';
  return `Host reported: ${receipt.state}`;
}

export interface ReviewRetainedRequestsProps {
  readonly journal: ReviewCommandJournal;
  /** The shown run's changes, so an entry for one of them is headed by the change's title. */
  readonly proposals?: readonly ReviewProposal[];
  readonly onSelectRetained?: (runId: string, proposalId: string) => void;
  readonly onRefresh: () => void;
}

/**
 * Every retained review command for the current principal, reachable regardless of the
 * currently observed run/proposal/revision. No effect here
 * ever sends a command on its own: retry and clear are both explicit, per-entry operator acts.
 */
export function ReviewRetainedRequests({ journal, proposals, onSelectRetained, onRefresh }: ReviewRetainedRequestsProps) {
  const [retryErrors, setRetryErrors] = useState<Record<string, string>>({});
  const [clearErrors, setClearErrors] = useState<Record<string, string>>({});
  const flights = useReviewControlFlight();
  const clearingAll = flights.busy('clear-resolved');
  const [clearAllError, setClearAllError] = useState('');

  const retry = async (entry: ReviewJournalEntry) => {
    const key = `retry:${entry.command.command_id}`;
    if (!flights.begin(key)) return;
    setRetryErrors((previous) => ({ ...previous, [entry.command.command_id]: '' }));
    try { await journal.retry(entry); onRefresh(); }
    catch (cause) { setRetryErrors((previous) => ({ ...previous, [entry.command.command_id]: cause instanceof Error ? cause.message : 'No retry response was received. The saved request remains available.' })); }
    finally { flights.end(key); }
  };
  const clear = async (entry: ReviewJournalEntry) => {
    const key = `clear:${entry.command.command_id}`;
    if (!flights.begin(key)) return;
    setClearErrors((previous) => ({ ...previous, [entry.command.command_id]: '' }));
    try { await journal.clear(entry); }
    catch (cause) { setClearErrors((previous) => ({ ...previous, [entry.command.command_id]: cause instanceof Error ? cause.message : 'The local retry record could not be cleared.' })); }
    finally { flights.end(key); }
  };
  const clearAllResolved = async () => {
    if (!flights.begin('clear-resolved')) return;
    setClearAllError('');
    try {
      for (const entry of journal.entries) {
        if (isUnresolved(entry)) continue;
        try { await journal.clear(entry); } catch (cause) { setClearAllError(cause instanceof Error ? cause.message : 'A verified receipt could not be cleared.'); break; }
      }
    } finally { flights.end('clear-resolved'); }
  };

  // No saved request, no section: an empty journal shows nothing.
  if (journal.entries.length === 0) return null;
  const hasResolved = journal.entries.some((entry) => !isUnresolved(entry));
  return <section className="reviewRetained" aria-label="Saved review requests">
    <h3 className="reviewRetained__heading">Saved review requests</h3>
    <ul className="reviewRetained__list">
      {journal.entries.map((entry) => {
        const unresolved = isUnresolved(entry);
        const receipt = entry.receipt;
        const digest = entry.digest ? `${entry.digest.slice(0, 12)}${entry.digest.length > 12 ? '…' : ''}` : 'not observed';
        const title = proposals?.find((item) => item.proposal_id === entry.proposal_id)?.intent;
        return <li key={entry.command.command_id} className="reviewRetained__item">
          {title && <strong className="reviewRetained__title">{title}</strong>}
          <div className="reviewRetained__state"><span aria-hidden={receipt?.state === 'partial' || undefined}><StatusIndicator state={receiptState(entry)} showWord={false} /></span><span>{receiptLabel(entry)}</span></div>
          <dl className="reviewRetained__identity">
            <div><dt>Action</dt><dd>{ACTION_LABEL[entry.action]}</dd></div>
            <div><dt>Proposal</dt><dd><code>{entry.proposal_id}</code></dd></div>
            <div><dt>Run</dt><dd><code>{entry.run_id}</code></dd></div>
            <div><dt>Revision</dt><dd>{entry.revision}</dd></div>
            <div><dt>Digest</dt><dd><code title={entry.digest}>{digest}</code></dd></div>
            <div><dt>Command</dt><dd><code>{entry.command.command_id}</code></dd></div>
            {entry.command.feedback !== undefined && <div><dt>Feedback</dt><dd className="reviewRetained__text">{entry.command.feedback}</dd></div>}
            {entry.command.reason !== undefined && <div><dt>Reason</dt><dd className="reviewRetained__text">{entry.command.reason}</dd></div>}
            {entry.command.path !== undefined && <div><dt>Path</dt><dd className="reviewRetained__text">{entry.command.path}</dd></div>}
            {receipt && <div><dt>Task</dt><dd><code>{receipt.task_id}</code></dd></div>}
            {receipt && <div><dt>Receipt state</dt><dd>{receipt.state}</dd></div>}
            {receipt?.commit && <div><dt>Commit</dt><dd><code>{receipt.commit}</code></dd></div>}
            {receipt?.error && <div><dt>Error</dt><dd>{receipt.error}</dd></div>}
          </dl>
          <div className="reviewRetained__actions">
            <button type="button" onClick={() => onSelectRetained?.(entry.run_id, entry.proposal_id)} disabled={!onSelectRetained}>Open original review</button>
            {unresolved && <button type="button" disabled={flights.busy(`retry:${entry.command.command_id}`)} onClick={() => void retry(entry)}>Retry exact request</button>}
            <button type="button" disabled={flights.busy(`clear:${entry.command.command_id}`)} onClick={() => void clear(entry)}>Clear local record</button>
          </div>
          <p className="reviewRetained__muted">{unresolved ? 'Retry sends this exact saved request unchanged, as the same command. ' : ''}Clearing only removes this local retry record; it does not cancel or settle host work, and another submission would be a distinct command.</p>
          {retryErrors[entry.command.command_id] && <p role="alert" className="reviewRetained__error">{retryErrors[entry.command.command_id]}</p>}
          {clearErrors[entry.command.command_id] && <p role="alert" className="reviewRetained__error">{clearErrors[entry.command.command_id]}</p>}
        </li>;
      })}
    </ul>
    {hasResolved && <button type="button" className="reviewRetained__clearAll" disabled={clearingAll} onClick={() => void clearAllResolved()}>{clearingAll ? 'Clearing verified receipts…' : 'Clear all verified receipts'}</button>}
    {clearAllError && <p role="alert" className="reviewRetained__error"><CodedMessage text={clearAllError} /></p>}
  </section>;
}

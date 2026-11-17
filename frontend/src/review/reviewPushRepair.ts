import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { ReviewCommandJournal } from './useReviewCommandJournal';

const reportedFailures = new Set<string>();
const messageOf = (cause: unknown): string => cause instanceof Error ? cause.message
  : typeof cause === 'object' && cause !== null && 'message' in cause ? String((cause as { message: unknown }).message) : 'no reply';

/** One host-log line for each repair the review pane made by itself on a push, in place of a Refresh button. */
export function noteReviewRepair(runId: string, cause: string, proposalId: string): void {
  reportActiveUIEvent({ level: 'info', event: 'review.pane_repaired', surface: 'board', cause, fields: { run_id: runId, proposal_id: proposalId } });
}

/**
 * Sends again, as the same command, each saved review request of this run whose reply never came. The host owns
 * replay by command identity, so a request it already admitted answers with its receipt and does nothing twice.
 * An editor launch is never sent again on its own: it would open a window the person did not just ask for.
 * A failure is reported once per request and cause; the next push tries again.
 */
export function resendUnresolved(journal: Pick<ReviewCommandJournal, 'entries' | 'retry'>, runId: string, inFlight: Set<string>): void {
  for (const entry of journal.entries) {
    const id = entry.command.command_id;
    if (entry.run_id !== runId || entry.action === 'open_editor' || entry.receipt !== undefined || inFlight.has(id)) continue;
    inFlight.add(id);
    const fields = { run_id: runId, proposal_id: entry.proposal_id, action: entry.action, command_id: id };
    reportActiveUIEvent({ level: 'info', event: 'review.request_resent', surface: 'board', fields });
    void journal.retry(entry).then(() => undefined, (cause: unknown) => {
      const text = messageOf(cause), key = `${id}\n${text}`;
      if (reportedFailures.has(key)) return;
      reportedFailures.add(key);
      reportActiveUIEvent({ level: 'warn', event: 'review.request_resend_failed', surface: 'board', cause: text, fields });
    }).finally(() => { inFlight.delete(id); });
  }
}

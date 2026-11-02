import type { ReviewActionReceipt, ReviewCommand } from '../bridge/generated/review.gen';
import type { ReviewClient } from '../bridge/reviewClient';
import { REVIEW_JOURNAL_SCHEMA, validCommand, type ReviewJournalEntry } from './reviewJournalCodec';

/** Per-page exact records survive unavailable optional persistence. */
export function createReviewPageHistory() {
  const records = new Map<string, ReviewJournalEntry>();
  return {
    remember: (entry: ReviewJournalEntry) => { records.set(entry.command.command_id, entry); },
    entries: (): readonly ReviewJournalEntry[] => [...records.values()],
    forget: (entry: ReviewJournalEntry) => { records.delete(entry.command.command_id); },
  };
}

/** Host command identity owns replay; optional local history never admits an action. */
export async function transmitReviewCommand(client: Pick<ReviewClient, 'reviewCommand'>, command: ReviewCommand, runId: string,
  history: {
    readonly remember: (entry: ReviewJournalEntry) => void;
    readonly failed: (cause: unknown) => void;
    readonly note: (stage: string, outcome: string) => void;
  }): Promise<ReviewActionReceipt> {
  if (!validCommand(command) || runId === '') throw new Error('This review request is not valid. Nothing was sent.');
  const exact = Object.freeze({ ...command });
  const entry: ReviewJournalEntry = { schema_version: REVIEW_JOURNAL_SCHEMA, run_id: runId,
    proposal_id: exact.proposal_id, revision: exact.revision, digest: exact.digest, action: exact.action, command: exact };
  const remember = (value: ReviewJournalEntry) => { try { history.remember(value); } catch (cause) { try { history.failed(cause); } catch { /* Optional history cannot admit a command. */ } } };
  const note = (stage: string, outcome: string) => { try { history.note(stage, outcome); } catch { /* Diagnostics cannot admit a command. */ } };
  remember(entry);
  note('transmitted', 'transmitted');
  let receipt: ReviewActionReceipt;
  try { receipt = await client.reviewCommand(exact); }
  catch (cause) { note('outcome', 'reply_unavailable'); throw cause; }
  remember({ ...entry, receipt });
  note('outcome', 'receipt');
  return receipt;
}

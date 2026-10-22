import type { ReviewActionReceipt, ReviewClient, ReviewCommand } from '../bridge/reviewWire';
import { REVIEW_JOURNAL_SCHEMA, sameCommand, validCommand, validReceipt, type ReviewJournalEntry } from './reviewJournalCodec';

/** Per-page exact records survive unavailable optional persistence. */
export function createReviewPageHistory() {
  const principals = new Map<string, Map<string, ReviewJournalEntry>>();
  return {
    remember: (entry: ReviewJournalEntry) => {
      const records = principals.get(entry.principal_id) ?? new Map<string, ReviewJournalEntry>(), previous = records.get(entry.command.command_id);
      if (previous && (!sameCommand(previous.command, entry.command) || previous.run_id !== entry.run_id)) throw new Error('An exact local history command was not replaced by changed content.');
      records.set(entry.command.command_id, entry); principals.set(entry.principal_id, records);
    },
    entries: (principal: string): readonly ReviewJournalEntry[] => [...(principals.get(principal)?.values() ?? [])],
    forget: (entry: ReviewJournalEntry) => { const records = principals.get(entry.principal_id), current = records?.get(entry.command.command_id); if (current && sameCommand(current.command, entry.command)) records?.delete(entry.command.command_id); },
  };
}

/** Host command identity owns replay; optional local history never admits an action. */
export async function transmitReviewCommand(client: Pick<ReviewClient, 'reviewCommand'>, command: ReviewCommand, runId: string,
  scope: { readonly principal: string; readonly endpointKey: string }, history: {
    readonly remember: (entry: ReviewJournalEntry) => void;
    readonly failed: (cause: unknown) => void;
    readonly note: (stage: string, outcome: string) => void;
  }): Promise<ReviewActionReceipt> {
  if (!scope.principal || !scope.endpointKey) throw new Error('The authenticated principal or endpoint is unavailable. Nothing was sent.');
  if (!validCommand(command) || runId === '') throw new Error('This review request is not valid. Nothing was sent.');
  const exact = Object.freeze({ ...command });
  const entry: ReviewJournalEntry = { schema_version: REVIEW_JOURNAL_SCHEMA, principal_id: scope.principal, run_id: runId,
    proposal_id: exact.proposal_id, revision: exact.revision, digest: exact.digest, action: exact.action, command: exact };
  const remember = (value: ReviewJournalEntry) => { try { history.remember(value); } catch (cause) { try { history.failed(cause); } catch { /* Optional history cannot admit a command. */ } } };
  const note = (stage: string, outcome: string) => { try { history.note(stage, outcome); } catch { /* Diagnostics cannot admit a command. */ } };
  remember(entry);
  note('transmitted', 'transmitted');
  let receipt: ReviewActionReceipt;
  try { receipt = await client.reviewCommand(exact); }
  catch (cause) { note('outcome', 'reply_unavailable'); throw cause; }
  if (!validReceipt(receipt, exact)) {
    note('outcome', 'receipt_unverified');
    throw new Error('The review receipt could not be verified. Retry this exact request from retained history.');
  }
  remember({ ...entry, receipt });
  note('outcome', 'verified_receipt');
  return receipt;
}

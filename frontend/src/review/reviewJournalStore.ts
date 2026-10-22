/**
 * Per-command storage for retained review intents. One storage key per
 * command means a late receipt write can never drop another command's record
 * in optional local history. Every mutation works from a fresh read of
 * storage, never from a captured React snapshot, and nothing here evicts,
 * resets or replaces an existing record on its own.
 */
import {
  MAX_JOURNAL_BYTES, MAX_JOURNAL_ENTRIES, byteLength, decodeEntry, encodeEntry, sameCommand, validReceipt,
  type ReviewJournalEntry,
} from './reviewJournalCodec';
import type { ReviewActionReceipt } from '../bridge/reviewWire';

const PREFIX = 'gormlin.review.command-retention.v1';
export class ReviewJournalStorageError extends Error {}

const principalPrefix = (principal: string) => `${PREFIX}:${encodeURIComponent(principal)}:`;
export const reviewJournalKey = (principal: string, commandId: string) => `${principalPrefix(principal)}${encodeURIComponent(commandId)}`;
export const isReviewJournalKey = (key: string | null, principal: string) => key === null || key.startsWith(principalPrefix(principal));

function storage(): Storage {
  try { return window.localStorage; } catch { throw new ReviewJournalStorageError('Profile storage for local review history is unavailable.'); }
}

export interface ReviewJournalSnapshot { readonly entries: readonly ReviewJournalEntry[]; readonly bytes: number; readonly issues: readonly string[] }

/** Preserve every readable record; malformed or oversized history stays untouched. */
export function loadReviewJournal(principal: string): ReviewJournalSnapshot {
  const store = storage(); const prefix = principalPrefix(principal);
  const entries: ReviewJournalEntry[] = []; let bytes = 0;
  const issues = new Set<string>();
  let count: number;
  try { count = store.length; } catch { throw new ReviewJournalStorageError('Local review history could not be read.'); }
  for (let index = 0; index < count; index += 1) {
    let key: string | null; let raw: string | null;
    try { key = store.key(index); raw = key !== null && key.startsWith(prefix) ? store.getItem(key) : null; }
    catch { issues.add('Some local review history records could not be read.'); continue; }
    if (key === null || !key.startsWith(prefix)) continue;
    const entry = raw === null ? null : decodeEntry(raw, principal);
    if (entry === null || reviewJournalKey(principal, entry.command.command_id) !== key) {
      issues.add('A local review history record is malformed and was left untouched.'); continue;
    }
    bytes += byteLength(raw as string);
    if (entries.length >= MAX_JOURNAL_ENTRIES || bytes > MAX_JOURNAL_BYTES) { issues.add('Some local review history exceeds its display bound and was left untouched.'); continue; }
    entries.push(entry);
  }
  entries.sort((left, right) => left.command.command_id.localeCompare(right.command.command_id));
  return { entries, bytes, issues: [...issues] };
}

/**
 * Best-effort persistence of exact optional history, independent of transmission.
 * Returns the stored entry. An existing record for the same command must be
 * byte-identical in its command; it is returned unchanged, never rewritten.
 */
export function saveReviewRequest(entry: ReviewJournalEntry): ReviewJournalEntry {
  const store = storage(); const principal = entry.principal_id;
  const { entries, bytes, issues } = loadReviewJournal(principal);
  if (issues.length) throw new ReviewJournalStorageError(issues.join(' '));
  const existing = entries.find((item) => item.command.command_id === entry.command.command_id);
  if (existing) {
    if (!sameCommand(existing.command, entry.command) || existing.run_id !== entry.run_id) throw new ReviewJournalStorageError('The local history record differs from this request and was not replaced.');
    return existing;
  }
  const encoded = encodeEntry(entry);
  if (decodeEntry(encoded, principal) === null) throw new ReviewJournalStorageError('This request could not be encoded as local review history.');
  if (entries.length + 1 > MAX_JOURNAL_ENTRIES || bytes + byteLength(encoded) > MAX_JOURNAL_BYTES) {
    throw new ReviewJournalStorageError('Local review history storage is full.');
  }
  const key = reviewJournalKey(principal, entry.command.command_id);
  let readBack: string | null = null;
  try { store.setItem(key, encoded); readBack = store.getItem(key); } catch { readBack = null; }
  if (readBack !== encoded) {
    // Only this call's own new key is withdrawn; no earlier record is touched.
    try { if (readBack !== null) store.removeItem(key); } catch { /* left for the next strict read to report */ }
    throw new ReviewJournalStorageError('Local review history could not be saved and read back. Earlier records were not changed.');
  }
  return entry;
}

/** Attach a verified receipt to its own record only. The saved request stays retryable if this fails. */
export function saveReviewReceipt(principal: string, commandId: string, receipt: ReviewActionReceipt): ReviewJournalEntry {
  const store = storage(); const key = reviewJournalKey(principal, commandId);
  let raw: string | null;
  try { raw = store.getItem(key); } catch { raw = null; }
  const current = raw === null ? null : decodeEntry(raw, principal);
  if (current === null || current.command.command_id !== commandId || !validReceipt(receipt, current.command)) {
    throw new ReviewJournalStorageError('The verified receipt could not be matched to its saved request. The saved request is unchanged and remains retryable.');
  }
  const next: ReviewJournalEntry = { ...current, receipt };
  const encoded = encodeEntry(next);
  let readBack: string | null = null;
  try { store.setItem(key, encoded); readBack = store.getItem(key); } catch { readBack = null; }
  if (readBack !== encoded) throw new ReviewJournalStorageError('The verified receipt could not be saved. The saved request is unchanged and remains retryable.');
  return next;
}

/** Remove exactly one record, only when it still holds the command the operator chose to clear. */
export function removeReviewRecord(entry: ReviewJournalEntry): void {
  const store = storage(); const key = reviewJournalKey(entry.principal_id, entry.command.command_id);
  let raw: string | null;
  try { raw = store.getItem(key); } catch { throw new ReviewJournalStorageError('The saved review request could not be read safely. It remains available and was not cleared.'); }
  if (raw === null) return;
  const current = decodeEntry(raw, entry.principal_id);
  if (current === null || !sameCommand(current.command, entry.command)) throw new ReviewJournalStorageError('The saved review request changed and was not cleared. Read the retained requests again.');
  try { store.removeItem(key); } catch { throw new ReviewJournalStorageError('The saved review request could not be removed. It remains available.'); }
}

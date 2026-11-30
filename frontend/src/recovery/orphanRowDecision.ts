/**
 * The decisions the retained-request panel makes about one ERR-ORPHAN-HELD
 * answer and one retained row. Kept out of the .tsx so the rules are tested
 * without React, and so the log line and the drop share one decision.
 *
 * ERR-ORPHAN-HELD covers several host states. Three of them mean the row is NOT
 * an orphan at all: the host's in-process journal no longer has the dispatch
 * (dispatch_missing), it finished and the head moved past it
 * (dispatch_not_active_at_head), or it is not a qualified managed-native attempt
 * (native_candidate_required). There is nothing for the person to release and
 * nothing to fix, so the row is dropped without a problem report.
 *
 * Everything else (attachment_target_mismatch, competing_dispatch, unreadable
 * retained coordinates, a native attempt that moved, the release-path causes) is
 * a real coordination or host-state fault and keeps the warning with its cause.
 * An unknown or absent cause warns too: never guess that a fault is benign.
 */
export const notAnOrphanHoldCauses: ReadonlySet<string> = new Set([
  'dispatch_missing',
  'dispatch_not_active_at_head',
  'native_candidate_required',
]);

export type OrphanCheckOutcome =
  | { readonly decision: 'drop'; readonly cause: string }
  | { readonly decision: 'warn'; readonly cause: string | undefined };

const stringOf = (value: unknown): string | undefined =>
  typeof value === 'string' && value.length > 0 ? value : undefined;

/** The producer-typed hold cause an ERR-ORPHAN-HELD reply carries, if any. */
export function orphanHoldCause(error: unknown): string | undefined {
  if (typeof error !== 'object' || error === null) return undefined;
  const { code, cause_detail: detail } = error as { code?: unknown; cause_detail?: unknown };
  return code === 'ERR-ORPHAN-HELD' ? stringOf(detail) : undefined;
}

/** Drop a correct "this is not an orphan" answer; warn on a fault or an unknown cause. */
export function orphanCheckOutcome(error: unknown): OrphanCheckOutcome {
  const cause = orphanHoldCause(error);
  if (cause !== undefined && notAnOrphanHoldCauses.has(cause)) return { decision: 'drop', cause };
  return { decision: 'warn', cause };
}

/**
 * A retained row is evidence only about the attachment whose hydration produced
 * it. When a reconnect swaps in a newer attachment, the old rows are still
 * present until the new hydration replies; asking the host about them in that
 * window is asking about a request that belonged to the previous attachment.
 */
export function rowBelongsToAttachment(
  row: { readonly attachment_id?: string }, attachmentID: string | undefined,
): boolean {
  return row.attachment_id === undefined || row.attachment_id === attachmentID;
}

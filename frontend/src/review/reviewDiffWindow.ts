import type { ReviewDiffLine } from '../bridge/generated/review.gen';

/**
 * A file's diff paints at most this many rows at first and this many more per
 * request, so a very large retained file cannot freeze the pane. Every row stays
 * reachable through the control that names how many remain.
 */
export const REVIEW_DIFF_FIRST_ROWS = 500;
export const REVIEW_DIFF_MORE_ROWS = 2000;

/** The compact view ends where the first hunk ends: the row before the second hunk header, or the whole file. */
export const firstHunkLength = (lines: readonly ReviewDiffLine[]): number => {
  const next = lines.findIndex((line, index) => index > 0 && line.kind === 'hunk');
  return next === -1 ? lines.length : next;
};

export type ReviewDiffHoldCause = 'first_hunk' | 'row_step';

export interface ReviewDiffWindow { readonly shown: number; readonly cause?: ReviewDiffHoldCause }

/** What a file paints before anyone asks for more, and why the rest is held. */
export function initialReviewDiffWindow(lines: readonly ReviewDiffLine[], compact: boolean): ReviewDiffWindow {
  const hunk = compact ? firstHunkLength(lines) : lines.length;
  const shown = Math.min(hunk, REVIEW_DIFF_FIRST_ROWS);
  if (shown >= lines.length) return { shown: lines.length };
  return { shown, cause: shown === hunk && hunk < REVIEW_DIFF_FIRST_ROWS ? 'first_hunk' : 'row_step' };
}

export function nextReviewDiffWindow(shown: number, total: number): ReviewDiffWindow {
  const next = Math.min(total, shown + REVIEW_DIFF_MORE_ROWS);
  return next >= total ? { shown: total } : { shown: next, cause: 'row_step' };
}

const count = (value: number): string => value.toLocaleString('en-US');

/** The one line on the control: how many rows it adds and, when it does not add them all, how many remain. */
export function reviewDiffMoreLabel(shown: number, total: number): string {
  const remaining = total - shown;
  if (remaining === 1) return 'Show the remaining line';
  if (remaining <= REVIEW_DIFF_MORE_ROWS) return `Show the remaining ${count(remaining)} lines`;
  return `Show the next ${count(REVIEW_DIFF_MORE_ROWS)} of ${count(remaining)} remaining lines`;
}

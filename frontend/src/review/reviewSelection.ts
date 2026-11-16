import type { ReviewProposal, ReviewProposalState } from '../bridge/generated/review.gen';

/**
 * The review pane shows a change that needs the person. These sets sort every
 * proposal state by what it asks of the person:
 *  - needs the person: a decision (proposed) or a recovery (failed, interrupted,
 *    partial outcomes, an interrupted revert) is his to make;
 *  - settling: an action he took is still landing or reverting; it stays shown
 *    until it settles, so he sees it happen;
 *  - finished: nothing is asked of him any more; the change leaves the pane.
 * changes_requested is in none of them: the agent owes a revised change. It
 * stays while shown (the feedback turn and the revised change's link are on
 * it) and is never opened by default.
 */
export const REVIEW_NEEDS_PERSON: readonly ReviewProposalState[] = ['proposed', 'failed', 'interrupted', 'partially_landed', 'partially_reverted', 'revert_interrupted'];
export const REVIEW_SETTLING: readonly ReviewProposalState[] = ['approved', 'landing', 'revert_queued', 'reverting'];
export const REVIEW_FINISHED: readonly ReviewProposalState[] = ['landed', 'rejected', 'reverted'];

/** How a selection was made: by the pane's own rule, or by the person opening that change. */
export type ReviewSelectionOrigin = 'default' | 'deliberate';
export type ReviewLeaveCause = 'approved_and_landed' | 'rejected' | 'reverted' | 'finished_on_load';

/** The change the pane opens by itself: the first that needs the person, else the first still settling, else none (''). */
export function defaultReviewSelection(items: readonly ReviewProposal[], skip = ''): string {
  const first = (states: readonly ReviewProposalState[]) => items.find((item) => item.proposal_id !== skip && states.includes(item.state))?.proposal_id;
  return first(REVIEW_NEEDS_PERSON) ?? first(REVIEW_SETTLING) ?? '';
}

export interface ReviewSelectionStep {
  /** The run's listed changes, in the host's order (newest first). */
  readonly items: readonly ReviewProposal[];
  /** The shown change's id; '' when the pane shows none. */
  readonly selected: string;
  readonly origin: ReviewSelectionOrigin;
  /** The shown change's state as just observed; undefined while it has not been read. */
  readonly observed?: ReviewProposalState;
  /** Whether an unfinished state was observed for this same selection before. */
  readonly sawUnfinished: boolean;
}

export type ReviewSelectionDecision =
  | { readonly kind: 'choose'; readonly next: string }
  | { readonly kind: 'stay'; readonly sawUnfinished: boolean }
  | { readonly kind: 'leave'; readonly cause: ReviewLeaveCause; readonly next: string };

/**
 * What the pane shows next. With nothing shown it chooses by the default rule
 * (first load, a run switch, a restart). A shown change that finishes while
 * shown leaves, and so does one the pane opened by itself that turns out to be
 * finished already; one the person opened himself stays whatever its state.
 */
export function nextReviewSelection(step: ReviewSelectionStep): ReviewSelectionDecision {
  if (step.selected === '') return { kind: 'choose', next: defaultReviewSelection(step.items) };
  const state = step.observed;
  if (state === undefined) return { kind: 'stay', sawUnfinished: step.sawUnfinished };
  if (!REVIEW_FINISHED.includes(state)) return { kind: 'stay', sawUnfinished: true };
  const cause: ReviewLeaveCause | undefined = step.sawUnfinished ? (state === 'landed' ? 'approved_and_landed' : state === 'rejected' ? 'rejected' : 'reverted')
    : step.origin === 'default' ? 'finished_on_load' : undefined;
  if (cause === undefined) return { kind: 'stay', sawUnfinished: false };
  return { kind: 'leave', cause, next: defaultReviewSelection(step.items, step.selected) };
}

/** The short line the pane and the announcer give when a change leaves because an action finished. */
export function reviewLeftText(state: ReviewProposalState): string {
  return state === 'rejected' ? 'Change rejected' : state === 'reverted' ? 'Change reverted' : 'Change landed';
}

/**
 * The Board's per-run list is read again only when the run changes, and landing
 * a change does not change the run. The review pane re-reads the same run's list
 * every few seconds, so its observation of a change replaces the older copy.
 */
export function withObservedReviewStates(listed: readonly ReviewProposal[] | undefined, observed: readonly ReviewProposal[]): readonly ReviewProposal[] | undefined {
  if (listed === undefined || observed.length === 0) return listed;
  const latest = new Map(observed.map((item) => [item.proposal_id, item] as const));
  let changed = false;
  const merged = listed.map((item) => { const fresh = latest.get(item.proposal_id); if (fresh === undefined || fresh === item || fresh.state === item.state) return item; changed = true; return fresh; });
  return changed ? merged : listed;
}

import type { ReviewProposal, ReviewProposalState } from '../bridge/generated/review.gen';

/**
 * The review pane shows a change that needs the person. The host decides that
 * for each change (needs_person): his decision on a proposed change, or a
 * recovery of a landing or revert he started. A task's proposed change whose
 * run owner has Full access does not need him; it is opened only on purpose.
 * These sets sort the rest by what the pane does with them:
 *  - settling: an action he took is still landing or reverting; it stays shown
 *    until it settles, so he sees it happen;
 *  - finished: nothing is asked of him any more; the change leaves the pane.
 * changes_requested is in neither: the agent owes a revised change. It stays
 * while shown (the feedback turn and the revised change's link are on it).
 */
export const REVIEW_SETTLING: readonly ReviewProposalState[] = ['approved', 'landing', 'revert_queued', 'reverting'];
export const REVIEW_FINISHED: readonly ReviewProposalState[] = ['landed', 'rejected', 'reverted'];

/** How a selection was made: by the pane's own rule, or by the person opening that change. */
export type ReviewSelectionOrigin = 'default' | 'deliberate';
export type ReviewLeaveCause = 'approved_and_landed' | 'rejected' | 'reverted' | 'finished_on_load' | 'not_needed';

/** The change the pane opens by itself: the first the host marks as needing the person, else the first still settling, else none (''). */
export function defaultReviewSelection(items: readonly ReviewProposal[], skip = ''): string {
  const open = items.filter((item) => item.proposal_id !== skip);
  return open.find((item) => item.needs_person)?.proposal_id ?? open.find((item) => REVIEW_SETTLING.includes(item.state))?.proposal_id ?? '';
}

export interface ReviewSelectionStep {
  /** The run's listed changes, in the host's order (newest first). */
  readonly items: readonly ReviewProposal[];
  /** The shown change's id; '' when the pane shows none. */
  readonly selected: string;
  readonly origin: ReviewSelectionOrigin;
  /** The shown change's state as just observed; undefined while it has not been read. */
  readonly observed?: ReviewProposalState;
  /** The host's needs_person for the shown change as just observed. */
  readonly observedNeedsPerson?: boolean;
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
 * finished already, or that no longer needs the person (its run's owner now has
 * Full access); one the person opened himself stays whatever its state.
 */
export function nextReviewSelection(step: ReviewSelectionStep): ReviewSelectionDecision {
  if (step.selected === '') return { kind: 'choose', next: defaultReviewSelection(step.items) };
  const state = step.observed;
  if (state === undefined) return { kind: 'stay', sawUnfinished: step.sawUnfinished };
  if (step.origin === 'default' && state === 'proposed' && step.observedNeedsPerson === false) return { kind: 'leave', cause: 'not_needed', next: defaultReviewSelection(step.items, step.selected) };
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
 * a change or changing the owner's access does not change the run. The review
 * pane re-reads the same run's list every few seconds, so its observation of a
 * change (state, needs_person) replaces the older copy.
 */
export function withObservedReviewStates(listed: readonly ReviewProposal[] | undefined, observed: readonly ReviewProposal[]): readonly ReviewProposal[] | undefined {
  if (listed === undefined || observed.length === 0) return listed;
  const latest = new Map(observed.map((item) => [item.proposal_id, item] as const));
  let changed = false;
  const merged = listed.map((item) => { const fresh = latest.get(item.proposal_id); if (fresh === undefined || fresh === item || (fresh.state === item.state && fresh.needs_person === item.needs_person)) return item; changed = true; return fresh; });
  return changed ? merged : listed;
}

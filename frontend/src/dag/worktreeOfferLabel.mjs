const oversizedChangesetCode = 'ERR-REVIEW-CHANGESET-TOO-LARGE:';

export function worktreeOfferLabel(state, error, ordinaryLabel) {
  if (state === 'offer_failed' && error?.startsWith(oversizedChangesetCode)) return 'Not offered for review';
  return ordinaryLabel;
}

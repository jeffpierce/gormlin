import { useEffect } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewOpenTarget } from '../bridge/reviewProposal';
import { useReview } from './useReview';
import { useShownReview } from './useShownReview';

/**
 * What the What changes pane holds: the selected run's changes, or a change an
 * agent put there. The latter keeps the pane until the person closes it, it is
 * decided, or another change is opened. `show` brings the pane into view.
 */
export function useReviewPane(client: HostClient, enabled: boolean, selectedRunId: string, offered: readonly string[], visible: boolean, show: () => void) {
  const shown = useShownReview(client, enabled, (runId, proposalId, atStart) => { review.selectIn(runId, proposalId); if (!atStart) show(); });
  const review = useReview(client, enabled, shown.runId || selectedRunId, shown.runId ? undefined : offered, visible);
  const over = shown.runId !== '' && review.listSettled && !review.proposal && review.leftNotice === null;
  useEffect(() => { if (over) shown.close(); }, [over, shown.close]);
  /** Opens a change of the selected run. */
  const open = (id: string, target?: ReviewOpenTarget) => {
    if (shown.runId) { shown.close(); review.selectIn(selectedRunId, id, target); } else review.select(id, target);
    show();
  };
  /** Opens a change of a run the caller is about to select. */
  const openIn = (runId: string, id: string) => { shown.close(); review.selectIn(runId, id); show(); };
  return { review, open, openIn, isShown: shown.runId !== '', onClose: shown.runId ? shown.close : undefined };
}

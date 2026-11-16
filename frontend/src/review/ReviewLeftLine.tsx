import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { ReviewLeftNotice } from './useReviewLeave';

/**
 * The line the pane shows for a few seconds after a change it was showing
 * finished and left. The announcer already said it, so this line is not a
 * live region; the glyph is decoration beside the words.
 */
export function ReviewLeftLine({ notice }: { readonly notice: ReviewLeftNotice | null }) {
  if (notice === null) return null;
  return <p className="reviewPane__left" data-left-proposal-id={notice.proposalId}>
    <span aria-hidden="true"><StatusIndicator state={stateFor('completed')} showWord={false} /></span>
    <span>{notice.title ? <>{notice.text}: <strong>{notice.title}</strong></> : `${notice.text}.`}</span>
  </p>;
}

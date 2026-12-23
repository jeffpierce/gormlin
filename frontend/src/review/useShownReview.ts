import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { subscribeStateTopic } from '../bridge/stateTopic';

/**
 * The change an agent put in the What changes pane: a commit range to read
 * (dag review_show), or a change it proposed from its conversation, which no
 * run lists. The host pushes when there is one; the page asks which and opens
 * it. At start the pane takes back the one it had, without changing the view.
 */
export function useShownReview(client: HostClient, enabled: boolean, open: (runId: string, proposalId: string, atStart: boolean) => void) {
  const [runId, setRunId] = useState('');
  const opening = useRef(open); opening.current = open;
  const started = useRef(false);
  useEffect(() => {
    if (!enabled) return undefined;
    let live = true;
    const ask = (atStart: boolean) => {
      void client.reviewQuery({ action: 'shown' }).then(({ proposal }) => {
        if (!live || !proposal) return;
        setRunId(proposal.run_id);
        opening.current(proposal.run_id, proposal.proposal_id, atStart);
      }).catch((cause: unknown) => { if (live) console.warn('review.shown.unread', { at_start: atStart, cause: String(cause) }); });
    };
    if (!started.current) { started.current = true; ask(true); }
    const stop = subscribeStateTopic(client, 'review.shown', () => ask(false));
    return () => { live = false; stop(); };
  }, [client, enabled]);
  const close = useCallback(() => setRunId(''), []);
  return { runId, close };
}

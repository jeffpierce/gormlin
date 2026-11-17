import { useEffect } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/**
 * Read failures the review pane no longer draws go to the host log, once per cause: the shown change's read,
 * the older-history walk, and the optional local request history. The pane repairs the first two on the next
 * push; the local history is optional and never blocks a review action.
 */
export function useReviewPaneReports(runId: string, proposalId: string, readError: string, olderError: string, storageError: string) {
  useEffect(() => {
    if (readError) reportActiveUIEvent({ level: 'warn', event: 'review.read_failed', surface: 'board', cause: readError, fields: { run_id: runId, proposal_id: proposalId } });
  }, [readError, runId, proposalId]);
  useEffect(() => {
    if (olderError) reportActiveUIEvent({ level: 'warn', event: 'review.older_history_failed', surface: 'board', cause: olderError, fields: { run_id: runId } });
  }, [olderError, runId]);
  useEffect(() => {
    if (storageError) reportActiveUIEvent({ level: 'warn', event: 'review.local_history_unavailable', surface: 'board', cause: storageError });
  }, [storageError]);
}

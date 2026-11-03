import { useEffect, useRef } from 'react';
import type { HostClient } from '../bridge/client';
import { createUIEventReporter } from '../diagnostic/uiEvent';

/**
 * Host-log receipts for task-end changesets reaching the review pane. Each new
 * offered set the run projection names is one info line (the pane re-reads its
 * list on it); a set that a complete list read made after it still lacks is one
 * warning, so a missing proposal is diagnosable from the log, not read as "no change".
 */
export function useReviewOfferDiagnostics(client: HostClient, runId: string, offered: readonly string[], unlisted: readonly string[] | undefined) {
  const reporter = useRef<ReturnType<typeof createUIEventReporter>>();
  useEffect(() => {
    reporter.current = createUIEventReporter((event) => client.uiEvent(event));
    return () => { reporter.current?.dispose(); reporter.current = undefined; };
  }, [client]);
  const offeredKey = offered.join(','), unlistedKey = unlisted?.join(',') ?? '';
  useEffect(() => {
    if (runId && offeredKey) reporter.current?.report({ level: 'info', event: 'review.changeset_offer_observed', surface: 'board',
      fields: { run_id: runId, offered: offeredKey, count: offeredKey.split(',').length } });
  }, [runId, offeredKey]);
  useEffect(() => {
    if (runId && unlistedKey) reporter.current?.report({ level: 'warn', event: 'review.changeset_offer_unlisted', surface: 'board',
      cause: 'The run projection names an offered changeset that the complete review list for the run does not include.',
      fields: { run_id: runId, unlisted: unlistedKey, offered: offeredKey } });
  }, [runId, unlistedKey]);
}

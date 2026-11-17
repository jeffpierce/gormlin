import { useEffect } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGAttemptSnapshot } from '../bridge/generated/dag.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { windowCostText } from '../usage/windowCostText';
import { useDAGJobsUsage } from './useDAGJobsUsage';

export interface DAGJobsCostCoverageProps {
  readonly client: HostClient;
  /** Usage belongs to this attempt's own child conversation, not the run's parent. */
  readonly attempt: DAGAttemptSnapshot;
}

/**
 * Cost of the selected task's current attempt, read from the usage summary
 * filtered to that attempt's own conversation since it started. Cost is the
 * reply's window valuation: the same priced total the usage dashboard shows,
 * summed over every request in that window. Nothing is drawn until a reply came.
 */
export function DAGJobsCostCoverage({ client, attempt }: DAGJobsCostCoverageProps) {
  const reading = useDAGJobsUsage(client, attempt);
  const { reply, error } = reading;
  const tokens = reply?.totals?.counters.total_tokens;
  // A failed read is not drawn: it goes to the log once per cause, and the reader reads again when usage next moves.
  useEffect(() => {
    if (error) reportActiveUIEvent({ level: 'warn', event: 'jobs.cost.read_failed', surface: 'jobs', cause: error, fields: { attempt_id: attempt.attempt_id, earlier_reply_shown: reply !== null } });
  }, [error, attempt.attempt_id]);
  if (!reply) return null;
  return <section className="dagJobs__costCoverage" aria-label="Cost of this attempt">
    <div className="dagJobs__detailsHeader"><h3>Cost</h3></div>
    <dl className="dagJobs__facts">
      {tokens !== undefined && <><dt>Tokens</dt><dd>{tokens}</dd></>}
      <dt>Cost</dt><dd>{windowCostText(reply)}</dd>
    </dl>
  </section>;
}

export default DAGJobsCostCoverage;

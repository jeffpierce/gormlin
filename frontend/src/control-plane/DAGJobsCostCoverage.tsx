import { CodedMessage } from '../shell/CodedMessage';
import type { HostClient } from '../bridge/client';
import type { DAGAttemptSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { windowCostText } from '../usage/windowCostText';
import { jobsUsageCoverageState } from './DAGJobsUsageReader';
import { useDAGJobsUsage } from './useDAGJobsUsage';

export interface DAGJobsCostCoverageProps {
  readonly client: HostClient;
  /** Usage belongs to this attempt's own child conversation, not the run's parent. */
  readonly attempt: DAGAttemptSnapshot;
}

/**
 * Cost/coverage control for the selected task's current attempt, read from the
 * usage summary filtered to that attempt's own conversation since it started.
 * Cost is the reply's window valuation: the same priced total the usage
 * dashboard shows, summed over every request in that window.
 */
export function DAGJobsCostCoverage({ client, attempt }: DAGJobsCostCoverageProps) {
  const reading = useDAGJobsUsage(client, attempt);
  const { reply, error, loading } = reading;
  const totals = reply?.totals;
  const coverageState = stateFor(jobsUsageCoverageState(reading));
  return <section className="dagJobs__costCoverage" aria-label="Cost and coverage for this attempt">
    <div className="dagJobs__detailsHeader"><h3>Cost &amp; coverage</h3><StatusIndicator state={coverageState} /></div>
    {loading && !reply && <p className="dagJobs__empty">Reading usage evidence…</p>}
    {error && <p className="dagJobs__error" role="alert"><CodedMessage text={error} />{reply ? ` Last observed at ${reply.as_of}.` : ''}</p>}
    {reply && <dl className="dagJobs__facts">
      <dt>Tokens</dt><dd>{totals?.counters.total_tokens ?? 'not observed'}</dd>
      <dt>Cost</dt><dd>{windowCostText(reply)}</dd>
      <dt>Attempts</dt><dd>{totals ? `${totals.attempts} · ${totals.complete_attempts} complete · ${totals.partial_attempts} partial · ${totals.unobserved_attempts} unobserved` : 'not observed'}</dd>
    </dl>}
  </section>;
}

export default DAGJobsCostCoverage;

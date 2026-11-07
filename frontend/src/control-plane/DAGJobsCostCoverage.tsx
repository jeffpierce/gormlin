import { CodedMessage } from '../shell/CodedMessage';
import type { HostClient } from '../bridge/client';
import type { DAGAttemptSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { jobsUsageCoverageState } from './DAGJobsUsageReader';
import { useDAGJobsUsage } from './useDAGJobsUsage';

export interface DAGJobsCostCoverageProps {
  readonly client: HostClient;
  /** Usage belongs to this attempt's own child conversation, not the run's parent. */
  readonly attempt: DAGAttemptSnapshot;
}

const money = (bucket: { readonly money_amount: string | null; readonly money_currency: string | null }): string | undefined =>
  bucket.money_amount === null ? undefined : `${bucket.money_amount}${bucket.money_currency ? ` ${bucket.money_currency}` : ''}`;

/**
 * Cost/coverage control for the selected task's current attempt. Wired to the
 * real usage-summary projection (client.usageSummary, D03) filtered by that
 * attempt's own conversation_id — the only production coverage/cost source
 * this surface has, so nothing here is synthesized.
 */
export function DAGJobsCostCoverage({ client, attempt }: DAGJobsCostCoverageProps) {
  const reading = useDAGJobsUsage(client, attempt);
  const { reply, error, loading } = reading;
  const totals = reply?.totals;
  const coverageState = stateFor(jobsUsageCoverageState(reading));
  const amount = reply?.buckets.map(money).find((value) => value !== undefined);
  return <section className="dagJobs__costCoverage" aria-label="Cost and coverage for this attempt">
    <div className="dagJobs__detailsHeader"><h3>Cost &amp; coverage</h3><StatusIndicator state={coverageState} /></div>
    {loading && !reply && <p className="dagJobs__empty">Reading usage evidence…</p>}
    {error && <p className="dagJobs__error" role="alert"><CodedMessage text={error} />{reply ? ` Last observed at ${reply.as_of}.` : ''}</p>}
    {reply && <dl className="dagJobs__facts">
      <dt>Tokens</dt><dd>{totals?.counters.total_tokens ?? 'not observed'}</dd>
      <dt>Cost</dt><dd>{amount ?? 'not observed'}</dd>
      <dt>Attempts</dt><dd>{totals ? `${totals.attempts} · ${totals.complete_attempts} complete · ${totals.partial_attempts} partial · ${totals.unobserved_attempts} unobserved` : 'not observed'}</dd>
    </dl>}
  </section>;
}

export default DAGJobsCostCoverage;

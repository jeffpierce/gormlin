import type { ReactNode } from 'react';
import type { UsageGroup } from '../bridge/generated/usage.gen';
import { tokenCount, tokenCountLabel, tokenLowerBound } from './usageTokenDisplay';
import { UsageGroupCost, type UsageCostSource } from './UsageGroupCost';
import { vendorName } from '../admin/vendorName';

const names: Record<string, string> = { local: 'Local', subscription: 'Subscription', 'metered-api': 'Metered' };
const colors: Record<string, string> = { local: 'var(--color-usage-local)', subscription: 'var(--color-usage-subscription)', 'metered-api': 'var(--color-usage-metered)' };

/** The lane's name with the provider its buckets ran on, e.g. "Local (Ollama)". */
const legendName = (lane: UsageGroup): string => {
  const base = names[lane.id] ?? (lane.id || 'Unattributed');
  const providers = [...new Set(lane.buckets.map((bucket) => vendorName(bucket.vendor_id, '')).filter((name) => name !== ''))];
  return providers.length ? `${base} (${providers.join(', ')})` : base;
};

export function UsageLanes({ lanes, totalTokens, details, cost }: {
  lanes?: readonly UsageGroup[]; totalTokens: number | null; details: (group: UsageGroup) => ReactNode; cost: UsageCostSource;
}) {
  const share = (lane: UsageGroup) => lane.totals.counters.total_tokens !== null && totalTokens !== null && totalTokens > 0
    ? Math.min(100, lane.totals.counters.total_tokens / totalTokens * 100) : null;
  return <section className="usageDashboard__section" aria-labelledby="usage-where-it-went">
    <h3 id="usage-where-it-went">Where it went</h3>
    {lanes === undefined ? <p className="usageDashboard__empty">Lane totals are unavailable from this host.</p>
      : !lanes.length ? <p className="usageDashboard__empty">No lane usage recorded in this scope.</p> : <>
        <div className="usageDashboard__laneBar" role="img" aria-label={`Known tokens by configured lane: ${lanes.map((lane) => `${names[lane.id] ?? (lane.id || 'Unattributed')}, ${tokenCountLabel(lane.totals.counters.total_tokens, tokenLowerBound(lane.totals, 'total'))} tokens`).join('; ')}`}>
          {lanes.map((lane) => <span key={lane.id} style={{ width: `${share(lane) ?? 0}%`, background: colors[lane.id] ?? 'var(--color-text-secondary)' }} />)}
        </div>
        <div className="usageDashboard__laneLegend">{lanes.map((lane) => <span key={lane.id}>
          <span className="usageDashboard__laneSwatch" style={{ background: colors[lane.id] ?? 'var(--color-text-secondary)' }} aria-hidden="true" />
          <strong>{legendName(lane)}</strong>
          <span aria-label={`${tokenCountLabel(lane.totals.counters.total_tokens, tokenLowerBound(lane.totals, 'total'))} tokens`}>{tokenCount(lane.totals.counters.total_tokens, tokenLowerBound(lane.totals, 'total'))}</span>
          <UsageGroupCost dimension="lane" id={lane.id} source={cost} />
        </span>)}</div>
        <details className="usageDashboard__laneEvidence"><summary>Configured lanes · billing unconfirmed</summary>
          <p>Shares use known token subtotals. Configured intent does not establish billing or a zero cost.</p>
          {lanes.map((lane) => <div key={lane.id}><h4>{names[lane.id] ?? (lane.id || 'Unattributed')}</h4>
            <p>{lane.totals.complete_attempts} complete · {lane.totals.partial_attempts} partial · {lane.totals.unobserved_attempts} unobserved attempts</p>
            {details(lane)}</div>)}
        </details>
      </>}
  </section>;
}

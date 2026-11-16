import type { UsageGroup } from '../bridge/generated/usage.gen';
import type { UsagePlanCredit } from '../bridge/generated/usage.gen';
import { UsageGroupCost, type UsageCostSource } from './UsageGroupCost';
import { PlanCreditDisplay } from './PlanCreditDisplay';
import { planCreditReasonText } from './planCreditText';

import { tokenCount, tokenCountLabel, tokenLowerBound } from './usageTokenDisplay';
export { tokenCount } from './usageTokenDisplay';
const dateText = (value: string | null, absent: string): string => value === null || value === '' ? absent : (Number.isNaN(Date.parse(value)) ? value : new Date(value).toLocaleString());
const laneColor: Record<string, string> = { local: 'var(--color-usage-local)', subscription: 'var(--color-usage-subscription)', 'metered-api': 'var(--color-usage-metered)' };
const laneWord: Record<string, string> = { local: 'local', subscription: 'subscription', 'metered-api': 'metered' };

/** Provider groups may span buckets; show configured class only when every bucket agrees. */
const configuredClass = (group: UsageGroup): string => {
  if (group.buckets.length === 0) return 'not reported';
  const values = group.buckets.map((bucket) => bucket.intended_class.trim());
  if (values.some((value) => value === '')) return 'not reported';
  return new Set(values).size === 1 ? values[0] : 'mixed';
};

function Count({ value, lowerBound = false }: { value: number | null; lowerBound?: boolean }) {
  return <span aria-label={tokenCountLabel(value, lowerBound)}>{tokenCount(value, lowerBound)}</span>;
}

interface UsageTableProps {
  kind: 'provider' | 'agent' | 'session';
  groups: readonly UsageGroup[];
  totalTokens?: number | null;
  cost: UsageCostSource;
  planCredits?: readonly UsagePlanCredit[];
  planCreditReason?: string;
}

export function UsageTable({ kind, groups, totalTokens, cost, planCredits, planCreditReason }: UsageTableProps) {
  const title = kind === 'provider' ? 'By provider' : kind === 'agent' ? 'By agent' : 'Session history';
  const columns = kind === 'provider' ? ['Provider', 'Input', 'Output', 'Cache R', 'Cache W', 'Calls', 'Cost']
    : kind === 'agent' ? ['Agent', 'Share of known tokens', 'Tokens', 'Calls', 'Est. cost']
      : ['Session', 'Started', 'Ended', 'Tokens', 'Calls', 'Est. cost'];
  return <section className="usageDashboard__section" aria-labelledby={`usage-${kind}`}>
    <h3 id={`usage-${kind}`}>{title}</h3>
    {!groups.length ? <p className="usageDashboard__empty">No {kind} usage recorded in this scope.</p>
      : <div className="usageDashboard__tableScroll" role="region" aria-label={title} tabIndex={0}>
        <table className={`usageDashboard__table usageDashboard__table--${kind}`}>
          <thead><tr>{columns.map((column) => <th scope="col" key={column} title={column === 'Est. cost' || column === 'Cost' ?'Published-price estimate for this row, not a provider charge. Subscription API-equivalent rows are labeled separately.' : undefined}>{column}</th>)}</tr></thead>
          <tbody>{groups.map((group) => {
            const counters = group.totals.counters;
            const share = counters.total_tokens !== null && totalTokens != null && totalTokens > 0
              ? Math.min(100, counters.total_tokens / totalTokens * 100) : null;
            const provider = group.id.toLowerCase() === 'ollama' || group.id.toLowerCase() === 'vendor-ollama'
              || group.buckets.some((bucket) => bucket.vendor_id.toLowerCase() === 'ollama' || bucket.vendor_id.toLowerCase() === 'vendor-ollama');
            const name = kind === 'provider' && provider ? 'Ollama'
              : kind === 'agent' && group.id === '' ? '(direct)' : (group.id || 'Unattributed');
            const lane = configuredClass(group);
            const identity = kind === 'session' && name.length > 8 ? <span className="usageDashboard__sessionId" tabIndex={0} title={name} aria-label={`Session ${name}`}>{`${name.slice(0, 8)}…`}</span> : name;
            const accountCredits = provider && planCredits ? Array.from(new Set(group.buckets.map((bucket) => bucket.account_id)))
              .flatMap((accountId) => {
                const item = planCredits.find((credit) => credit.account_id === accountId);
                return item ? [{ accountId, label: group.buckets.find((bucket) => bucket.account_id === accountId)?.account_label || accountId, projection: item.plan_credit }] : [];
              }) : [];
            return <tr key={group.id}>
                <th scope="row"><span className="usageDashboard__identity">
                  {kind === 'provider' ? <span className="usageDashboard__providerIdentity"><span className="usageDashboard__laneSwatch" style={{ background: laneColor[lane] ?? 'var(--color-text-secondary)' }} aria-hidden="true" /><span>{name}</span><span className="usageDashboard__laneBadge">{laneWord[lane] ?? lane}</span></span> : identity}
                </span>{accountCredits.length > 0 && <div className="usageDashboard__planCredits">{accountCredits.map((credit) => <div key={credit.accountId}>
                  <strong>{credit.label}</strong><PlanCreditDisplay context="usage" projection={credit.projection} />
                </div>)}</div>}{provider && !planCredits && <p className="usageDashboard__empty">{planCreditReasonText(planCreditReason)}</p>}</th>
                {kind === 'provider' ? <>
                  <td><Count value={counters.input_tokens} lowerBound={tokenLowerBound(group.totals, 'input')} /></td><td><Count value={counters.output_tokens} lowerBound={tokenLowerBound(group.totals, 'output')} /></td>
                  <td><Count value={counters.cache_read_tokens} /></td><td><Count value={counters.cache_write_tokens} /></td>
                </> : kind === 'agent' ? <>
                  <td><div className="usageDashboard__inlineShare">
                    <span className="usageDashboard__share" aria-hidden="true"><span style={{ width: `${share ?? 0}%` }} /></span>
                    <span>{share === null ? 'not reported' : `${share.toFixed(1)}%`}</span>
                  </div></td><td><Count value={counters.total_tokens} lowerBound={tokenLowerBound(group.totals, 'total')} /></td>
                </> : <>
                  <td aria-label={!group.started_at ? 'Session start unavailable' : `Session started ${group.started_at}`}>{dateText(group.started_at, 'not recorded')}</td><td aria-label={!group.ended_at ? 'Session still open, no end recorded' : `Session ended ${group.ended_at}`}>{dateText(group.ended_at, 'still open')}</td>
                  <td><Count value={counters.total_tokens} lowerBound={tokenLowerBound(group.totals, 'total')} /></td>
                </>}
                <td aria-label={group.totals.calls === null ? `Provider call count unavailable; ${group.totals.unmarked_calls} reserved dispatches have no dispatch marker` : `${group.totals.calls} provider calls${group.totals.unmarked_calls ? `; ${group.totals.unmarked_calls} reserved dispatches have no dispatch marker` : ''}`}>{group.totals.calls === null ? 'not reported' : group.totals.calls}</td>
                <td><UsageGroupCost dimension={kind} id={group.id} source={cost} /></td>
              </tr>;
          })}</tbody>
        </table>
      </div>}
    {kind === 'provider' && groups.length > 0 && <p className="usageDashboard__cacheNote">Cache writes are called out because a mid-session model demotion bills a fresh one. A spike here without a matching rise in calls is the tell.</p>}
  </section>;
}

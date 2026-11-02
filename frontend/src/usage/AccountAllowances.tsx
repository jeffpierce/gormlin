import type { ReactElement } from 'react';
import type { AccountAllowance } from '../bridge/generated/usage.gen';
import { allowanceSummary } from '../shell/AllowancePill';

/*
 * The newest subscription allowance each subscription account reported (5-hour
 * and weekly windows, paid extra usage). Display only. An account that has
 * answered but never reported an allowance says so rather than showing 0%.
 */
export function AccountAllowances({ accounts }: { readonly accounts: readonly AccountAllowance[] }): ReactElement | null {
  if (accounts.length === 0) return null;
  return <section className="usageDashboard__section" aria-labelledby="usage-allowance"><h3 id="usage-allowance">Subscription allowance</h3>
    <dl className="usageDashboard__bucketFields">
      {accounts.map((row) => <div key={row.account_id}>
        <dt>{row.account_label || row.account_id}</dt>
        <dd>{row.allowance && allowanceSummary(row.allowance) ? allowanceSummary(row.allowance) : 'Allowance not reported'}
          {row.observed_at && Number.isFinite(Date.parse(row.observed_at)) ? ` · as of ${new Date(row.observed_at).toLocaleString()}` : ''}</dd>
      </div>)}
    </dl>
  </section>;
}

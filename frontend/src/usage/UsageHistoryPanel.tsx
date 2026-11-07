import { useEffect, useState, type ReactElement } from 'react';
import { adminErrorText } from '../admin/adminErrorText';
import type { UsageHistoryClient, UsageHistoryDays } from './usageHistoryClient';
import type { UsageHistoryReply } from '../bridge/generated/usage.gen';
import { UsageHistoryChart, HistoryLegend } from './UsageHistoryChart';
import { SessionBudgetTable } from './SessionBudgetTable';
import { defaultCurrency, dayCost, fullNumber, moneyText, totalsOf } from './usageHistoryMath';
import './usageHistory.css';

interface Props { readonly titles?: ReadonlyMap<string, string>; readonly client: UsageHistoryClient; /** Changes when the dashboard refreshes, so the graphs follow it. */ readonly refreshKey: string }

export function UsageHistoryPanel({ client, refreshKey, titles }: Props): ReactElement {
  const [days, setDays] = useState<UsageHistoryDays>(30);
  const [reply, setReply] = useState<UsageHistoryReply | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [currencyChoice, setCurrencyChoice] = useState<string | null>(null);
  useEffect(() => {
    let live = true;
    setError(null);
    client.usageHistory(days).then((next) => { if (live) setReply(next); }, (cause: unknown) => { if (live) setError(adminErrorText(cause, 'The usage history could not be read.')); });
    return () => { live = false; };
  }, [client, days, refreshKey]);
  const shown = reply !== null && reply.days === days ? reply : null;
  const currency = shown === null ? '' : (currencyChoice !== null && shown.currencies.includes(currencyChoice) ? currencyChoice : defaultCurrency(shown.currencies));
  const totals = shown === null ? null : totalsOf(shown.points, currency);
  return <>
    <section className="usageDashboard__section usageHistory" aria-labelledby="usage-history-heading">
      <h3 id="usage-history-heading">Usage history</h3>
      <div className="usageHistory__controls">
        <div role="group" aria-label="History span">
          {([30, 90] as const).map((n) => <button key={n} type="button" className="usageDiagnostic__button" aria-pressed={days === n} onClick={() => setDays(n)}>Last {n} days</button>)}
        </div>
        {shown !== null && shown.currencies.length > 1 ? <label>Cost currency <select value={currency} onChange={(e) => setCurrencyChoice(e.target.value)}>{shown.currencies.map((c) => <option key={c} value={c}>{c}</option>)}</select></label> : null}
      </div>
      {error !== null ? <p className="usageDiagnostic__error" role="alert">Usage history failed: {error}</p> : null}
      {shown === null && error === null ? <p role="status">Loading usage history…</p> : null}
      {shown !== null && totals !== null ? <>
        <p className="usageDashboard__explanation">{shown.requests === 0 ? `No provider requests between ${shown.from} and ${shown.to}.`
          : `${fullNumber(shown.requests)} requests, ${fullNumber(totals.input)} input and ${fullNumber(totals.output)} output tokens, ${shown.from} to ${shown.to} (${shown.timezone}).${currency ? ` Estimated cost ${moneyText(totals.cost, currency)}.` : ''}${shown.unpriced_requests > 0 ? ` ${fullNumber(shown.unpriced_requests)} requests could not be priced and add tokens only.` : ''}`}</p>
        <HistoryLegend currency={currency} />
        <UsageHistoryChart points={shown.points} currency={currency} kind="tokens" />
        {currency ? <UsageHistoryChart points={shown.points} currency={currency} kind="cost" /> : null}
        <details className="usageHistory__data"><summary>Show the daily values as a table</summary>
          <div className="usageDashboard__tableScroll"><table className="usageDashboard__table usageHistory__dataTable"><caption className="usageHistory__srOnly">Daily usage, {shown.from} to {shown.to}</caption>
            <thead><tr><th scope="col">Day</th><th scope="col">Requests</th><th scope="col">Input</th><th scope="col">Output</th>{currency ? <th scope="col">Cost</th> : null}</tr></thead>
            <tbody>{[...shown.points].reverse().map((p) => <tr key={p.date}><th scope="row">{p.date}</th><td>{fullNumber(p.requests)}</td><td>{fullNumber(p.input_tokens)}</td><td>{fullNumber(p.output_tokens)}</td>{currency ? <td>{moneyText(dayCost(p, currency), currency)}</td> : null}</tr>)}</tbody></table></div>
        </details>
      </> : null}
    </section>
    {shown !== null ? <SessionBudgetTable sessions={shown.sessions} total={shown.sessions_total} budget={shown.budget_tokens} titles={titles} /> : null}
  </>;
}

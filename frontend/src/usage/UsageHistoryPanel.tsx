import { useEffect, useRef, useState, type ReactElement } from 'react';
import { adminErrorText } from '../admin/adminErrorText';
import type { UsageHistoryClient, UsageHistoryDays } from './usageHistoryClient';
import type { UsageHistoryReply } from '../bridge/generated/usage.gen';
import { UsageHistoryChart, HistoryLegend } from './UsageHistoryChart';
import { SessionBudgetTable } from './SessionBudgetTable';
import { defaultCurrency, dayCostLabel, fullNumber, moneyText, totalsOf } from './usageHistoryMath';
import './usageHistory.css';

interface Props { readonly titles?: ReadonlyMap<string, string>; readonly client: UsageHistoryClient; /** Changes when the dashboard refreshes, so the graphs follow it. */ readonly refreshKey: string }

export function UsageHistoryPanel({ client, refreshKey, titles }: Props): ReactElement {
  const [days, setDays] = useState<UsageHistoryDays>(30);
  const [reply, setReply] = useState<UsageHistoryReply | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [currencyChoice, setCurrencyChoice] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [announcement, setAnnouncement] = useState('');
  const generation = useRef(0);
  const lastStanding = useRef('');
  useEffect(() => {
    const request = ++generation.current;
    setLoading(true);
    client.usageHistory(days).then((next) => {
      if (request !== generation.current) return;
      setReply(next); setError(null); setLoading(false);
      const standing = JSON.stringify([next.budget_tokens, next.sessions, next.session_replay_coverage]);
      if (standing !== lastStanding.current) {
        lastStanding.current = standing;
        setAnnouncement(`Session budget standing updated at ${new Date(next.budget_as_of).toLocaleTimeString()}. ${next.sessions_total} retained conversations; budget ${next.budget_tokens > 0 ? next.budget_tokens.toLocaleString() + ' tokens' : 'off'}.`);
      }
    }, (cause: unknown) => {
      if (request !== generation.current) return;
      setLoading(false); setError(adminErrorText(cause, 'The usage history could not be read.'));
      lastStanding.current = '';
      setAnnouncement('Session usage refresh failed. Retained values are not current.');
    });
    return () => { generation.current++; };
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
      {shown !== null && (error !== null || loading) ? <p className="usageDiagnostic__stale">{loading ? 'Refreshing history and session standing.' : 'History and session standing are stale.'} Retaining the last successful session reading from {new Date(shown.budget_as_of).toLocaleString()}; these values are not current.</p> : null}
      {shown === null && error === null ? <p role="status">Loading usage history…</p> : null}
      {shown !== null && totals !== null ? <>
        <p className="usageDashboard__explanation">{shown.requests === 0 ? `${shown.coverage_complete ? 'No provider requests recorded' : 'No readable provider requests found'} between ${shown.from} and ${shown.to}.`
          : `${fullNumber(shown.requests)} requests, ${fullNumber(totals.input)} observed input and ${fullNumber(totals.output)} observed output tokens, ${shown.from} to ${shown.to} (${shown.timezone}).${shown.missing_input_requests || shown.missing_output_requests ? ` Missing counters: ${shown.missing_input_requests} input, ${shown.missing_output_requests} output.` : ''}${currency ? totals.costObserved ? ` ${totals.costPartial ? 'Partial priced subtotal' : totals.costComplete ? 'Observed priced subtotal' : 'Known priced subtotal'} ${moneyText(totals.cost, currency)}${totals.costComplete ? '.' : ', with incomplete coverage.'}` : ` No observed ${currency} cost amount is available in this range.` : ''}${shown.partial_cost_requests > 0 ? ` ${shown.partial_cost_requests} partial cost subtotals.` : ''}${shown.unknown_currency_cost_requests > 0 ? ` ${shown.unknown_currency_cost_requests} requests have unknown-currency cost evidence.` : ''}${shown.cost_not_applicable_requests > 0 ? ` ${shown.cost_not_applicable_requests} local requests have no applicable published API cost.` : ''}${shown.unpriced_requests > 0 ? ` ${fullNumber(shown.unpriced_requests)} requests have unpriced cost evidence.` : ''}`}</p>
        {!shown.coverage_complete ? <p role="status">History coverage is incomplete: {shown.unreadable_lines} unreadable or torn lines, {shown.unreadable_files} unreadable files, and {shown.unknown_date_lines} requests with unknown dates. Such records may affect any date in this range.</p> : null}
        <HistoryLegend currency={currency} />
        <UsageHistoryChart points={shown.points} currency={currency} kind="tokens" />
        {currency ? <UsageHistoryChart points={shown.points} currency={currency} kind="cost" /> : null}
        <details className="usageHistory__data"><summary>Show the daily values as a table</summary>
          <div className="usageDashboard__tableScroll"><table className="usageDashboard__table usageHistory__dataTable"><caption className="usageHistory__srOnly">Daily usage, {shown.from} to {shown.to}</caption>
            <thead><tr><th scope="col">Day</th><th scope="col">Requests</th><th scope="col">Input</th><th scope="col">Output</th>{currency ? <th scope="col">Cost</th> : null}</tr></thead>
            <tbody>{[...shown.points].reverse().map((p) => <tr key={p.date}><th scope="row">{p.date}{!p.coverage_complete ? ' (range uncertain)' : ''}</th><td>{fullNumber(p.requests)}</td><td>{fullNumber(p.input_tokens)}{p.missing_input_requests ? ` observed; ${p.missing_input_requests} missing` : ''}</td><td>{fullNumber(p.output_tokens)}{p.missing_output_requests ? ` observed; ${p.missing_output_requests} missing` : ''}</td>{currency ? <td>{dayCostLabel(p, currency)}</td> : null}</tr>)}</tbody></table></div>
        </details>
      </> : null}
    </section>
    <p className="usageHistory__srOnly" role="status" aria-live="polite" aria-atomic="true">{announcement}</p>
    {shown !== null ? <SessionBudgetTable sessions={shown.sessions} total={shown.sessions_total} budget={shown.budget_tokens} replay={shown.session_replay_coverage} stale={error !== null || loading} titles={titles} /> : null}
  </>;
}

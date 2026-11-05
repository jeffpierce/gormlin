import type { ReactElement } from 'react';
import { failedRecentlyCount, type BoardRow } from './boardWork';
import './BoardSummaryCards.css';

export interface BoardSummaryCardsProps {
  /** The host's running count, the same fact as the top bar's running chip; undefined while unobserved.
   * Active Board rows are not counted: a held run stays listed there but is not working. */
  readonly running: number | undefined;
  readonly recent: readonly BoardRow[];
  /** Holds plus parked ceilings waiting on the operator; undefined while either read is unobserved. */
  readonly rulings: number | undefined;
  /** The usage strip's Today spend text, verbatim from the host's valuation. */
  readonly spendToday: string | number | undefined;
}

const DOLLARS = /^~?\$\d+(?:\.\d+)?/;

function Card({ label, value, note, attention }: { readonly label: string; readonly value: string; readonly note?: string; readonly attention?: boolean }): ReactElement {
  return <li className={`boardCards__card${attention ? ' is-attention' : ''}`}>
    <span className="boardCards__label">{label}</span>
    <strong className="boardCards__value">{value}</strong>
    {note ? <small className="boardCards__note">{note}</small> : null}
  </li>;
}

/** Overall status at a glance: what is working, what waits on the operator, what failed, what today cost.
 * Every figure comes from a read the top bar, the Board or the usage strip already makes. */
export function BoardSummaryCards({ running, recent, rulings, spendToday }: BoardSummaryCardsProps): ReactElement {
  const failed = failedRecentlyCount(recent);
  const spendText = spendToday === undefined ? undefined : String(spendToday);
  const spendValue = spendText?.match(DOLLARS)?.[0] ?? '—';
  return <ul className="boardCards" aria-label="Overall status">
    <Card label="Working now" value={running === undefined ? '—' : String(running)} note={running === undefined ? 'Not observed yet' : undefined} />
    <Card label="Needs your ruling" value={rulings === undefined ? '—' : String(rulings)} note={rulings === undefined ? 'Not observed yet' : undefined} attention={(rulings ?? 0) > 0} />
    <Card label="Failed recently" value={String(failed)} attention={failed > 0} />
    <Card label="Spend today" value={spendValue} note={spendText ?? 'Not reported'} />
  </ul>;
}

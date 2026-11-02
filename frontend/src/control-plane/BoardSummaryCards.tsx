import type { ReactElement } from 'react';
import { stateFor } from '../state-vocab';
import type { BoardRow } from './boardWork';
import './BoardSummaryCards.css';

export interface BoardSummaryCardsProps {
  readonly active: readonly BoardRow[];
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
 * Every figure comes from a read the Board or the usage strip already makes. */
export function BoardSummaryCards({ active, recent, rulings, spendToday }: BoardSummaryCardsProps): ReactElement {
  const failed = recent.filter((row) => row.state === stateFor('failed')).length;
  const spendText = spendToday === undefined ? undefined : String(spendToday);
  const spendValue = spendText?.match(DOLLARS)?.[0] ?? '—';
  return <ul className="boardCards" aria-label="Overall status">
    <Card label="Working now" value={String(active.length)} />
    <Card label="Needs your ruling" value={rulings === undefined ? '—' : String(rulings)} note={rulings === undefined ? 'Not observed yet' : undefined} attention={(rulings ?? 0) > 0} />
    <Card label="Failed recently" value={String(failed)} attention={failed > 0} />
    <Card label="Spend today" value={spendValue} note={spendText ?? 'Not reported'} />
  </ul>;
}

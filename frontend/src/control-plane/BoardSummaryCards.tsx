import type { ReactElement } from 'react';
import { failedRecentlyCount, type BoardRow } from './boardWork';
import { stateFor } from '../state-vocab';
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
  const agentStepFailed = recent.filter((row) => row.state === stateFor('failed') && row.agentStep === true).length;
  // Same rule as the usage strip's cost (usageStripValues.todayCost, "<face>; <detail>"): a dollar
  // figure, or the word (subscription, unpriced, reading) with its reason as the note; never a dash.
  const spendText = spendToday === undefined ? 'not ready; usage has not been read yet' : String(spendToday);
  const [spendFace = '', ...spendRest] = spendText.split(';').map((part) => part.trim());
  const dollars = spendText.match(DOLLARS)?.[0];
  const spendValue = dollars ?? spendFace;
  // A face that is only the figure ("$0.00; no metered spend today") leaves the note to its reason.
  const spendNote = dollars && spendFace !== dollars ? spendText : spendRest.join('; ') || undefined;
  return <ul className="boardCards" aria-label="Overall status">
    <Card label="Working now" value={running === undefined ? 'reading' : String(running)}
      note={running === undefined ? 'not observed yet: the host\'s running count has not been read' : 'agents mid-turn; background jobs and held runs are listed below'} />
    <Card label="Needs your ruling" value={rulings === undefined ? 'reading' : String(rulings)}
      note={rulings === undefined ? 'not observed yet: holds and parked ceilings have not been read' : undefined} attention={(rulings ?? 0) > 0} />
    <Card label="Failed recently" value={String(failed)} attention={failed > 0}
      note={agentStepFailed > 0 ? `${agentStepFailed} failed agent tool step${agentStepFailed === 1 ? '' : 's'} not counted; see Recent jobs` : undefined} />
    <Card label="Spend today" value={spendValue} note={spendNote} />
  </ul>;
}

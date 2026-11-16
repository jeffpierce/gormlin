import type { ReactElement } from 'react';
import { failedRecentlyCount, type BoardRow } from './boardWork';
import { stateFor } from '../state-vocab';
import './BoardSummaryCards.css';

export interface BoardSummaryCardsProps {
  readonly recent: readonly BoardRow[];
  /** Holds plus parked ceilings waiting on the operator; undefined while either read is unobserved. */
  readonly rulings: number | undefined;
}

function Card({ label, value, note, attention }: { readonly label: string; readonly value: string; readonly note?: string; readonly attention?: boolean }): ReactElement {
  return <li className={`boardCards__card${attention ? ' is-attention' : ''}`}>
    <span className="boardCards__label">{label}</span>
    <strong className="boardCards__value">{value}</strong>
    {note ? <small className="boardCards__note">{note}</small> : null}
  </li>;
}

/** What waits on the operator and what failed recently. Each figure is shown once: working count and spend belong to the top bar and the usage strip. */
export function BoardSummaryCards({ recent, rulings }: BoardSummaryCardsProps): ReactElement {
  const failed = failedRecentlyCount(recent);
  const agentStepFailed = recent.filter((row) => row.state === stateFor('failed') && row.agentStep === true).length;
  return <ul className="boardCards" aria-label="Overall status">
    <Card label="Needs your ruling" value={rulings === undefined ? 'reading' : String(rulings)}
      note={rulings === undefined ? 'not observed yet: holds and parked ceilings have not been read' : undefined} attention={(rulings ?? 0) > 0} />
    <Card label="Failed recently" value={String(failed)} attention={failed > 0}
      note={agentStepFailed > 0 ? `${agentStepFailed} failed agent tool step${agentStepFailed === 1 ? '' : 's'} not counted; see Recent jobs` : undefined} />
  </ul>;
}

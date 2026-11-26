import { useState } from 'react';
import { monthLabel } from './archiveMonths';
import './ArchiveMonthHeader.css';

/**
 * The heading of one month in an archived list, with "Delete this month". The button asks once, inline, then runs
 * onDelete (which deletes each item through its own delete and says what happened, archiveMonths.ts).
 */
export function ArchiveMonthHeader({ month, shown, noun, disabled = false, onDelete }: {
  readonly month: string; readonly shown: number; readonly noun: string; readonly disabled?: boolean;
  readonly onDelete?: (month: string) => Promise<void>;
}) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const label = monthLabel(month);
  const run = async () => {
    setConfirming(false); setBusy(true);
    try { await onDelete?.(month); } finally { setBusy(false); }
  };
  return <div className="archiveMonth__header" role="group" aria-label={label}>
    <h4 className="archiveMonth__title">{label} <small>{shown} shown</small></h4>
    {onDelete && (confirming
      ? <><span>Delete all {noun} from {label} for good?</span>
        <button type="button" className="boardWork__danger target-size" disabled={disabled || busy} onClick={() => void run()} aria-label={`Confirm delete ${label}`}>Delete {label}</button>
        <button type="button" className="target-size" onClick={() => setConfirming(false)}>Keep</button></>
      : <button type="button" className="target-size" disabled={disabled || busy} onClick={() => setConfirming(true)} aria-label={`Delete this month, ${label}`}>{busy ? 'Deleting…' : 'Delete this month'}</button>)}
  </div>;
}

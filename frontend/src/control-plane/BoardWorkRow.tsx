import { useState } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { elapsedText, KIND_LABEL, type BoardRow } from './boardWork';

export interface BoardWorkRowProps {
  readonly row: BoardRow;
  readonly now: number;
  readonly recent?: boolean;
  readonly busy: boolean;
  readonly stopError?: string;
  readonly fileBusy?: boolean;
  readonly fileError?: string;
  readonly onArchive?: (row: BoardRow) => void;
  readonly onDelete?: (row: BoardRow) => void;
  readonly selected: boolean;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly onStop: (row: BoardRow) => void;
  readonly onSelectRun: (runId: string) => void;
}

/** One 44px Board row: glyph, name, state word, current task, progress, elapsed, and the 148px action cell. */
export function BoardWorkRow({ row, now, recent = false, busy, stopError, fileBusy = false, fileError, onArchive, onDelete, selected, onOpenConversation, onStop, onSelectRun }: BoardWorkRowProps) {
  const [confirming, setConfirming] = useState(false);
  const [opening, setOpening] = useState(false);
  const [openError, setOpenError] = useState('');
  const stateText = row.note ? `${row.state.word}: ${row.note}` : row.state.word;
  const label = `${row.name}, ${KIND_LABEL[row.kind]}, ${stateText}`;
  const open = async () => {
    if (!row.conversationId || opening) return;
    setOpening(true); setOpenError('');
    try { await onOpenConversation(row.conversationId); }
    catch (cause) { setOpenError(cause instanceof Error && cause.message ? cause.message : 'The conversation could not be opened.'); }
    finally { setOpening(false); }
  };
  const stopReason = row.stop.kind === 'none' ? row.stop.reason : '';
  const pct = row.progress && row.progress.total > 0 ? Math.round((row.progress.done / row.progress.total) * 100) : 0;
  const elapsed = elapsedText(row.startedAt, row.endedAt, now);
  return <li className={`boardWork__row${selected ? ' boardWork__row--selected' : ''}`} aria-label={label}>
    <div className="boardWork__line">
      <StatusIndicator state={row.state} showWord={false} className="boardWork__glyph" />
      <div className="boardWork__name">
        {row.runId && row.kind === 'dag-run'
          ? <button type="button" className="boardWork__nameLink" onClick={() => onSelectRun(row.runId!)} aria-label={`Show run details for ${row.name}`} aria-pressed={selected}>{row.name}</button>
          : <strong>{row.name}</strong>}
        <small>{KIND_LABEL[row.kind]}</small>
      </div>
      <span className="boardWork__state">{row.state.word}{row.note && <small>{row.note}</small>}</span>
      <span className="boardWork__task" title={row.task}>{row.task}</span>
      <span className="boardWork__progress" aria-label={row.progress ? `Progress ${row.progress.done} of ${row.progress.total}` : 'Progress not reported'}>
        {row.progress ? <><span className="boardWork__track" aria-hidden="true"><span style={{ width: `${pct}%` }} /></span><span>{row.progress.done}/{row.progress.total}</span></> : <span>—</span>}
      </span>
      <span className="boardWork__elapsed" aria-label={`Elapsed ${elapsed}`}>{elapsed}</span>
      <div className="boardWork__actions">
        <button type="button" onClick={() => void open()} disabled={!row.conversationId || opening}
          title={row.conversationId ? undefined : row.noTabReason} aria-label={row.conversationId ? `Open tab for ${row.name}` : `Open tab unavailable for ${row.name}: ${row.noTabReason}`}>{opening ? 'Opening…' : 'Open tab'}</button>
        {!recent && <button type="button" className="boardWork__stop" onClick={() => onStop(row)} disabled={row.stop.kind === 'none' || busy}
          title={stopReason || undefined} aria-label={stopReason ? `Stop unavailable for ${row.name}: ${stopReason}` : `Stop ${row.name}`}>{busy ? 'Stopping…' : 'Stop'}</button>}
      </div>
    </div>
    {recent && row.jobId && onArchive && onDelete && <div className="boardWork__fileActions">
      {confirming
        ? <><span>Delete {row.name} and its log for good?</span>
          <button type="button" className="boardWork__danger" disabled={fileBusy} onClick={() => { setConfirming(false); onDelete(row); }} aria-label={`Confirm delete ${row.name}`}>Delete for good</button>
          <button type="button" onClick={() => setConfirming(false)}>Keep</button></>
        : <><button type="button" disabled={fileBusy} onClick={() => onArchive(row)} aria-label={`Archive ${row.name}`}>{fileBusy ? 'Working�' : 'Archive'}</button>
          <button type="button" disabled={fileBusy} onClick={() => setConfirming(true)} aria-label={`Delete ${row.name}`}>Delete</button></>}
    </div>}
    {(openError || stopError || fileError) && <p className="boardSurface__error" role="alert">{openError || stopError || fileError}</p>}
    {!recent && stopReason && <p className="boardWork__reason">Stop unavailable: {stopReason}</p>}
  </li>;
}

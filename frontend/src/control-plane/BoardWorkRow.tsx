import { useEffect, useId, useRef, useState } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { GoalRuns } from '../goals/GoalRuns';
import { GoalSteps } from '../goals/GoalSteps';
import { BoardSetupReview } from './BoardSetupReview';
import { BoardCutOffRun } from './BoardCutOffRun';
import type { HostClient } from '../bridge/client';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { elapsedText, KIND_LABEL, type BoardRow } from './boardWork';
import type { BoardPendingAction } from './useBoardWork';
import { RowMenuName, useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { boardRowMenu } from './boardRowMenu';
import { copyFromRowMenu } from './rowMenuActions';

export interface BoardWorkRowProps {
  readonly client: HostClient;
  readonly row: BoardRow;
  readonly now: number;
  readonly recent?: boolean;
  readonly pending?: BoardPendingAction;
  readonly stopError?: string;
  readonly fileBusy?: boolean;
  readonly fileError?: string;
  readonly setupStale?: boolean;
  readonly onArchive?: (row: BoardRow) => void;
  readonly onDelete?: (row: BoardRow) => void;
  readonly selected: boolean;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly onStop: (row: BoardRow) => void;
  readonly onSelectRun: (runId: string) => void;
  readonly onGoalAction?: (row: BoardRow, action: 'pause' | 'resume') => void;
  readonly onAcknowledgeSetup?: (job: OllamaSetupJob) => void;
}

/** One 44px Board row: glyph, name, state word, current task, progress, elapsed, and the action cell. */
export function BoardWorkRow({ client, row, now, recent = false, pending, stopError, fileBusy = false, fileError, setupStale = false, onArchive, onDelete, selected, onOpenConversation, onStop, onSelectRun, onGoalAction, onAcknowledgeSetup }: BoardWorkRowProps) {
  const [confirming, setConfirming] = useState(false);
  const confirmDescription = useId();
  const deleteButton = useRef<HTMLButtonElement>(null);
  const confirmButton = useRef<HTMLButtonElement>(null);
  const wasConfirming = useRef(false);
  useEffect(() => {
    if (confirming) confirmButton.current?.focus();
    else if (wasConfirming.current) deleteButton.current?.focus();
    wasConfirming.current = confirming;
  }, [confirming]);
  const [opening, setOpening] = useState(false);
  const [openError, setOpenError] = useState('');
  const stateWord = row.goal?.state === 'active' ? 'active' : row.state.word;
  const stateText = row.note ? `${stateWord}: ${row.note}` : stateWord;
  const label = `${row.name}, ${KIND_LABEL[row.kind]}, ${stateText}`;
  const open = async () => {
    if (!row.conversationId || opening) return;
    setOpening(true); setOpenError('');
    try { await onOpenConversation(row.conversationId); }
    catch (cause) { setOpenError(cause instanceof Error && cause.message ? cause.message : 'The conversation could not be opened.'); }
    finally { setOpening(false); }
  };
  const stopReason = row.stop.kind === 'none' ? row.stop.reason : '';
  const pendingText = pending ? `${pending === 'stop' ? 'Stopping' : pending === 'pause' ? 'Pausing' : 'Resuming'} ${row.name}` : '';
  const pct = row.progress && row.progress.total > 0 ? Math.round((row.progress.done / row.progress.total) * 100) : 0;
  const elapsed = !row.live && !row.endedAt ? '—' : elapsedText(row.startedAt, row.endedAt, now);
  // The row's menu offers its buttons' actions under the buttons' own conditions, plus its ids.
  const menu = useRowMenu({ surface: 'board', kind: row.kind, state: row.state.kind, id: row.runId ?? row.jobId ?? row.key, label: `${KIND_LABEL[row.kind]} actions for ${row.name}` },
    bindRowMenu(boardRowMenu(row, { recent, pending, fileBusy, setupStale, goalActions: Boolean(onGoalAction), fileActions: Boolean(onArchive && onDelete), confirming, opening }), {
      show_run: () => { if (row.runId) onSelectRun(row.runId); }, open_conversation: () => { void open(); },
      pause_goal: () => onGoalAction?.(row, 'pause'), resume_goal: () => onGoalAction?.(row, 'resume'), stop: () => onStop(row),
      archive: () => onArchive?.(row), delete: () => setConfirming(true),
      copy_run_id: () => copyFromRowMenu(row.runId ?? '', 'run ID', 'board'), copy_job_id: () => copyFromRowMenu(row.jobId ?? '', 'job ID', 'board'),
      copy_command: () => copyFromRowMenu(row.task, 'command', 'board') }));
  return <li className={`boardWork__row${recent ? ' boardWork__row--recent' : ''}${selected ? ' boardWork__row--selected' : ''}`} aria-label={label} {...menu.rowProps}>
    <div className="boardWork__line">
      {row.goal
        ? <span className="boardWork__glyph" aria-hidden="true"><StatusIndicator state={row.state} showWord={false} /></span>
        : <StatusIndicator state={row.state} showWord={false} className="boardWork__glyph" />}
      <div className="boardWork__name">
        {row.runId && row.kind === 'dag-run'
          ? <button type="button" className="boardWork__nameLink" onClick={() => onSelectRun(row.runId!)} aria-label={`Show run details for ${row.name}`} aria-pressed={selected} title={KIND_LABEL[row.kind]} {...menu.triggerProps}>{row.name}</button>
          : <RowMenuName menu={menu} label={`Actions for ${row.name}`}><strong title={KIND_LABEL[row.kind]}>{row.name}</strong></RowMenuName>}
      </div>
      <span className="boardWork__state" style={{ color: row.state.textColorToken }} title={row.note ? stateText : undefined} role={row.goal ? 'status' : undefined}>{stateWord}{row.note && <small>{row.note}</small>}</span>
      <span className="boardWork__task" title={row.task}>{row.task}</span>
      <span className="boardWork__progress" {...(row.progress ? { 'aria-label': `Progress ${row.progress.done} of ${row.progress.total}` } : {})}>
        {row.progress ? <><span className="boardWork__track" aria-hidden="true"><span style={{ width: `${pct}%`, background: row.state.colorToken }} /></span><span>{row.progress.done}/{row.progress.total}</span></> : null}
      </span>
      <span className="boardWork__elapsed" aria-label={`Elapsed ${elapsed}`}>{elapsed}</span>
      <div className="boardWork__actions">
        <button type="button" onClick={() => void open()} disabled={!row.conversationId || opening}
          title={row.conversationId ? undefined : row.noTabReason} aria-label={row.conversationId ? `Open tab for ${row.name}` : `Open tab unavailable for ${row.name}: ${row.noTabReason}`}>{opening ? 'Opening…' : 'Open tab'}</button>
        {!recent && row.goal && onGoalAction && (pending === 'pause' || (pending !== 'resume' && row.goal.state === 'active')) && <button type="button" onClick={() => onGoalAction(row, 'pause')} aria-label={pending === 'pause' ? `Pausing goal ${row.name}` : `Pause goal ${row.name}`}>{pending === 'pause' ? 'Pausing…' : 'Pause'}</button>}
        {!recent && row.goal && onGoalAction && (pending === 'resume' || (pending !== 'pause' && ['paused', 'blocked', 'budget_exhausted'].includes(row.goal.state))) && <button type="button" onClick={() => onGoalAction(row, 'resume')} aria-label={pending === 'resume' ? `Resuming goal ${row.name}` : `Resume goal ${row.name}`}>{pending === 'resume' ? 'Resuming…' : 'Resume'}</button>}
        {!recent && <button type="button" className="boardWork__stop" onClick={() => onStop(row)} disabled={row.stop.kind === 'none'}
          title={stopReason || undefined} aria-label={pending === 'stop' ? `Stopping ${row.name}` : stopReason ? `Stop unavailable for ${row.name}: ${stopReason}` : `Stop ${row.name}`}>{pending === 'stop' ? 'Stopping…' : 'Stop'}</button>}
        <span className="gormlin-visually-hidden" role="status" aria-live="polite" aria-atomic="true">{pendingText}</span>
        {/* A job worker has no job file of its own: its run is what is archived or deleted. */}
        {recent && row.kind === 'dag-worker' && row.runId && <button type="button" onClick={() => onSelectRun(row.runId!)} aria-label={`Show the run ${row.name} worked in`}>Show run</button>}
        {recent && row.jobId && onArchive && onDelete && !confirming && <><button type="button" disabled={fileBusy || setupStale} onClick={() => onArchive(row)} aria-label={`Archive ${row.name}`}>{fileBusy ? 'Working…' : 'Archive'}</button>
          <button ref={deleteButton} type="button" disabled={fileBusy || setupStale} onClick={() => setConfirming(true)} aria-label={`Delete ${row.name}`}>Delete</button></>}
      </div>
    </div>
    {recent && row.jobId && confirming && <div className="boardWork__fileActions"><span id={confirmDescription}>{row.kind === 'dag-run' ? <>Delete {row.name} and its log? A record of its actions will be kept to recognize retries. It may include the original task instructions.</> : <>Delete {row.name} and its log for good?</>}</span>
      <button ref={confirmButton} type="button" className="boardWork__danger" disabled={fileBusy || setupStale} onClick={() => { setConfirming(false); onDelete?.(row); }} aria-label={`Confirm delete ${row.name}`} aria-describedby={confirmDescription}>{row.kind === 'dag-run' ? 'Delete run' : 'Delete for good'}</button>
      <button type="button" onClick={() => setConfirming(false)}>Keep</button></div>}
    {row.goal && (row.goal.latestProgress || row.goal.steps.length > 0 || row.goal.runs.length > 0) && <details className="boardWork__goalDetail">
      <summary>Progress, steps and Jobs for {row.name}</summary>
      {row.goal.latestProgress && <p>{row.goal.latestProgress}</p>}
      {row.goal.steps.length > 0 && <GoalSteps steps={row.goal.steps} label={`Steps for ${row.name}`} />}
      <GoalRuns runs={row.goal.runs} runsMore={row.goal.runsMore} onOpenRun={onSelectRun} />
    </details>}
    {row.cutOffRun && <BoardCutOffRun client={client} run={row.cutOffRun} />}
    {row.setupJob && onAcknowledgeSetup && <BoardSetupReview job={row.setupJob} busy={fileBusy} stale={setupStale} onAcknowledge={onAcknowledgeSetup} />}
    {[openError, stopError, fileError].filter(Boolean).map((message, index) => <p className="boardSurface__error" role="alert" key={index}>{message}</p>)}
    {menu.element}
  </li>;
}

import { BoardArchived } from './BoardArchived';
import { BoardWorkRow } from './BoardWorkRow';
import type { BoardRow } from './boardWork';
import type { useBoardWork } from './useBoardWork';
import { useNow } from './useNow';
import './BoardWork.css';

type Work = ReturnType<typeof useBoardWork>;
export interface BoardWorkListsProps {
  readonly work: Work;
  readonly selectedRunId: string;
  readonly detailOpen: boolean;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly onSelectRun: (runId: string) => void;
  /** False while the Board is retained but hidden: the elapsed times stop ticking until it is shown again. */
  readonly active?: boolean;
}

const HEADER = ['', 'AGENT', 'STATE', 'CURRENT TASK', 'PROGRESS', 'ELAPSED', ''];

function Table({ rows, recent, props, now }: { rows: readonly BoardRow[]; recent: boolean; props: BoardWorkListsProps; now: number }) {
  const { work, selectedRunId, detailOpen, onOpenConversation, onSelectRun } = props;
  return <div className="boardWork__table"><div className="boardWork__header" aria-hidden="true">{HEADER.map((text, index) => <span key={index}>{text}</span>)}</div>
    <ul>{rows.map((row) => <BoardWorkRow key={row.key} row={row} now={now} recent={recent} pending={work.busy.get(row.key)} stopError={work.stopErrors[row.key]}
      fileBusy={work.fileBusy.has(row.key)} fileError={work.fileErrors[row.key]} setupStale={Boolean(row.setupJob && !work.setupIsCurrent(row.setupJob))} onArchive={(item) => void work.archive(item)} onDelete={(item) => void work.remove(item)}
      selected={detailOpen && row.runId !== undefined && row.kind === 'dag-run' && row.runId === selectedRunId} onOpenConversation={onOpenConversation} onStop={(item) => void work.stop(item)} onGoalAction={(item, action) => void work.goalAction(item, action)} onAcknowledgeSetup={(job) => void work.acknowledgeSetup(job)} onSelectRun={onSelectRun} />)}</ul></div>;
}

export function BoardWorkLists(props: BoardWorkListsProps) {
  const { work, active = true } = props;
  const now = useNow(active && work.active.length > 0);
  const errors = Object.values(work.errors);
  return <>
    {errors.length > 0 && <div className="boardWork__errors" role="status">{errors.map((message) => <p key={message}>{message}</p>)}</div>}
    {work.errors.setup && <button type="button" disabled={work.setupChecking} onClick={() => void work.checkSetupAgain()} aria-label="Check setup history again">{work.setupChecking ? 'Checking setup history…' : 'Check again'}</button>}
    <section className="boardWork" aria-labelledby="board-active-heading">
      <h3 id="board-active-heading">Active agents {!work.errors.setup && <span className="boardWork__count">{work.active.length}</span>}</h3>
      {work.active.length === 0 ? <p className="boardSurface__empty">{work.loading ? 'Reading active work.' : work.errors.setup ? 'Setup history is unavailable; other active work is shown when available.' : errors.length ? 'No active work was found in the available reads.' : 'Nothing is working right now.'}</p> : <Table rows={work.active} recent={false} props={props} now={now} />}
    </section>
    {Object.entries(work.stopErrors).filter(([key]) => ![...work.active, ...work.recent].some((row) => row.key === key)).map(([key, message]) =>
      <p className="boardSurface__error" role="alert" key={key}>{message}</p>)}
    <section className="boardWork" aria-labelledby="board-recent-heading">
      <h3 id="board-recent-heading">Recent jobs {!work.errors.setup && <span className="boardWork__count">{work.recent.length}</span>}</h3>
      {work.recent.length === 0 ? <p className="boardSurface__empty">{work.loading ? 'Reading recent work.' : work.errors.setup ? 'Setup history is unavailable; other recent jobs are shown when available.' : errors.length ? 'No finished jobs or runs were found in the available reads.' : 'No finished jobs or runs yet.'}</p> : <Table rows={work.recent} recent props={props} now={now} />}
    </section>
    {Object.entries(work.fileErrors).filter(([key]) => !key.startsWith('setup:') && ![...work.active, ...work.recent].some((row) => row.key === key)).map(([key, message]) =>
      <p className="boardSurface__error" role="alert" key={key}>{message} <button type="button" disabled={work.fileBusy.has(key)} onClick={() => work.retryFile(key)}>Retry</button></p>)}
    <BoardArchived archived={work.archived} onOpenConversation={props.onOpenConversation} setupJobs={work.setupJobs} setupIsCurrent={work.setupIsCurrent} setupBusy={work.fileBusy} setupErrors={work.fileErrors} onAcknowledgeSetup={(job) => void work.acknowledgeSetup(job)} />
  </>;
}

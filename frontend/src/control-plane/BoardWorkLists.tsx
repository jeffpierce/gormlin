import { BoardArchived } from './BoardArchived';
import { BoardRecentMore } from './BoardRecentMore';
import { BoardWorkRow } from './BoardWorkRow';
import type { HostClient } from '../bridge/client';
import type { BoardRow } from './boardWork';
import type { useBoardWork } from './useBoardWork';
import { useNow } from './useNow';
import './BoardWork.css';

type Work = ReturnType<typeof useBoardWork>;
export interface BoardWorkListsProps {
  readonly client: HostClient;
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
  const { client, work, selectedRunId, detailOpen, onOpenConversation, onSelectRun } = props;
  return <div className="boardWork__table"><div className="boardWork__header" aria-hidden="true">{HEADER.map((text, index) => <span key={index}>{text}</span>)}</div>
    <ul>{rows.map((row) => <BoardWorkRow key={row.key} client={client} row={row} now={now} recent={recent} pending={work.busy.get(row.key)} stopError={work.stopErrors[row.key]}
      fileBusy={work.fileBusy.has(row.key)} fileError={work.fileErrors[row.key]} setupStale={Boolean(row.setupJob && !work.setupIsCurrent(row.setupJob))} onArchive={(item) => void work.archive(item)} onDelete={(item) => void work.remove(item)}
      selected={detailOpen && row.runId !== undefined && row.kind === 'dag-run' && row.runId === selectedRunId} onOpenConversation={onOpenConversation} onStop={(item) => void work.stop(item)} onGoalAction={(item, action) => void work.goalAction(item, action)} onAcknowledgeSetup={(job) => void work.acknowledgeSetup(job)} onSelectRun={onSelectRun} />)}</ul></div>;
}

export function BoardWorkLists(props: BoardWorkListsProps) {
  const { work, active = true } = props;
  const now = useNow(active && work.active.length > 0);
  // A list with nothing in it is not drawn; a source that failed to read is logged, and its last good rows stay.
  return <>
    {work.active.length > 0 && <section className="boardWork" aria-labelledby="board-active-heading">
      <h3 id="board-active-heading">Active agents <span className="boardWork__count">{work.active.length}</span></h3>
      <Table rows={work.active} recent={false} props={props} now={now} />
    </section>}
    {Object.entries(work.stopErrors).filter(([key]) => ![...work.active, ...work.recent].some((row) => row.key === key)).map(([key, message]) =>
      <p className="boardSurface__error" role="alert" key={key}>{message}</p>)}
    {work.recent.length > 0 && <section className="boardWork" aria-labelledby="board-recent-heading">
      <h3 id="board-recent-heading">Recent jobs <span className="boardWork__count">{work.recent.length}</span></h3>
      <Table rows={work.recent} recent props={props} now={now} />
      <BoardRecentMore recent={work.recentMore} />
    </section>}
    {Object.entries(work.fileErrors).filter(([key]) => !key.startsWith('setup:') && ![...work.active, ...work.recent].some((row) => row.key === key)).map(([key, message]) =>
      <p className="boardSurface__error" role="alert" key={key}>{message} <button type="button" disabled={work.fileBusy.has(key)} onClick={() => work.retryFile(key)}>Retry</button></p>)}
    {work.rosterLoading && <p className="boardWork__note" role="status">{work.rosterLoading}</p>}
    {work.setupReading && <p className="boardWork__note" role="status">Reading setup history…</p>}
    <BoardArchived archived={work.archived} onOpenConversation={props.onOpenConversation} setupJobs={work.setupJobs} setupIsCurrent={work.setupIsCurrent} />
  </>;
}

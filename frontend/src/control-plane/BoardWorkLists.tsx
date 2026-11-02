import { useEffect, useState } from 'react';
import { BoardArchived } from './BoardArchived';
import { BoardWorkRow } from './BoardWorkRow';
import type { BoardRow } from './boardWork';
import type { useBoardWork } from './useBoardWork';
import './BoardWork.css';

type Work = ReturnType<typeof useBoardWork>;
export interface BoardWorkListsProps {
  readonly work: Work;
  readonly selectedRunId: string;
  readonly detailOpen: boolean;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly onSelectRun: (runId: string) => void;
}

const HEADER = ['', 'AGENT', 'STATE', 'CURRENT TASK', 'PROGRESS', 'ELAPSED', ''];

function useNow(live: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { if (!live) return undefined; const timer = window.setInterval(() => setNow(Date.now()), 1000); return () => window.clearInterval(timer); }, [live]);
  return now;
}

function Table({ rows, recent, props, now }: { rows: readonly BoardRow[]; recent: boolean; props: BoardWorkListsProps; now: number }) {
  const { work, selectedRunId, detailOpen, onOpenConversation, onSelectRun } = props;
  return <div className="boardWork__table"><div className="boardWork__header" aria-hidden="true">{HEADER.map((text, index) => <span key={index}>{text}</span>)}</div>
    <ul>{rows.map((row) => <BoardWorkRow key={row.key} row={row} now={now} recent={recent} busy={work.busy.has(row.key)} stopError={work.stopErrors[row.key]}
      fileBusy={work.fileBusy.has(row.key)} fileError={work.fileErrors[row.key]} onArchive={(item) => void work.archive(item)} onDelete={(item) => void work.remove(item)}
      selected={detailOpen && row.runId !== undefined && row.kind === 'dag-run' && row.runId === selectedRunId} onOpenConversation={onOpenConversation} onStop={(item) => void work.stop(item)} onGoalAction={(item, action) => void work.goalAction(item, action)} onSelectRun={onSelectRun} />)}</ul></div>;
}

export function BoardWorkLists(props: BoardWorkListsProps) {
  const { work } = props;
  const now = useNow(work.active.length > 0);
  const errors = Object.values(work.errors);
  return <>
    {errors.length > 0 && <div className="boardWork__errors" role="status">{errors.map((message) => <p key={message}>{message}</p>)}</div>}
    <section className="boardWork" aria-labelledby="board-active-heading">
      <h3 id="board-active-heading">Active agents <span className="boardWork__count">{work.active.length}</span></h3>
      {work.active.length === 0 ? <p className="boardSurface__empty">Nothing is working right now.</p> : <Table rows={work.active} recent={false} props={props} now={now} />}
    </section>
    <section className="boardWork" aria-labelledby="board-recent-heading">
      <h3 id="board-recent-heading">Recent jobs <span className="boardWork__count">{work.recent.length}</span></h3>
      {work.recent.length === 0 ? <p className="boardSurface__empty">No finished jobs or runs yet.</p> : <Table rows={work.recent} recent props={props} now={now} />}
    </section>
    <BoardArchived archived={work.archived} />
  </>;
}

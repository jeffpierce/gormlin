import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGRunSummary, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { interruptedRetryText, stuckRunText } from './stuckRunText';
import { attemptRetryable, isLocalAbandonment, taskControlCommand } from './taskControls';
import { controlPlaneError } from './useControlPlane';
import { ReviewHoldPanel } from '../dag/ReviewHoldPanel';
import { RowMenuName, useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { runRowMenu } from './runRowMenu';
import { copyFromRowMenu } from './rowMenuActions';
import { readFailureCause, reportBoardReadFailure, reportBoardReadRecovered } from './boardReadFailure';
import '../dag/dag.css';

export interface StuckRunCardsProps {
  readonly client: HostClient;
  /** Held runs with no open worker question: the runs the host badge counts that no hold card covers. A run whose Stop is recorded is never held. */
  readonly runs: readonly DAGRunSummary[];
  readonly onOpenRun: (runId: string) => void;
  readonly onStopRun: (run: DAGRunSummary) => void;
  readonly stopping: (runId: string) => boolean;
  readonly stopError: (runId: string) => string | undefined;
}

/** One read of the run's tasks per run revision, so the card follows the run without a poll of its own. */
export function useRunTasks(client: HostClient, run: DAGRunSummary): { readonly tasks: readonly DAGTaskSnapshot[] | undefined } {
  const [tasks, setTasks] = useState<readonly DAGTaskSnapshot[]>();
  useEffect(() => {
    let current = true;
    // A failed read keeps what the card showed and is logged once per cause; the next run revision reads again.
    client.queryDAG({ run_id: run.run_id, limit: 1, hold_limit: 1 })
      .then((snapshot) => { if (current) { setTasks(snapshot.run?.tasks); reportBoardReadRecovered('stuck_run_tasks'); } })
      .catch((cause) => { if (current) reportBoardReadFailure('stuck_run_tasks', readFailureCause(cause)); });
    return () => { current = false; };
  }, [client, run.run_id, run.revision]);
  return { tasks };
}

/** Retry of a cut-off run: one click starts every interrupted task of the run again, in turn; the first refusal stops it and is shown in the host's words. */
export function useRetryInterrupted(client: HostClient, runId: string) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | undefined>(undefined);
  const retry = async (cut: readonly DAGTaskSnapshot[]) => {
    setBusy(true); setError(undefined);
    try {
      for (const task of cut) await client.controlDAG(taskControlCommand(runId, task.task_id, 'retry'));
    } catch (cause) { setError(controlPlaneError(cause)); }
    finally { setBusy(false); }
  };
  return { busy, error, retry };
}

/** The run's interrupted tasks that a Retry can start again. */
export const cutOffTasks = (tasks: readonly DAGTaskSnapshot[] | undefined): readonly DAGTaskSnapshot[] => tasks?.filter((task) => {
  const current = task.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
  return task.state === 'interrupted' && attemptRetryable(task, current) && !isLocalAbandonment(current);
}) ?? [];

/** Why the run stopped or waits, from its tasks. */
export const stoppedText = (tasks: readonly DAGTaskSnapshot[], retry: { readonly text: string } | undefined): string =>
  retry && !tasks.some((task) => task.state === 'failed' || task.state === 'cancelled') ? retry.text : stuckRunText(tasks);

function StuckRunCard({ client, run, onOpenRun, onStopRun, stopping, error }: { readonly client: HostClient; readonly run: DAGRunSummary; readonly onOpenRun: (runId: string) => void; readonly onStopRun: (run: DAGRunSummary) => void; readonly stopping: boolean; readonly error?: string }): ReactElement {
  const { tasks } = useRunTasks(client, run);
  const retrying = useRetryInterrupted(client, run.run_id);
  const cut = cutOffTasks(tasks);
  const retry = interruptedRetryText(cut);
  // Until the run's tasks are read the card says only that the run waits on the person; how the read went is not shown.
  const why = tasks ? stoppedText(tasks, retry) : undefined;
  const name = run.title || run.run_id;
  // The card's menu: its Open run and Stop run buttons under their own conditions, and the run's id.
  const menu = useRowMenu({ surface: 'board', kind: 'stuck_run', state: run.state, id: run.run_id, label: `Run actions for ${name}` },
    bindRowMenu(runRowMenu({ runId: run.run_id, open: false, canStop: true }), {
      open_run: () => onOpenRun(run.run_id), open_parent: () => undefined, stop_run: () => onStopRun(run),
      copy_run_id: () => copyFromRowMenu(run.run_id, 'run ID', 'board') }));
  return <article className="dagHolds__card" aria-label={`Stuck run: ${name}`} {...menu.rowProps}>
    <div className="dagRuns__taskHeading"><RowMenuName menu={menu} label={`Actions for ${name}`}><strong>{name}</strong></RowMenuName><span>Waiting on you</span></div>
    {tasks?.filter((task) => task.review_hold).map((task) => <ReviewHoldPanel key={task.task_id} client={client} runId={run.run_id} task={task} className="dagRuns__ids" surface="board" />)}
    {!tasks?.some((task) => task.review_hold) && why && <p>{why}</p>}
    {error && <p className="dagRuns__error" role="alert"><CodedMessage text={error} /></p>}
    {retrying.error && <p className="dagRuns__error" role="alert"><CodedMessage text={retrying.error} /></p>}
    <div className="dagRuns__actions">
      <button type="button" onClick={() => onOpenRun(run.run_id)}>Open run</button>
      {retry && <button type="button" onClick={() => { void retrying.retry(cut); }} disabled={retrying.busy}>{retrying.busy ? 'Retrying…' : retry.label}</button>}
      {/* A held run is not over, so its card always has a Stop. Pressing it again is fine: the host answers already_stopping. */}
      <button type="button" onClick={() => onStopRun(run)}>{stopping ? 'Stopping…' : run.stop_requested ? 'Stopping' : 'Stop run'}</button>
    </div>
    {menu.element}
  </article>;
}

export function StuckRunCards({ client, runs, onOpenRun, onStopRun, stopping, stopError }: StuckRunCardsProps): ReactElement | null {
  if (runs.length === 0) return null;
  return <div aria-label="Stuck runs">{runs.map((run) => <StuckRunCard key={run.run_id} client={client} run={run} onOpenRun={onOpenRun} onStopRun={onStopRun} stopping={stopping(run.run_id)} error={stopError(run.run_id)} />)}</div>;
}

import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { DAGJobsArtifacts } from './DAGJobsArtifacts';
import { RunArtifactPreview } from './RunArtifactPreview';
import { ArtifactCommandFailures } from './DAGJobsArtifactsEvidence';
import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';
import type { DAGRunSnapshot, DAGRunSummariesPage, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import type { ControlPlane } from './useControlPlane';
import { DAGJobsGraph } from './DAGJobsGraph';
import { CodedMessage } from '../shell/CodedMessage';
import { JobGoalTag } from '../jobs/JobGoalTag';
import { DAGJobsTaskDetails } from './DAGJobsTaskDetails';
import { DAGJobsRunList } from './DAGJobsRunList';
import { DAGJobsTally } from './DAGJobsTally';
import { DAGJobsTaskTable } from './DAGJobsTaskTable';
import { ageText, dateText, indicator, isActiveHold, runStateLabel, stateTone, type RunFilter } from './DAGJobsShared';
import type { DAGTaskActions } from './useDAGTaskActions';
import { hasQueuedRetry } from './taskControls';
import { MINUTE_MS, useNow } from './useNow';
import { Modal } from '../primitives/modal';
import { taskMenuItems, type TaskMenuContext, type TaskRowOpen } from './taskMenuItems';
import './DAGJobs.css';

const terminal = new Set(['completed', 'failed', 'cancelled']);
export interface DAGJobsSurfaceProps { readonly plane: ControlPlane; readonly client: HostClient; readonly taskActions: DAGTaskActions; readonly artifacts: DAGJobsArtifactsController; readonly onOpenConversation: (id: string) => Promise<void>; readonly onOpenBoard: () => void; /** Accepted from the caller; the empty Jobs surface draws no button (a run is asked for in the chat). */ readonly onAskPrime?: () => void; readonly active?: boolean }

export function DAGJobsSurface({ plane, client, taskActions, artifacts, onOpenConversation, onOpenBoard, active = true }: DAGJobsSurfaceProps) {
  const [filter, setFilter] = useState<RunFilter>('all');
  const [view, setView] = useState<'graph' | 'table'>('graph');
  const [compact, setCompact] = useState(false);
  const root = useRef<HTMLElement>(null);
  useEffect(() => {
    const element = root.current;
    if (!element || typeof ResizeObserver === 'undefined') return;
    const measure = () => { if (element.clientWidth > 0) setCompact(window.innerWidth < 1600); };
    const observer = new ResizeObserver(measure);
    observer.observe(element); window.addEventListener('resize', measure); measure(); return () => { observer.disconnect(); window.removeEventListener('resize', measure); };
  }, []);
  useEffect(() => { setView(compact ? 'table' : 'graph'); }, [compact]);
  const snapshot = plane.snapshot;
  const run = snapshot?.run?.run_id === plane.selectedRunId ? snapshot.run : undefined;
  const task = run?.tasks.find((item) => item.task_id === plane.selectedTaskId);
  // Stop is withheld only for a run that is over: not for a failed read, a Stop already sent or one waiting for its reply.
  const stopDisabled = !run || terminal.has(run.state);
  return <section className="dagJobs" aria-label="Jobs" ref={root}>
    <div className="dagJobs__body">
      <DAGJobsRunList plane={plane} filter={filter} onFilter={setFilter} canStopSelected={!stopDisabled} onOpenConversation={onOpenConversation} />
      <main className="dagJobs__main">{plane.error && <p className="dagJobs__empty" role="status">{run ? 'Showing the last details for this run. ' : 'The selected run is unavailable. '}<CodedMessage text={plane.error} /> <button type="button" onClick={() => void plane.refresh()}>Refresh selected run</button></p>}{!run ? <EmptyPane page={plane.runPage.page} selectedRunId={plane.selectedRunId} error={plane.error} /> : <RunView active={active} artifacts={artifacts} client={client} plane={plane} taskActions={taskActions} run={run} task={task} stopDisabled={stopDisabled} view={view} onView={setView} compact={compact} onOpenConversation={onOpenConversation} onOpenBoard={onOpenBoard} />}</main></div>
  </section>;
}

/** The main pane with no run selected: one line asking to pick a run. With no runs the run list's one line says so; before the first read, nothing. */
function EmptyPane({ page, selectedRunId, error }: { readonly page?: DAGRunSummariesPage; readonly selectedRunId: string; readonly error: string | null }) {
  if (error) return null;
  if (selectedRunId) return <p className="dagJobs__empty" role="status">Reading the selected run…</p>;
  if (!page || page.runs.length === 0) return null;
  return <p className="dagJobs__empty">Select a run to inspect its tasks.</p>;
}

/** "started 5m ago": the age is shown in whole minutes, so it ticks once a minute while the run is live. */
function RunStarted({ createdAt, live }: { readonly createdAt: string; readonly live: boolean }) {
  const now = useNow(live, MINUTE_MS);
  const age = ageText(createdAt, now);
  if (age === 'time not observed') return null;
  const text = age === 'now' ? 'started just now' : `started ${age} ago`;
  return <span className="dagJobs__started" title={`Started ${dateText(createdAt)}`}>{text}</span>;
}

/** The run's artifacts once a read returned them; before that nothing is drawn. A failed read is not drawn: it is
 * reported once per cause, and the list is read again on the next pushed change or window focus. */
function RunArtifacts({ artifacts, runId, client }: { readonly artifacts: DAGJobsArtifactsController; readonly runId: string; readonly client: HostClient }) {
  const readError = artifacts.error;
  const hadList = artifacts.model !== undefined;
  useEffect(() => {
    if (readError && artifacts.errorLifecycle !== 'host_shutdown') reportActiveUIEvent({ level: 'warn', event: 'jobs.artifacts.read_failed', surface: 'jobs',
      cause: readError, fields: { run_id: runId, earlier_list_shown: hadList } });
  }, [artifacts.errorLifecycle, readError, runId]);
  const failed = artifacts.commands.some((record) => record.kind !== 'capture' && record.error !== '');
  const failures = failed ? <div className="dagJobs__artifacts"><ArtifactCommandFailures artifacts={artifacts} kinds={['open', 'revert']} /></div> : null;
  if (!artifacts.model) return failures;
  return <><DAGJobsArtifacts model={artifacts.model} canReviewAll={artifacts.canReviewAll} reviewAllPending={artifacts.reviewAllPending} reviewAllError={artifacts.reviewAllError} onReviewAll={artifacts.reviewAll} onDiff={artifacts.onDiff} onOpen={artifacts.onOpen} onRevert={artifacts.onRevert} reverting={artifacts.reverting} />{artifacts.preview && <RunArtifactPreview key={artifacts.preview.command.command_id} client={client} preview={artifacts.preview} onClose={artifacts.closePreview} />}{failures}</>;
}

function RunView({ active, artifacts, client, plane, taskActions, run, task, stopDisabled, view, onView, compact, onOpenConversation, onOpenBoard }: { readonly active: boolean; readonly artifacts: DAGJobsArtifactsController; readonly client: HostClient; readonly plane: ControlPlane; readonly taskActions: DAGTaskActions; readonly run: DAGRunSnapshot; readonly task?: DAGTaskSnapshot; readonly stopDisabled: boolean; readonly view: 'graph' | 'table'; readonly onView: (view: 'graph' | 'table') => void; readonly compact: boolean; readonly onOpenConversation: (id: string) => Promise<void>; readonly onOpenBoard: () => void }) {
  const progress = run.progress;
  const completion = progress && progress.total > 0 ? Math.round((progress.completed / progress.total) * 100) : 0;
  const [graphOpen, setGraphOpen] = useState(false);
  const graphTrigger = useRef<HTMLButtonElement>(null);
  const agents = plane.snapshot?.agents ?? [];
  // A task's menu reveals the task before an action whose outcome shows in its details: the table holds them.
  const revealTask = (taskId: string) => { plane.selectTask(taskId); if (compact && view === 'graph') onView('table'); if (graphOpen) setGraphOpen(false); };
  const menuContext: TaskMenuContext = { run, holds: plane.snapshot?.holds ?? [], selectedTaskId: plane.selectedTaskId, taskActions, onSelectTask: plane.selectTask,
    onOpenBoard, onOpenConversation, reviewProposal: artifacts.reviewProposal, revealTask };
  const menuFor = (item: DAGTaskSnapshot, row?: TaskRowOpen) => taskMenuItems(menuContext, item, row);
  const details = task && <DAGJobsTaskDetails client={client} run={run} task={task} agents={agents} taskActions={taskActions} hasHold={task.current_attempt_id !== undefined && plane.snapshot?.holds.some((hold) => hold.run_id === run.run_id && hold.task_id === task.task_id && hold.attempt_id === task.current_attempt_id && isActiveHold(hold.state)) === true} onOpenConversation={onOpenConversation} onOpenBoard={onOpenBoard} onSelectTask={plane.selectTask} />;
  return <div className="dagJobs__run"><header className="dagJobs__runHeader"><div className="dagJobs__runTitle" data-tone={stateTone(run.state)}><StatusIndicator state={indicator(run.state)} showWord={false} /><h3>{run.title || 'Untitled run'}</h3><b>{runStateLabel(run.state)}</b></div><div className="dagJobs__actions"><RunStarted createdAt={run.created_at} live={!terminal.has(run.state)} />{/* A finished run has nothing to stop; its state label says why there is no Stop. */}{!terminal.has(run.state) && <button type="button" className="target-size dagJobs__stop" disabled={stopDisabled} onClick={plane.stopRun}>{plane.stopPending ? 'Stopping…' : run.stop_requested && !run.tasks.some(hasQueuedRetry) ? 'Stopping' : 'Stop DAG'}</button>}</div><div className="dagJobs__progress">{progress && progress.total > 0 ? <span className="dagJobs__progressBar"><i style={{ width: `${completion}%` }} /></span> : <span className="dagJobs__progressBar" aria-hidden="true" />}{progress && progress.total > 0 && <strong>{`${progress.completed}/${progress.total}`}</strong>}<DAGJobsTally progress={progress} /><div className="dagJobs__viewToggle" aria-label="Jobs presentation"><button type="button" className="target-size" aria-pressed={view === 'graph'} disabled={!run} onClick={() => onView('graph')}>Graph</button><button type="button" className="target-size" aria-pressed={view === 'table'} disabled={!run} onClick={() => onView('table')}>Table</button></div></div></header>
    <div className="dagJobs__graphTable"><div className={view === 'graph' ? '' : 'dagJobs__viewHidden'}><DAGJobsGraph run={run} agents={agents} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} menuFor={menuFor} /></div><div className={view === 'table' || !compact ? '' : 'dagJobs__viewHidden'}><DAGJobsTaskTable client={client} active={active && (view === 'table' || !compact)} run={run} agents={agents} holds={plane.snapshot?.holds ?? []} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} onOpenBoard={onOpenBoard} onOpenConversation={onOpenConversation} search="" details={details} menuFor={menuFor} /></div></div>
    {compact && <button ref={graphTrigger} type="button" className="dagJobs__openGraph" onClick={() => setGraphOpen(true)}>Open graph full screen</button>}
    {compact && <Modal className="dagJobs__graphModal" open={graphOpen} onClose={() => setGraphOpen(false)} title={`${run.title || 'Untitled run'} · dependency graph`} returnFocusRef={graphTrigger}><DAGJobsGraph run={run} agents={agents} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} menuFor={menuFor} /></Modal>}
    <RunArtifacts artifacts={artifacts} runId={run.run_id} client={client} />
    <div className="dagJobs__goalTag"><JobGoalTag client={client} jobId={run.run_id} running={!terminal.has(run.state) && run.state !== 'interrupted'} /></div>
  </div>;
}

export default DAGJobsSurface;

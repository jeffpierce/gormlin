import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { CodedMessage } from '../shell/CodedMessage';
import { DAGJobsArtifacts } from './DAGJobsArtifacts';
import { ArtifactCommandFailures } from './DAGJobsArtifactsEvidence';
import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';
import type { DAGRunSnapshot, DAGSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import type { ControlPlane } from './useControlPlane';
import { DAGJobsGraph } from './DAGJobsGraph';
import { JobGoalTag } from '../jobs/JobGoalTag';
import { DAGJobsTaskDetails } from './DAGJobsTaskDetails';
import { DAGJobsRunList } from './DAGJobsRunList';
import { DAGJobsTally } from './DAGJobsTally';
import { DAGJobsTaskTable } from './DAGJobsTaskTable';
import { ageText, dateText, indicator, isActiveHold, runStateLabel, shortId, stateTone, type RunFilter } from './DAGJobsShared';
import type { DAGTaskActions } from './useDAGTaskActions';
import { MINUTE_MS, useNow } from './useNow';
import { Modal } from '../primitives/modal';
import { taskMenuItems, type TaskMenuContext, type TaskRowOpen } from './taskMenuItems';
import './DAGJobs.css';

const terminal = new Set(['completed', 'failed', 'cancelled']);
export interface DAGJobsSurfaceProps { readonly plane: ControlPlane; readonly client: HostClient; readonly taskActions: DAGTaskActions; readonly artifacts: DAGJobsArtifactsController; readonly onOpenConversation: (id: string) => Promise<void>; readonly onOpenBoard: () => void; /** Asks the parent agent to plan a run; the empty state's button is disabled without it. */ readonly onAskPrime?: () => void; readonly active?: boolean }

export function DAGJobsSurface({ plane, client, taskActions, artifacts, onOpenConversation, onOpenBoard, onAskPrime, active = true }: DAGJobsSurfaceProps) {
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
  const run = snapshot?.run;
  const task = run?.tasks.find((item) => item.task_id === plane.selectedTaskId);
  const stopDisabled = plane.stopPending || plane.unansweredStop !== null || plane.error !== null || !run || run.stop_requested !== false || terminal.has(run?.state ?? '');
  return <section className="dagJobs" aria-label="Jobs" ref={root}>
    <div className="dagJobs__body">
      <DAGJobsRunList plane={plane} filter={filter} onFilter={setFilter} canStopSelected={!stopDisabled} onOpenConversation={onOpenConversation} />
      <main className="dagJobs__main">{!run ? <EmptyPane snapshot={snapshot} onAskPrime={onAskPrime} /> : <RunView active={active} artifacts={artifacts} client={client} plane={plane} taskActions={taskActions} run={run} task={task} stopDisabled={stopDisabled} stale={plane.error !== null} view={view} onView={setView} compact={compact} onOpenConversation={onOpenConversation} onOpenBoard={onOpenBoard} />}</main></div>
  </section>;
}

/** What the main pane shows while no run is selected: the designed empty state for a host with no runs, or a prompt to pick one. */
function EmptyPane({ snapshot, onAskPrime }: { readonly snapshot: DAGSnapshot | null; readonly onAskPrime?: () => void }) {
  if (!snapshot) return <p className="dagJobs__empty">Run details are not observed yet.</p>;
  if (snapshot.runs.length > 0) return <p className="dagJobs__empty">Select a run to inspect its tasks.</p>;
  return <section className="dagJobs__emptyState" aria-label="No job runs">
    <span className="dagJobs__emptyTile" aria-hidden="true"><svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round"><rect x="2" y="2" width="5" height="5" rx="1" /><rect x="11" y="2" width="5" height="5" rx="1" /><rect x="6.5" y="11" width="5" height="5" rx="1" /><path d="M7 4.5h4M4.5 7v2.5h4.5M13.5 7v2.5H9" /></svg></span>
    <h3>No DAGs have run yet</h3>
    <p>Ask an agent to plan work and dispatch it. Runs appear here with their tasks, holds and artifacts.</p>
    <button type="button" className="dagJobs__askPrime" disabled={!onAskPrime} onClick={onAskPrime}>Ask prime to plan a run</button>
  </section>;
}

/** "started 5m ago": the age is shown in whole minutes, so it ticks once a minute while the run is live. */
function RunStarted({ createdAt, live }: { readonly createdAt: string; readonly live: boolean }) {
  const now = useNow(live, MINUTE_MS);
  const age = ageText(createdAt, now);
  const text = age === 'now' ? 'started just now' : age === 'time not observed' ? 'started time not observed' : `started ${age} ago`;
  return <span className="dagJobs__started" title={`Started ${dateText(createdAt)}`}>{text}</span>;
}

/** The run's artifacts; while none were read yet, the read's state and a Refresh instead of a bare heading. */
function RunArtifacts({ artifacts }: { readonly artifacts: DAGJobsArtifactsController }) {
  const failed = artifacts.commands.some((record) => record.kind !== 'capture' && record.error !== '');
  const failures = failed ? <div className="dagJobs__artifacts"><ArtifactCommandFailures artifacts={artifacts} kinds={['open', 'revert']} /></div> : null;
  if (artifacts.model) return <>{artifacts.error && <div className="dagJobs__artifacts"><p className="dagJobs__error" role="alert">Artifact refresh failed; the list below is from an earlier read. <CodedMessage text={artifacts.error} /></p><div className="dagJobs__actions"><button type="button" className="target-size" disabled={artifacts.loading} onClick={artifacts.refresh}>Refresh artifacts</button></div></div>}<DAGJobsArtifacts model={artifacts.model} canReviewAll={artifacts.canReviewAll} reviewAllUnavailable={artifacts.reviewAllUnavailable} reviewAllPending={artifacts.reviewAllPending} reviewAllError={artifacts.reviewAllError} onReviewAll={artifacts.reviewAll} onDiff={artifacts.onDiff} onOpen={artifacts.onOpen} onRevert={artifacts.onRevert} reverting={artifacts.reverting} />{failures}</>;
  return <section className="dagJobs__artifacts" aria-label="Run artifacts"><div className="dagJobs__artifactsHeader"><h3>ARTIFACTS</h3></div>
    {artifacts.error ? <p className="dagJobs__error" role="alert">Artifact read failed. <CodedMessage text={artifacts.error} /></p> : <p className="dagJobs__muted">{artifacts.loading ? 'Reading this run’s artifacts…' : 'Artifacts have not been read yet.'}</p>}
    <div className="dagJobs__actions"><button type="button" disabled={artifacts.loading} onClick={artifacts.refresh}>Refresh artifacts</button></div>
  </section>;
}

function RunView({ active, artifacts, client, plane, taskActions, run, task, stopDisabled, stale, view, onView, compact, onOpenConversation, onOpenBoard }: { readonly active: boolean; readonly artifacts: DAGJobsArtifactsController; readonly client: HostClient; readonly plane: ControlPlane; readonly taskActions: DAGTaskActions; readonly run: DAGRunSnapshot; readonly task?: DAGTaskSnapshot; readonly stopDisabled: boolean; readonly stale: boolean; readonly view: 'graph' | 'table'; readonly onView: (view: 'graph' | 'table') => void; readonly compact: boolean; readonly onOpenConversation: (id: string) => Promise<void>; readonly onOpenBoard: () => void }) {
  const progress = run.progress;
  const completion = progress && progress.total > 0 ? Math.round((progress.completed / progress.total) * 100) : 0;
  const [graphOpen, setGraphOpen] = useState(false);
  const graphTrigger = useRef<HTMLButtonElement>(null);
  const agents = plane.snapshot?.agents ?? [];
  // A task's menu reveals the task before an action whose outcome shows in its details: the table holds them.
  const revealTask = (taskId: string) => { plane.selectTask(taskId); if (compact && view === 'graph') onView('table'); if (graphOpen) setGraphOpen(false); };
  const menuContext: TaskMenuContext = { run, holds: plane.snapshot?.holds ?? [], selectedTaskId: plane.selectedTaskId, taskActions, stale, onSelectTask: plane.selectTask,
    onOpenBoard, onOpenConversation, reviewProposal: artifacts.reviewProposal, revealTask };
  const menuFor = (item: DAGTaskSnapshot, row?: TaskRowOpen) => taskMenuItems(menuContext, item, row);
  const details = task && <DAGJobsTaskDetails client={client} run={run} task={task} agents={agents} taskActions={taskActions} stale={stale} stopRequested={run.stop_requested === true} hasHold={task.current_attempt_id !== undefined && plane.snapshot?.holds.some((hold) => hold.run_id === run.run_id && hold.task_id === task.task_id && hold.attempt_id === task.current_attempt_id && isActiveHold(hold.state)) === true} onOpenConversation={onOpenConversation} onOpenBoard={onOpenBoard} onSelectTask={plane.selectTask} />;
  return <div className="dagJobs__run"><header className="dagJobs__runHeader"><div className="dagJobs__runTitle" data-tone={stateTone(run.state)}><StatusIndicator state={indicator(run.state)} showWord={false} /><h3>{run.title || 'Untitled run'}</h3><b>{runStateLabel(run.state)}</b><span className="dagJobs__runId">{shortId(run.run_id)}</span></div><div className="dagJobs__actions"><RunStarted createdAt={run.created_at} live={!terminal.has(run.state)} />{/* A finished run has nothing to stop; its state label says why there is no Stop. */}{!terminal.has(run.state) && <button type="button" className="target-size dagJobs__stop" disabled={stopDisabled} onClick={plane.stopRun}>{plane.stopPending ? 'Stopping…' : run.stop_requested ? 'Stop requested' : 'Stop DAG'}</button>}</div><div className="dagJobs__progress">{progress && progress.total > 0 ? <span className="dagJobs__progressBar"><i style={{ width: `${completion}%` }} /></span> : <span className="dagJobs__progressBar" aria-hidden="true" />}<strong>{progress ? `${progress.completed}/${progress.total}` : 'no task counts'}</strong><DAGJobsTally progress={progress} /><div className="dagJobs__viewToggle" aria-label="Jobs presentation"><button type="button" className="target-size" aria-pressed={view === 'graph'} disabled={!run} onClick={() => onView('graph')}>Graph</button><button type="button" className="target-size" aria-pressed={view === 'table'} disabled={!run} onClick={() => onView('table')}>Table</button></div></div></header>
    <div className="dagJobs__graphTable"><div className={view === 'graph' ? '' : 'dagJobs__viewHidden'}><DAGJobsGraph run={run} agents={agents} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} live={!stale && !terminal.has(run.state)} menuFor={menuFor} /></div><div className={view === 'table' || !compact ? '' : 'dagJobs__viewHidden'}><DAGJobsTaskTable client={client} active={active && (view === 'table' || !compact)} run={run} agents={agents} holds={plane.snapshot?.holds ?? []} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} onOpenBoard={onOpenBoard} onOpenConversation={onOpenConversation} search="" details={details} menuFor={menuFor} /></div></div>
    {compact && <button ref={graphTrigger} type="button" className="dagJobs__openGraph" onClick={() => setGraphOpen(true)}>Open graph full screen</button>}
    {compact && <Modal className="dagJobs__graphModal" open={graphOpen} onClose={() => setGraphOpen(false)} title={`${run.title || 'Untitled run'} · dependency graph`} returnFocusRef={graphTrigger}><DAGJobsGraph run={run} agents={agents} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} menuFor={menuFor} /></Modal>}
    <RunArtifacts artifacts={artifacts} />
    <div className="dagJobs__goalTag"><JobGoalTag client={client} jobId={run.run_id} running={!terminal.has(run.state)} /></div>
  </div>;
}

export default DAGJobsSurface;

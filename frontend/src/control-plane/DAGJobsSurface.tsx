import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { DAGJobsArtifacts } from './DAGJobsArtifacts';
import type { DAGJobsArtifactsController } from './useDAGJobsArtifacts';
import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import type { DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import type { ControlPlane } from './useControlPlane';
import { DAGJobsGraph } from './DAGJobsGraph';
import { JobGoalTag } from '../jobs/JobGoalTag';
import { DAGJobsTaskDetails } from './DAGJobsTaskDetails';
import { DAGJobsRunList } from './DAGJobsRunList';
import { DAGJobsTally } from './DAGJobsTally';
import { DAGJobsTaskTable } from './DAGJobsTaskTable';
import { ageText, dateText, indicator, isActiveHold, runStateLabel, type RunFilter } from './DAGJobsShared';
import type { DAGTaskActions } from './useDAGTaskActions';
import { Modal } from '../primitives/modal';
import './DAGJobs.css';

const terminal = new Set(['completed', 'failed', 'cancelled']);
export interface DAGJobsSurfaceProps { readonly plane: ControlPlane; readonly client: HostClient; readonly taskActions: DAGTaskActions; readonly artifacts: DAGJobsArtifactsController; readonly onOpenConversation: (id: string) => Promise<void>; readonly onOpenBoard: () => void; readonly active?: boolean; readonly knownRuns: readonly DAGRunSummary[] }

export function DAGJobsSurface({ plane, client, taskActions, artifacts, onOpenConversation, onOpenBoard, active = true, knownRuns }: DAGJobsSurfaceProps) {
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
      <DAGJobsRunList plane={plane} filter={filter} onFilter={setFilter} knownRuns={knownRuns} />
      <main className="dagJobs__main">{!run ? <p className="dagJobs__empty">{snapshot ? 'Select a run to inspect its tasks.' : 'Run details are not observed yet.'}</p> : <RunView active={active} artifacts={artifacts} client={client} plane={plane} taskActions={taskActions} run={run} task={task} stopDisabled={stopDisabled} stale={plane.error !== null} view={view} onView={setView} compact={compact} onOpenConversation={onOpenConversation} onOpenBoard={onOpenBoard} />}</main></div>
  </section>;
}

function RunView({ active, artifacts, client, plane, taskActions, run, task, stopDisabled, stale, view, onView, compact, onOpenConversation, onOpenBoard }: { readonly active: boolean; readonly artifacts: DAGJobsArtifactsController; readonly client: HostClient; readonly plane: ControlPlane; readonly taskActions: DAGTaskActions; readonly run: DAGRunSnapshot; readonly task?: DAGTaskSnapshot; readonly stopDisabled: boolean; readonly stale: boolean; readonly view: 'graph' | 'table'; readonly onView: (view: 'graph' | 'table') => void; readonly compact: boolean; readonly onOpenConversation: (id: string) => Promise<void>; readonly onOpenBoard: () => void }) {
  const progress = run.progress;
  const completion = progress && progress.total > 0 ? Math.round((progress.completed / progress.total) * 100) : 0;
  const [graphOpen, setGraphOpen] = useState(false);
  const graphTrigger = useRef<HTMLButtonElement>(null);
  return <div className="dagJobs__run"><header className="dagJobs__runHeader"><div className="dagJobs__runTitle"><StatusIndicator state={indicator(run.state)} showWord={false} /><h3>{run.title || 'Untitled run'}</h3><b>{runStateLabel(run.state)}</b><span className="dagJobs__mono">{run.run_id.slice(0, 13)}</span></div><div className="dagJobs__actions"><span className="dagJobs__started" title={`Started ${dateText(run.created_at)}`}>started {ageText(run.created_at)}</span>{/* A finished run has nothing to stop; its state label says why there is no Stop. */}{!terminal.has(run.state) && <button type="button" className="target-size" disabled={stopDisabled} onClick={plane.stopRun}>{plane.stopPending ? 'Stopping…' : run.stop_requested ? 'Stop requested' : 'Stop job'}</button>}</div><div className="dagJobs__goalTag"><JobGoalTag client={client} jobId={run.run_id} running={!terminal.has(run.state)} /></div><div className="dagJobs__progress">{progress && progress.total > 0 ? <span className="dagJobs__progressBar"><i style={{ width: `${completion}%` }} /></span> : <span className="dagJobs__progressBar" aria-hidden="true" />}<strong>{progress ? `${progress.completed}/${progress.total}` : 'no task counts'}</strong><DAGJobsTally progress={progress} /><div className="dagJobs__viewToggle" aria-label="Jobs presentation"><button type="button" className="target-size" aria-pressed={view === 'graph'} disabled={!run} onClick={() => onView('graph')}>Graph</button><button type="button" className="target-size" aria-pressed={view === 'table'} disabled={!run} onClick={() => onView('table')}>Table</button></div></div></header>
    <div className="dagJobs__graphTable"><div className={view === 'graph' ? '' : 'dagJobs__viewHidden'}><DAGJobsGraph run={run} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} /></div><div className={view === 'table' || !compact ? '' : 'dagJobs__viewHidden'}><DAGJobsTaskTable client={client} active={active && (view === 'table' || !compact)} run={run} holds={plane.snapshot?.holds ?? []} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} onView={onView} onOpenBoard={onOpenBoard} onOpenConversation={onOpenConversation} search="" /></div></div>
    {compact && <button ref={graphTrigger} type="button" className="dagJobs__openGraph" onClick={() => setGraphOpen(true)}>Open graph full screen</button>}
    {compact && <Modal className="dagJobs__graphModal" open={graphOpen} onClose={() => setGraphOpen(false)} title={`${run.title || run.run_id} · dependency graph`} returnFocusRef={graphTrigger}><DAGJobsGraph run={run} selectedTaskId={plane.selectedTaskId} onSelectTask={plane.selectTask} /></Modal>}
    {task && <DAGJobsTaskDetails client={client} run={run} task={task} taskActions={taskActions} stale={stale} stopRequested={run.stop_requested === true} hasHold={task.current_attempt_id !== undefined && plane.snapshot?.holds.some((hold) => hold.run_id === run.run_id && hold.task_id === task.task_id && hold.attempt_id === task.current_attempt_id && isActiveHold(hold.state)) === true} onOpenConversation={onOpenConversation} onOpenBoard={onOpenBoard} onSelectTask={plane.selectTask} />}
    {artifacts.model ? <DAGJobsArtifacts model={artifacts.model} canReviewAll={artifacts.canReviewAll} reviewAllUnavailable={artifacts.reviewAllUnavailable} reviewAllPending={artifacts.reviewAllPending} reviewAllError={artifacts.reviewAllError} onReviewAll={artifacts.reviewAll} onDiff={artifacts.onDiff} onOpen={artifacts.onOpen} /> : <section className="dagJobs__artifacts" aria-label="Run artifacts"><div className="dagJobs__artifactsHeader"><h3>ARTIFACTS</h3></div></section>}
  </div>;
}

export default DAGJobsSurface;

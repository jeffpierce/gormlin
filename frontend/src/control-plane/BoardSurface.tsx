import type { HostClient } from '../bridge/client';
import { useEffect, useState, type ReactNode } from 'react';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';
import { BoardWorkLists } from './BoardWorkLists';
import { useBoardWork } from './useBoardWork';
import { DAGHolds } from '../dag/DAGHolds';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import type { DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import type { ControlPlane } from './useControlPlane';
import { BoardAgentLane } from './BoardTaskLane';
import { ageText, dateText, indicator, runStateLabel, taskShownState } from './DAGJobsShared';
import { stateFor, type StateKind } from '../state-vocab';
import type { BoardLaneDismissalController } from './useBoardLaneDismissal';
import type { DAGTaskActions } from './useDAGTaskActions';
import { usePolicyParks } from './usePolicyParks';
import { BoardSummaryCards } from './BoardSummaryCards';
import { PolicyParkCards } from './PolicyParkCard';
import type { RulingBannerState } from './useRulingBanner';
import { StuckRunCards } from './StuckRunCards';
import { dagRunRow } from './boardWork';
import { liveRunStates } from '../dag/newestRun';
import './BoardSurface.css';

export interface BoardSurfaceProps {
  readonly active: boolean;
  readonly plane: ControlPlane;
  readonly client: HostClient;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly onOpenJobs: () => void;
  readonly dismissal: BoardLaneDismissalController;
  readonly taskActions: DAGTaskActions;
  readonly observationBody?: ReactNode;
  readonly runEvidence?: ReactNode;
  /** The selected run's review proposals and transition-log export, shown under their own headings. */
  readonly runWork?: ReactNode;
  readonly policyParkFocusId?: string;
  readonly rulingBannerState: RulingBannerState;
  /** The host alerts badge's waiting count when it is observed and fresh: the one count of held runs and parked ceilings. */
  readonly waitingCount?: number;
  /** Not shown on the Board: the top bar's running chip owns the running count. */
  readonly runningCount?: number;
  /** Conversations mid-turn right now, from the shell's host work observation. */
  readonly operations?: readonly ActiveWorkItem[];
  readonly catalog?: readonly ConversationCatalogEntry[];
  /** Not shown on the Board: the usage strip owns today's spend. */
  readonly spendToday?: string | number;
}

const taskTitle = (task: DAGTaskSnapshot): string => task.spec.title || task.spec.key;

/** The run heading's eyebrow, from the run's own state: only a live run is an active job. */
const RUN_EYEBROW: Readonly<Record<string, string>> = { running: 'ACTIVE JOB', pending: 'QUEUED JOB', ready: 'QUEUED JOB', held: 'JOB WAITING FOR YOU', completed: 'FINISHED JOB', failed: 'FAILED JOB', cancelled: 'CANCELLED JOB', interrupted: 'INTERRUPTED JOB' };

export function BoardSurface({ active, plane, client, onOpenConversation, onOpenJobs, dismissal, taskActions, observationBody, runEvidence, runWork, policyParkFocusId, rulingBannerState, waitingCount, operations = [], catalog = [] }: BoardSurfaceProps) {
  const [detailOpen, setDetailOpen] = useState(false);
  const policyParks = usePolicyParks(client, active);
  const { snapshot } = plane;
  const run = snapshot?.run?.run_id === plane.selectedRunId ? snapshot?.run : undefined;
  // A live run opens its detail (and its agent lanes) without a click; the control plane's default run is the newest live one.
  const liveRunId = run && liveRunStates.has(run.state) ? run.run_id : undefined;
  const runAge = run && Number.isFinite(Date.parse(run.created_at)) ? ageText(run.created_at) : undefined;
  const selectedTask = run?.tasks.find((task) => task.task_id === plane.selectedTaskId);
  const progress = run?.progress;
  const runStatus = run ? indicator(run.state) : undefined;
  const work = useBoardWork({ client, active, operations, catalog, runs: snapshot?.runs ?? [], refreshRuns: () => { void plane.refresh(); } });
  const rulings = waitingCount;
  const heldRunIds = new Set([...rulingBannerState.observedHolds, ...(snapshot?.holds ?? [])].filter((hold) => ['open', 'ruled', 'cancel_requested'].includes(hold.state)).map((hold) => hold.run_id));
  const stuckRuns = (snapshot?.runs ?? []).filter((item) => item.state === 'held' && !heldRunIds.has(item.run_id));
  useEffect(() => { if (plane.selectedHold) setDetailOpen(true); }, [plane.selectedHold]);
  useEffect(() => { if (liveRunId) setDetailOpen(true); }, [liveRunId]);
  const selectRun = (runId: string) => { plane.selectRun(runId); setDetailOpen(true); };
  const agents = snapshot?.agents ?? [];
  const visibleAgents = agents.filter((agent) => !dismissal.hidden(plane.selectedRunId, agent.standing_agent_id));
  const unboundTasks = run?.tasks.filter((task) => !agents.some((agent) => agent.standing_agent_id === task.spec.standing_agent_id)) ?? [];
  const runEnded = Boolean(run && ['completed', 'failed', 'cancelled', 'interrupted'].includes(run.state));
  const stopDisabled = !run || Boolean(plane.error) || ['completed', 'failed', 'cancelled'].includes(run.state)
    || run.stop_requested !== false || plane.stopPending || Boolean(plane.unansweredStop);
  const completion = progress && progress.total > 0 ? Math.round((progress.completed / progress.total) * 100) : undefined;
  const tally: readonly (readonly [string, number, StateKind])[] = progress ? ([
    ['Active', progress.active, 'running'], ['Held', progress.held, 'holding'],
    ['Failed', progress.failed, 'failed'], ['Cancelled', progress.cancelled, 'cancelled'],
  ] as const).filter(([, value]) => value > 0) : [];
  const runPicker = <label className="boardSurface__runSelect">Selected run<select aria-label="Selected run" value={plane.selectedRunId} onChange={(event) => plane.selectRun(event.target.value)} disabled={!snapshot || plane.stopPending}>
    <option value="">Choose a run</option>
    {snapshot?.runs.map((item) => <option key={item.run_id} value={item.run_id}>{item.title || item.run_id} · {runStateLabel(item.state)}</option>)}
    {run && !snapshot?.runs.some((item) => item.run_id === run.run_id) && <option value={run.run_id}>{run.title || run.run_id} · {runStateLabel(run.state)}</option>}
  </select></label>;
  return <section className="boardSurface" aria-label="Board control plane">
    <BoardSummaryCards recent={work.recent} rulings={rulings} />
    <DAGHolds client={client} runId={plane.selectedRunId || undefined} active={active} focusTaskId={plane.selectedTaskId} focusAttemptId={selectedTask?.current_attempt_id ?? null} focusHold={plane.selectedHold}
      projection={snapshot} onRefreshProjection={() => { void plane.refresh(); }} projectionLoading={plane.loading} projectionError={plane.error} globalRulings={rulingBannerState}
      initiallyExpanded holdView={plane.holdView} stuckRunCount={stuckRuns.length} onShowRun={selectRun} onOpenConversation={onOpenConversation}
      rulingInbox={<><StuckRunCards client={client} runs={stuckRuns} onOpenRun={selectRun} onStopRun={(item) => void work.stop(dagRunRow(item))} stopping={(runId) => work.busy.has(`run:${runId}`)} stopError={(runId) => work.stopErrors[`run:${runId}`]} /><PolicyParkCards controller={policyParks} focusParkId={policyParkFocusId} active={active} onOpenConversation={onOpenConversation} /></>}
      policyParkCount={policyParks.page?.total} policyParkComplete={Boolean(policyParks.page && policyParks.after === undefined && !policyParks.page.has_more && policyParks.page.items.length === 0)}
      policyParkLoading={policyParks.loading} policyParkError={policyParks.error}
      policyParkAttention={policyParks.busy || Boolean(policyParks.mutationError || policyParks.retained)} policyParkFocusId={policyParkFocusId} />
    <BoardWorkLists active={active} work={work} selectedRunId={plane.selectedRunId} detailOpen={detailOpen} onOpenConversation={onOpenConversation} onSelectRun={selectRun} />
    {detailOpen && <section className="boardSurface__detail" aria-label="Selected run detail">
    <div className="boardSurface__lanesHeading"><h3>Run detail</h3><button type="button" onClick={() => setDetailOpen(false)}>Close run detail</button></div>
    {snapshot && snapshot.runs.length === 0 && !run && <p className="boardSurface__empty">No runs on this page.</p>}
    {!run && plane.selectedRunId && <p className="boardSurface__empty">{plane.loading ? 'Reading the selected run…' : 'The selected run has not been observed yet.'}</p>}
    <section className="boardSurface__activeDAG" aria-label={run ? `Selected run ${run.title || run.run_id}` : 'Selected run'}>
      <div className="boardSurface__runHeading"><div className="boardSurface__runTitle">{runStatus && <StatusIndicator state={runStatus} showWord={false} />}
        <span className="boardSurface__eyebrow">{run ? RUN_EYEBROW[run.state] ?? 'JOB' : 'JOB'}</span>{run ? <h3>{run.title || run.run_id}</h3> : <h3>No run selected</h3>}</div>
        {run && <><div className="boardSurface__progressLine"><span className="boardSurface__progressTrack" role="progressbar" aria-label="Completed tasks" aria-valuemin={0} aria-valuemax={progress?.total ?? undefined} aria-valuenow={progress?.completed ?? undefined}><span style={{ width: completion === undefined ? '0%' : `${completion}%` }} /></span>
          <strong className="boardSurface__count">{progress ? `${progress.completed}/${progress.total}` : 'no task counts'}</strong>{runAge && <span className="boardSurface__age">{runAge === 'now' ? 'just now' : `${runAge} ago`}</span>}
          {tally.map(([label, value, state]) => <span className={`boardSurface__tally boardSurface__tally--${state}`} key={label}><StatusIndicator state={stateFor(state)} showWord={false} />{label} {value}</span>)}</div>
          {!runEnded && run.stop_requested !== undefined && <button type="button" className="boardSurface__stop" onClick={plane.stopRun} disabled={stopDisabled}
            aria-label={`Stop job: all work in selected run ${run.title || run.run_id}`}>{plane.stopPending ? 'Requesting Stop…' : run.stop_requested ? 'Stop requested' : 'Stop all'}</button>}</>}
        {!run && runPicker}
      </div>
      <div className="boardSurface__runTools">{run && runPicker}{plane.beforeSequence !== undefined && <button type="button" disabled={plane.loading} onClick={() => plane.changePage()}>Newest runs</button>}
        {snapshot?.has_more && snapshot.next_before_sequence !== undefined && <button type="button" disabled={plane.loading}
          onClick={() => { if (snapshot?.next_before_sequence !== undefined) plane.changePage(snapshot.next_before_sequence); }}>Older runs</button>}</div>
      {run && <>{((run.stop_requested && !runEnded) || (progress?.interrupted ?? 0) > 0) && <div className="boardSurface__runMeta">{run.stop_requested && !runEnded && <span className="boardSurface__notice">Stop requested; existing attempts retain their observed outcomes.</span>}
        {progress && progress.interrupted > 0 && <span className="boardSurface__muted">Interrupted tasks: {progress.interrupted}.</span>}</div>}
        {runWork}
        <details className="boardSurface__identity"><summary>Run history</summary><p>Created <time dateTime={run.created_at}>{dateText(run.created_at)}</time></p>{observationBody}{runEvidence}</details></>}
    </section>
    {run && <section className="boardSurface__lanes" aria-label="Agent supervision lanes"><div className="boardSurface__lanesHeading"><h3>Agents</h3><button type="button" onClick={onOpenJobs}>View all tasks in Jobs</button></div>
      {dismissal.hiddenCount > 0 && <div className="boardSurface__dismissalTools"><button type="button" ref={dismissal.restoreButtonRef} onClick={() => { if (dismissal.hiddenCount > 0 && !dismissal.pending) dismissal.restore(); }} aria-disabled={dismissal.pending}>Restore dismissed lanes ({dismissal.hiddenCount})</button></div>}
      {dismissal.notice && <p className="boardSurface__dismissalNotice" role={dismissal.notice.role}>{dismissal.notice.text}</p>}
      {visibleAgents.length === 0 ? <p className="boardSurface__empty">{agents.length === 0 ? 'No agent summaries were observed for this run.' : 'All observed agent lanes are dismissed for this run.'}</p> : <div className="boardSurface__laneTable"><div className="boardSurface__laneHeader" aria-hidden="true"><span /><span>AGENT</span><span>STATE</span><span>CURRENT TASK</span><span>PROGRESS</span><span>ELAPSED</span><span /></div>{visibleAgents.map((agent) => <BoardAgentLane key={agent.standing_agent_id} agent={agent}
        tasks={run.tasks.filter((task) => task.spec.standing_agent_id === agent.standing_agent_id)}
        parentConversationId={run.parent.standing_agent_id === agent.standing_agent_id ? run.parent.conversation_id : undefined}
        conversationWork={run.parent.standing_agent_id === agent.standing_agent_id ? operations.find((item) => item.conversation_id === run.parent.conversation_id)?.state : undefined}
        client={client} selectedTaskId={plane.selectedTaskId} runId={run.run_id} runStopRequested={run.stop_requested === true} taskActions={taskActions}
        onInspect={(taskId) => { plane.selectTask(taskId); onOpenJobs(); }} onOpenConversation={onOpenConversation} dismissal={dismissal} active={active} />)}</div>}
      {unboundTasks.length > 0 && <details className="boardSurface__unbound"><summary>{unboundTasks.length} task{unboundTasks.length === 1 ? '' : 's'} with no agent shown</summary><ul>{unboundTasks.map((task) => <li key={task.task_id}><button type="button" onClick={() => { plane.selectTask(task.task_id); onOpenJobs(); }}>{taskTitle(task)}</button><span>{task.spec.standing_agent_id} · {indicator(taskShownState(task)).word}</span></li>)}</ul></details>}
      {run.tasks.length === 0 && <p className="boardSurface__empty">No tasks are retained in this saved run.</p>}
    </section>}
    </section>}
  </section>;
}

export default BoardSurface;

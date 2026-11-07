import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGAgentSummary, DAGAttemptSnapshot, DAGTaskCommand, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import WorkerControlsDisclosure from '../worker-control/WorkerControlsDisclosure';
import { controlPlaneError } from './useControlPlane';
import type { BoardLaneDismissalController } from './useBoardLaneDismissal';
import type { DAGTaskActions } from './useDAGTaskActions';
import { reasonText } from './reasonText';

const cancelableAttemptStates = new Set(['pending', 'ready', 'running', 'held']);

/** Completed/total tasks bound to this lane; the wire has no separate per-lane percent field. */
function laneProgress(tasks: readonly DAGTaskSnapshot[]): { readonly text: string; readonly pct: number; readonly known: boolean } {
  if (tasks.length === 0) return { text: 'no tasks', pct: 0, known: false };
  const done = tasks.filter((item) => item.state === 'completed').length;
  return { text: `${done}/${tasks.length}`, pct: Math.round((done / tasks.length) * 100), known: true };
}

/** Elapsed time since the lane's current attempt was created; absent while there is no live attempt. */
function laneElapsed(attempt: DAGAttemptSnapshot | undefined): { readonly text: string; readonly known: boolean } {
  if (!attempt || !cancelableAttemptStates.has(attempt.state)) return { text: 'not running', known: false };
  const start = new Date(attempt.created_at);
  if (!Number.isFinite(start.valueOf())) return { text: 'start not reported', known: false };
  const seconds = Math.max(0, Math.floor((Date.now() - start.getTime()) / 1000));
  return { text: `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`, known: true };
}

export function boardState(state: string) {
  switch (state) {
    case 'completed': return stateFor('completed');
    case 'failed': return stateFor('failed');
    case 'cancelled': return stateFor('cancelled');
    case 'held': return stateFor('holding');
    case 'running': return stateFor('running');
    case 'pending': case 'ready': return stateFor('pending');
    default: return stateFor('unavailable');
  }
}

interface BoardAgentLaneProps {
  readonly agent: DAGAgentSummary;
  readonly tasks: readonly DAGTaskSnapshot[];
  readonly parentConversationId?: string;
  readonly client: HostClient;
  readonly selectedTaskId: string;
  readonly runId: string;
  readonly runStopRequested: boolean;
  readonly taskActions: DAGTaskActions;
  readonly onInspect: (taskId: string) => void;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly dismissal: BoardLaneDismissalController;
}

const taskPriority = (task: DAGTaskSnapshot): number => ({ running: 0, held: 1, ready: 2, pending: 3, interrupted: 4, failed: 5, completed: 6, cancelled: 7 }[task.state] ?? 8);
const laneState = (tasks: readonly DAGTaskSnapshot[]) => {
  if (tasks.length === 0) return stateFor('empty');
  if (tasks.some((task) => task.state === 'running')) return stateFor('running');
  if (tasks.some((task) => task.state === 'held')) return stateFor('holding');
  if (tasks.some((task) => task.state === 'failed')) return stateFor('failed');
  if (tasks.some((task) => task.state === 'interrupted')) return stateFor('interrupted');
  if (tasks.some((task) => task.state === 'pending' || task.state === 'ready')) return stateFor('pending');
  if (tasks.every((task) => task.state === 'cancelled')) return stateFor('cancelled');
  return stateFor('completed');
};

const currentTask = (tasks: readonly DAGTaskSnapshot[]): DAGTaskSnapshot | undefined => [...tasks]
  .filter((task) => task.state !== 'completed' && task.state !== 'cancelled')
  .sort((a, b) => taskPriority(a) - taskPriority(b))[0];
const currentAttempt = (task: DAGTaskSnapshot | undefined): DAGAttemptSnapshot | undefined => task?.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
const observedChildAttempt = (task: DAGTaskSnapshot | undefined): DAGAttemptSnapshot | undefined => {
  const attempt = currentAttempt(task);
  return attempt?.child.conversation_id ? attempt : undefined;
};
const retainedNavigationTask = (tasks: readonly DAGTaskSnapshot[]): DAGTaskSnapshot | undefined =>
  tasks.find((task) => observedChildAttempt(task) !== undefined);
const taskTitle = (task: DAGTaskSnapshot): string => task.spec.title || task.spec.key;

export function BoardAgentLane({ agent, tasks, parentConversationId, client, selectedTaskId, runId, runStopRequested, taskActions, onInspect, onOpenConversation, dismissal }: BoardAgentLaneProps) {
  const selected = tasks.some((task) => task.task_id === selectedTaskId);
  const status = laneState(tasks);
  const task = currentTask(tasks);
  const attempt = currentAttempt(task);
  const progress = laneProgress(tasks);
  const elapsed = laneElapsed(attempt);
  // Keep a live task authoritative. A terminal fallback is only valid when
  // the lane has no nonterminal task; never jump from a pending task to an
  // older child merely because that older attempt has a conversation.
  const navigationTask = task === undefined ? retainedNavigationTask(tasks) : undefined;
  const navigationAttempt = task === undefined ? observedChildAttempt(navigationTask) : observedChildAttempt(task);
  const childId = navigationAttempt?.child.conversation_id;
  const navigationTitle = navigationTask ? taskTitle(navigationTask) : task ? taskTitle(task) : 'retained child conversation';
  const controlsAttempt = navigationAttempt ?? attempt;
  const parentOnly = tasks.length === 0 && Boolean(parentConversationId);
  const [opening, setOpening] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const mounted = useRef(false);
  const openingRef = useRef(false);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const openConversation = async (conversationId: string | undefined) => {
    if (!conversationId || openingRef.current) return;
    openingRef.current = true; setOpening(conversationId); setError(null);
    try { await onOpenConversation(conversationId); }
    catch (cause) { if (mounted.current) setError(controlPlaneError(cause)); }
    finally { openingRef.current = false; if (mounted.current) setOpening(null); }
  };
  const title = task ? taskTitle(task) : 'no current task';
  const laneDismissal = agent.dismissal;
  const dismissDisabledReason = laneDismissal === undefined ? 'Dismiss unavailable: work state was not observed.'
    : laneDismissal.reason === 'work_unsettled' ? 'Dismiss unavailable while work is unsettled.' : undefined;
  const dismissBusy = dismissal.dismissing(agent.standing_agent_id);
  const stopScopeMatches = taskActions.scope?.run_id === runId && taskActions.scope?.task_id === task?.task_id;
  const stopBusy = taskActions.pending || taskActions.unanswered;
  const canStop = Boolean(task && attempt) && attempt !== undefined && cancelableAttemptStates.has(attempt.state) && !attempt.cancel_requested && !runStopRequested;
  const stopRequested = attempt?.cancel_requested === true;
  const stopLabel = stopScopeMatches && taskActions.pending ? 'Stopping…' : stopRequested ? 'Stop requested' : 'Stop';
  const stopTask = () => {
    if (!task || !attempt || !canStop) return;
    const command: DAGTaskCommand = { command_id: crypto.randomUUID(), action: 'cancel', run_id: runId, task_id: task.task_id, expected_attempt_id: attempt.attempt_id };
    void taskActions.issue(command);
  };
  return <article className={`boardLane${selected ? ' boardLane--selected' : ''}`} aria-label={`${agent.display_name || agent.standing_agent_id}, ${status.word}`}>
    <div className="boardLane__row">
      <StatusIndicator state={status} showWord={false} className="boardLane__glyph" />
      <div className="boardLane__agent"><strong>{agent.display_name || agent.standing_agent_id}</strong>{agent.definition_refusal &&
        <small className="boardLane__definitionRefusal" title={`${agent.definition_refusal.code}: ${agent.definition_refusal.cause}`}>Definition unavailable</small>}</div>
      <div className="boardLane__state"><span>{status.word}</span></div>
      <div className="boardLane__task"><button type="button" className="boardLane__taskLink" onClick={() => task && onInspect(task.task_id)} disabled={!task}>{title}</button></div>
      <div className="boardLane__progress" aria-label={progress.known ? `Progress ${progress.text} tasks completed` : 'Task progress not reported'}>
        <span className="boardLane__progressTrack" role="progressbar" aria-hidden="true" aria-valuemin={0} aria-valuemax={tasks.length || undefined} aria-valuenow={progress.known ? tasks.filter((item) => item.state === 'completed').length : undefined}>
          <span style={{ width: `${progress.pct}%` }} />
        </span>
        <span className="boardLane__progressSteps">{progress.text}</span>
      </div>
      <div className="boardLane__elapsed"><span aria-label={elapsed.known ? `Elapsed ${elapsed.text}` : 'Elapsed time not reported'}>{elapsed.text}</span></div>
      <div className="boardLane__actions">
        {!parentOnly && <button type="button" onClick={() => { void openConversation(childId); }} disabled={!childId || opening !== null}
          aria-label={!childId ? `Open tab unavailable for ${agent.display_name || agent.standing_agent_id}: no observed child conversation` : `Open child conversation for ${navigationTitle}`}>{opening === childId ? 'Opening…' : 'Open tab'}</button>}
        {parentConversationId && <button type="button" onClick={() => { void openConversation(parentConversationId); }} disabled={opening !== null}
          aria-label={`Open parent conversation for ${agent.display_name || agent.standing_agent_id}`}>{opening === parentConversationId ? 'Opening…' : 'Open parent'}</button>}
        {(canStop || stopRequested) && <button type="button" className="boardLane__stop" onClick={stopTask} disabled={!canStop || stopBusy}
          aria-label={`${stopLabel} for ${agent.display_name || agent.standing_agent_id}'s current task`}>{stopLabel}</button>}
        <button type="button" onClick={() => dismissal.dismiss(agent.standing_agent_id)} disabled={dismissal.pending || dismissDisabledReason !== undefined}
          aria-label={dismissDisabledReason ?? `Dismiss ${agent.display_name || agent.standing_agent_id} from this Board view`}>{dismissBusy ? 'Checking…' : 'Dismiss'}</button>
      </div>
    </div>
    {dismissDisabledReason && <p className="boardLane__dismissReason boardSurface__muted">{dismissDisabledReason}</p>}
    {error && <p className="boardSurface__error" role="alert"><CodedMessage text={error} /></p>}
    {stopScopeMatches && taskActions.error && <p className="boardSurface__error" role="alert">Stop: {taskActions.error} {taskActions.unanswered ? 'Check the original command from Jobs before retrying.' : ''}</p>}
    <details className="boardLane__details"><summary>{tasks.length ? `${tasks.length} task${tasks.length === 1 ? '' : 's'} in this lane` : 'No task assigned in this run'}</summary>
      {tasks.length > 0 && <ul>{tasks.map((item) => <li key={item.task_id}>
        <button type="button" onClick={() => onInspect(item.task_id)} aria-current={item.task_id === selectedTaskId ? 'true' : undefined}>{taskTitle(item)}</button>
        <StatusIndicator state={boardState(item.state)} />
        <span className="boardSurface__muted" title={item.reason || undefined}>{item.reason ? reasonText(item.reason) : item.state}</span>
      </li>)}</ul>}
      {controlsAttempt?.operation_id && <WorkerControlsDisclosure key={controlsAttempt.operation_id} client={client} operationId={controlsAttempt.operation_id}
        terminal={controlsAttempt.state === 'completed' || controlsAttempt.state === 'failed' || controlsAttempt.state === 'cancelled'} />}
    </details>
  </article>;
}

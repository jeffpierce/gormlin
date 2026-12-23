import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGAgentSummary, DAGAttemptSnapshot, DAGTaskCommand, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type PresentationState } from '../state-vocab';
import type { ActiveWorkState } from '../bridge/generated/common.gen';
import WorkerControlsDisclosure from '../worker-control/WorkerControlsDisclosure';
import { controlPlaneError } from './useControlPlane';
import type { BoardLaneDismissalController } from './useBoardLaneDismissal';
import type { DAGTaskActions } from './useDAGTaskActions';
import { reasonText } from './reasonText';
import { controlDispositionText } from './controlDisposition';
import { hasQueuedRetry } from './taskControls';
import { indicator, taskShownState, turnText } from './DAGJobsShared';
import { useNow } from './useNow';
import { useRowMenu } from '../primitives/menu';
import { bindRowMenu } from '../primitives/menu/rowMenuTypes';
import { laneMenu } from './taskRowMenu';
import { copyFromRowMenu, revealSteerInput } from './rowMenuActions';

const cancelableAttemptStates = new Set(['pending', 'ready', 'running', 'held']);

/** Completed/total tasks bound to this lane; the wire has no separate per-lane percent field. */
function laneProgress(tasks: readonly DAGTaskSnapshot[]): { readonly text: string; readonly pct: number; readonly known: boolean } {
  if (tasks.length === 0) return { text: '—', pct: 0, known: false };
  const done = tasks.filter((item) => item.state === 'completed').length;
  return { text: `${done}/${tasks.length}`, pct: Math.round((done / tasks.length) * 100), known: true };
}

/** Elapsed time since the lane's current attempt was created; a dash while there is no live attempt. */
function laneElapsed(attempt: DAGAttemptSnapshot | undefined, now: number): { readonly text: string; readonly known: boolean } {
  if (!attempt || !cancelableAttemptStates.has(attempt.state)) return { text: '—', known: false };
  const start = new Date(attempt.created_at);
  if (!Number.isFinite(start.valueOf())) return { text: '—', known: false };
  const seconds = Math.max(0, Math.floor((now - start.getTime()) / 1000));
  return { text: `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`, known: true };
}

interface BoardAgentLaneProps {
  readonly agent: DAGAgentSummary;
  readonly tasks: readonly DAGTaskSnapshot[];
  readonly parentConversationId?: string;
  /** The host's work state for the parent conversation, when this lane is the run's parent and it is mid-turn. */
  readonly conversationWork?: ActiveWorkState;
  readonly client: HostClient;
  readonly selectedTaskId: string;
  readonly runId: string;
  readonly runStopRequested: boolean;
  readonly taskActions: DAGTaskActions;
  readonly onInspect: (taskId: string) => void;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly dismissal: BoardLaneDismissalController;
  /** False while the Board is retained but hidden: the lane's elapsed time stops ticking until it is shown again. */
  readonly active?: boolean;
}

const taskPriority = (task: DAGTaskSnapshot): number => ({ running: 0, held: 1, ready: 2, pending: 3, interrupted: 4, failed: 5, completed: 6, cancelled: 7 }[task.state] ?? 8);
type LaneStatus = { readonly glyph: PresentationState; readonly word: 'Working' | 'Holding' | 'Error' | 'Interrupted' | 'Queued' | 'Idle' };
const lane = (glyph: PresentationState, word: LaneStatus['word']): LaneStatus => ({ glyph, word });
/**
 * A lane's state word, from what the host reports for this run's work on the lane: a running task is Working, a
 * held one Holding, a failed one Error; admitted work that has not started is Queued; nothing under way is Idle.
 * A lane with no task in the run (the run's parent) reads its conversation's host work state instead. There is
 * no Thinking: the host does not tell an agent's reasoning apart from its other work.
 */
const laneStatus = (tasks: readonly DAGTaskSnapshot[], conversationWork?: ActiveWorkState): LaneStatus => {
  if (tasks.some((task) => task.state === 'running')) return lane(stateFor('running'), 'Working');
  if (tasks.some((task) => task.state === 'held')) return lane(stateFor('holding'), 'Holding');
  if (tasks.some((task) => task.state === 'failed')) return lane(stateFor('failed'), 'Error');
  if (tasks.some((task) => task.state === 'interrupted')) return lane(stateFor('interrupted'), 'Interrupted');
  if (tasks.some((task) => (task.state === 'pending' || task.state === 'ready') && task.current_attempt_id !== undefined)) return lane(stateFor('pending'), 'Queued');
  if (tasks.length === 0 && (conversationWork === 'running' || conversationWork === 'cancelling')) return lane(stateFor('running'), 'Working');
  if (tasks.length === 0 && conversationWork === 'operator_wait') return lane(stateFor('holding'), 'Holding');
  if (tasks.length === 0 && conversationWork === 'queued') return lane(stateFor('pending'), 'Queued');
  return lane(stateFor('empty'), 'Idle');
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

export function BoardAgentLane({ agent, tasks, parentConversationId, conversationWork, client, selectedTaskId, runId, runStopRequested, taskActions, onInspect, onOpenConversation, dismissal, active = true }: BoardAgentLaneProps) {
  const selected = tasks.some((task) => task.task_id === selectedTaskId);
  const { glyph: status, word: statusWord } = laneStatus(tasks, conversationWork);
  const task = currentTask(tasks);
  const attempt = currentAttempt(task);
  const progress = laneProgress(tasks);
  // Every lane subscribes to the page's one shared second clock, not a timer of its own.
  const now = useNow(active && attempt !== undefined && cancelableAttemptStates.has(attempt.state));
  const elapsed = laneElapsed(attempt, now);
  // Keep a live task authoritative. A terminal fallback is only valid when
  // the lane has no nonterminal task; never jump from a pending task to an
  // older child merely because that older attempt has a conversation.
  const navigationTask = task === undefined ? retainedNavigationTask(tasks) : undefined;
  const navigationAttempt = task === undefined ? observedChildAttempt(navigationTask) : observedChildAttempt(task);
  const childId = navigationAttempt?.child.conversation_id;
  const navigationTitle = navigationTask ? taskTitle(navigationTask) : task ? taskTitle(task) : 'retained child conversation';
  const controlsAttempt = navigationAttempt ?? attempt;
  const parentOnly = tasks.length === 0 && Boolean(parentConversationId);
  const [expanded, setExpanded] = useState(false);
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
  const agentName = agent.display_name || agent.standing_agent_id;
  const laneDismissal = agent.dismissal;
  // Why Dismiss is withheld, for the menu and the button; never drawn as text.
  const dismissDisabledReason = laneDismissal === undefined ? 'no_dismissal_state'
    : laneDismissal.reason === 'work_unsettled' ? 'work_unsettled' : undefined;
  const dismissBusy = dismissal.dismissing(agent.standing_agent_id);
  const stopScopeMatches = taskActions.scope?.run_id === runId && taskActions.scope?.task_id === task?.task_id;
  // Stop stays offered while the attempt is unfinished, whatever was already requested or read: a repeat is a success.
  const retryQueued = hasQueuedRetry(task);
  const canStop = retryQueued || (Boolean(task && attempt) && attempt !== undefined && cancelableAttemptStates.has(attempt.state));
  const stopRequested = !retryQueued && (attempt?.cancel_requested === true || runStopRequested);
  const stopLabel = stopScopeMatches && taskActions.pending ? 'Stopping…' : stopRequested ? 'Stopping' : 'Stop';
  const stopTask = () => {
    if (!task || !canStop) return;
    const command: DAGTaskCommand = { command_id: crypto.randomUUID(), action: 'cancel', run_id: runId, task_id: task.task_id };
    void taskActions.issue(command);
  };
  const idle = statusWord === 'Idle';
  const laneRef = useRef<HTMLElement>(null);
  const steer = () => { setExpanded(true); requestAnimationFrame(() => { revealSteerInput(laneRef.current); }); };
  const menu = useRowMenu({ surface: 'board', kind: 'agent_lane', state: statusWord.toLowerCase(), id: agent.standing_agent_id, label: `Agent actions for ${agentName}` },
    bindRowMenu(laneMenu({ agentId: agent.standing_agent_id, childId, parentOnly, parentConversationId, opening: opening !== null, taskId: task?.task_id, attempt,
      canStop, canDismiss: !dismissal.pending && dismissDisabledReason === undefined }), {
      open_conversation: () => { void openConversation(childId); }, open_parent: () => { void openConversation(parentConversationId); },
      show_task: () => { if (task) onInspect(task.task_id); }, steer, dismiss: () => dismissal.dismiss(agent.standing_agent_id), stop: stopTask,
      copy_task_id: () => copyFromRowMenu(task?.task_id ?? '', 'task ID', 'board'), copy_attempt_id: () => copyFromRowMenu(attempt?.attempt_id ?? '', 'attempt ID', 'board'),
      copy_operation_id: () => copyFromRowMenu(attempt?.operation_id ?? '', 'operation ID', 'board') }));
  return <article ref={laneRef} className={`boardLane${selected ? ' boardLane--selected' : ''}${idle ? ' boardLane--idle' : ''}`} aria-label={`${agentName}, ${statusWord}`} {...menu.rowProps}>
    <div className="boardLane__row">
      <StatusIndicator state={status} showWord={false} className="boardLane__glyph" />
      <div className="boardLane__agent"><button type="button" className="boardLane__agentToggle" aria-expanded={expanded} onClick={() => setExpanded((value) => !value)}><strong>{agentName}</strong></button>{agent.definition_refusal &&
        <small className="boardLane__definitionRefusal" title={`${agent.definition_refusal.code}: ${agent.definition_refusal.cause}`}>Definition unavailable</small>}</div>
      <div className="boardLane__state"><span style={{ color: status.textColorToken }}>{statusWord}</span>{turnText(attempt) && <small className="boardLane__turn">{turnText(attempt)}</small>}</div>
      <div className="boardLane__task"><button type="button" className="boardLane__taskLink" onClick={() => task && onInspect(task.task_id)} aria-disabled={!task} {...menu.triggerProps}>{title}</button></div>
      <div className="boardLane__progress" aria-label={progress.known ? `Progress ${progress.text} tasks completed` : 'Task progress not reported'}>
        <span className="boardLane__progressTrack" role="progressbar" aria-hidden="true" aria-valuemin={0} aria-valuemax={tasks.length || undefined} aria-valuenow={progress.known ? tasks.filter((item) => item.state === 'completed').length : undefined}>
          <span style={{ width: `${progress.pct}%`, background: status.colorToken }} />
        </span>
        <span className="boardLane__progressSteps">{progress.text}</span>
      </div>
      <div className="boardLane__elapsed"><span aria-label={elapsed.known ? `Elapsed ${elapsed.text}` : 'Elapsed time not reported'}>{elapsed.text}</span></div>
      <div className="boardLane__actions">
        {!parentOnly && childId && <button type="button" onClick={() => { void openConversation(childId); }} disabled={opening !== null}
          aria-label={`Open child conversation for ${navigationTitle}`}>{opening === childId ? 'Opening…' : 'Open tab'}</button>}
        {canStop && <button type="button" className="boardLane__stop" onClick={stopTask}
          aria-label={`${stopLabel} for ${agentName}'s current task`}>{stopLabel}</button>}
      </div>
    </div>
    {error && <p className="boardSurface__error" role="alert"><CodedMessage text={error} /></p>}
    {stopScopeMatches && taskActions.receipt && !taskActions.error && <p className="boardSurface__muted" role="status">{controlDispositionText(taskActions.receipt.disposition)}</p>}
    {stopScopeMatches && taskActions.error && <p className="boardSurface__error" role="alert">Stop: {taskActions.error}</p>}
    {expanded && <div className="boardLane__details">
      {tasks.length > 0 ? <ul>{tasks.map((item) => <li key={item.task_id}>
        <button type="button" onClick={() => onInspect(item.task_id)} aria-current={item.task_id === selectedTaskId ? 'true' : undefined}>{taskTitle(item)}</button>
        <StatusIndicator state={indicator(taskShownState(item))} />
        <span className="boardSurface__muted" title={item.reason || undefined}>{item.reason ? reasonText(item.reason) : item.state}</span>
      </li>)}</ul> : <p className="boardSurface__muted">No task assigned in this run.</p>}
      {controlsAttempt?.operation_id && <div data-worker-controls=""><WorkerControlsDisclosure key={controlsAttempt.operation_id} client={client} operationId={controlsAttempt.operation_id}
        terminal={controlsAttempt.state === 'completed' || controlsAttempt.state === 'failed' || controlsAttempt.state === 'cancelled'} /></div>}
      <div className="boardLane__more">
        {parentConversationId && <button type="button" onClick={() => { void openConversation(parentConversationId); }} disabled={opening !== null}
          aria-label={`Open parent conversation for ${agentName}`}>{opening === parentConversationId ? 'Opening…' : 'Open parent'}</button>}
        {/* Dismiss is offered only when it can be used; a reason for a missing control is not drawn. */}
        {dismissDisabledReason === undefined && <button type="button" onClick={() => dismissal.dismiss(agent.standing_agent_id)} disabled={dismissal.pending}
          aria-label={`Dismiss ${agentName} from this Board view`}>{dismissBusy ? 'Checking…' : 'Dismiss'}</button>}
      </div>
    </div>}
    {menu.element}
  </article>;
}

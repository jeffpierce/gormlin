import { CodedMessage } from '../shell/CodedMessage';
import { useId, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGAgentSummary, DAGAttemptSnapshot, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { ReviewEvidence } from '../dag/ReviewEvidence';
import { ReviewHoldPanel } from '../dag/ReviewHoldPanel';
import WorkerControlsDisclosure from '../worker-control/WorkerControlsDisclosure';
import { ChildResultProse } from './ChildResultProse';
import { DAGJobsCostCoverage } from './DAGJobsCostCoverage';
import { agentName, dateText, indicator, taskShownState, turnText } from './DAGJobsShared';
import type { DAGTaskActions } from './useDAGTaskActions';
import { controlPlaneError } from './useControlPlane';
import { reasonText } from './reasonText';
import { controlDispositionText } from './controlDisposition';
import { abandonedRetryWarning, retryLabel, taskControlCommand, taskControls } from './taskControls';
import { worktreeOfferLabel } from '../dag/worktreeOfferLabel.mjs';

const terminalStates = new Set(['completed', 'failed', 'cancelled']);
const taskTitle = (task: DAGTaskSnapshot): string => task.spec.title || task.spec.key;
/** "attempt 2" for an attempt id of the task, or "earlier attempt" when it is no longer listed. */
const attemptName = (task: DAGTaskSnapshot | undefined, attemptId: string): string => {
  const ordinal = task?.attempts.find((attempt) => attempt.attempt_id === attemptId)?.ordinal;
  return ordinal === undefined ? 'earlier attempt' : `attempt ${ordinal}`;
};

export function DAGJobsTaskDetails({ client, run, task, agents, hasHold, taskActions, onOpenConversation, onOpenBoard, onSelectTask }: {
  readonly client: HostClient; readonly run: DAGRunSnapshot; readonly task: DAGTaskSnapshot; readonly agents: readonly DAGAgentSummary[];
  readonly hasHold: boolean; readonly taskActions: DAGTaskActions;
  readonly onOpenConversation: (conversationId: string) => Promise<void>; readonly onOpenBoard: () => void; readonly onSelectTask: (taskId: string) => void;
}) {
  const { current, abandonment, canCancel, canRetry } = taskControls({ task });
  const retryWarningId = useId();
  const [opening, setOpening] = useState<string | null>(null);
  const [openError, setOpenError] = useState<{ readonly conversationId: string; readonly message: string } | null>(null);
  const actionMatches = taskActions.scope === null || (taskActions.scope.run_id === run.run_id && taskActions.scope.task_id === task.task_id);
  const runControl = (action: 'cancel' | 'retry') => {
    if (!current) return;
    void taskActions.issue(taskControlCommand(run.run_id, task.task_id, action));
  };
  const openChild = async (conversationId: string) => {
    setOpening(conversationId); setOpenError(null);
    try { await onOpenConversation(conversationId); }
    catch (cause) { setOpenError({ conversationId, message: controlPlaneError(cause) }); }
    finally { setOpening(null); }
  };
  const taskById = new Map(run.tasks.map((item) => [item.task_id, item]));
  const taskByKey = new Map(run.tasks.map((item) => [item.spec.key, item]));
  return <section className="dagJobs__details" data-task-details={task.task_id} aria-label={`Task details for ${taskTitle(task)}`}>
    <div className="dagJobs__detailsHeader"><div><StatusIndicator state={indicator(taskShownState(task))} /><h3>{taskTitle(task)}</h3></div></div>
    <ReviewHoldPanel client={client} runId={run.run_id} task={task} className="dagJobs__ids" />
    {task.reason && task.reason !== task.state && !task.review_hold && <p title={task.reason}>Reason: {reasonText(task.reason)}</p>}
    {(task.spec.depends_on.length > 0 || task.spec.reviews) && <dl className="dagJobs__facts">{task.spec.depends_on.length > 0 && <><dt>Depends on</dt><dd>{task.spec.depends_on.map((key) => taskByKey.get(key)?.spec.title || key).join(', ')}</dd></>}{task.spec.reviews && <><dt>Reviews</dt><dd>{taskByKey.get(task.spec.reviews)?.spec.title || task.spec.reviews}</dd></>}</dl>}
    <p className="dagJobs__instructions">{task.spec.instructions}</p>
    {canRetry && abandonment && <p id={retryWarningId}>{abandonedRetryWarning}</p>}
    <div className="dagJobs__actions">
      {canCancel && <button type="button" onClick={() => { void runControl('cancel'); }}>{current?.cancel_requested ? 'Cancel again' : 'Cancel task'}</button>}
      {canRetry && <button type="button" aria-describedby={abandonment ? retryWarningId : undefined} onClick={() => runControl('retry')}>{retryLabel(current)}</button>}
      {hasHold && <button type="button" onClick={() => { onSelectTask(task.task_id); onOpenBoard(); }}>Rule on it</button>}
    </div>
    {actionMatches && taskActions.receipt && !taskActions.error && <p className="dagJobs__status" role="status">{controlDispositionText(taskActions.receipt.disposition)}</p>}
    {actionMatches && taskActions.error && <p className="dagJobs__error" role="alert"><CodedMessage text={taskActions.error} /></p>}
    {current?.operation_id && <div data-worker-controls=""><WorkerControlsDisclosure client={client} operationId={current.operation_id} terminal={terminalStates.has(current.state) || abandonment} /></div>}
    {current?.child.conversation_id && <DAGJobsCostCoverage client={client} attempt={current} />}
    <details open><summary>Attempts and results ({task.attempts.length})</summary>
      {task.attempts.map((attempt) => <Attempt key={attempt.attempt_id} client={client} agentName={agentName(agents, task.spec.standing_agent_id)} task={task} attempt={attempt} current={attempt.attempt_id === current?.attempt_id} taskById={taskById} opening={opening} openError={openError} onOpen={openChild} />)}
    </details>
  </section>;
}

function Attempt({ client, agentName: name, task, attempt, current, taskById, opening, openError, onOpen }: { readonly client: HostClient; readonly agentName: string; readonly task: DAGTaskSnapshot; readonly attempt: DAGAttemptSnapshot; readonly current: boolean; readonly taskById: ReadonlyMap<string, DAGTaskSnapshot>; readonly opening: string | null; readonly openError: { readonly conversationId: string; readonly message: string } | null; readonly onOpen: (id: string) => Promise<void> }) {
  return <article className="dagJobs__attempt"><h4>{current ? 'Current attempt' : 'Earlier attempt'}</h4>
    <p className="dagJobs__ids"><StatusIndicator state={indicator(attempt.state)} />{turnText(attempt) && ` · ${turnText(attempt)}`} · started {dateText(attempt.created_at)}</p>
    <button type="button" disabled={!attempt.child.conversation_id || opening !== null} onClick={() => { void onOpen(attempt.child.conversation_id); }}>{opening === attempt.child.conversation_id ? 'Opening child conversation…' : 'Open child conversation'}</button>
    {openError && openError.conversationId === attempt.child.conversation_id && <p className="dagJobs__error" role="alert"><CodedMessage text={openError.message} /></p>}
    {attempt.cancel_requested && <p>Cancellation requested.</p>}
    {attempt.worktree && <p className="dagJobs__ids">Worktree {worktreeOfferLabel(attempt.worktree.state, attempt.worktree.error, reasonText(attempt.worktree.state).toLowerCase())} · branch {attempt.worktree.branch}{attempt.worktree.error ? ` · ${attempt.worktree.error}` : ''}</p>}
    <ReviewEvidence attempt={attempt} className="dagJobs__ids" />
    {attempt.reports && attempt.reports.length > 0 && <section aria-label="Worker reports"><h5>Worker reports</h5><ul className="dagJobs__reports">{attempt.reports.map((report) => <li key={report.sequence}><strong>{report.kind === 'completed' ? 'Completed' : 'Suggested next'}</strong> · {dateText(report.created_at)}<br />{report.text}</li>)}</ul></section>}
    {attempt.dependencies.length > 0 && <p className="dagJobs__ids">Uses results from: {attempt.dependencies.map((dependency) => { const source = taskById.get(dependency.task_id); return `${source ? taskTitle(source) : 'a task no longer listed'} (${attemptName(source, dependency.attempt_id)})`; }).join('; ')}</p>}
    {attempt.results.length > 0 && <ul className="dagJobs__results">{attempt.results.map((result) => <li key={result.result_id}><ChildResultProse client={client} result={result} child={attempt.child} agentName={name} title={taskTitle(task)} onOpenConversation={onOpen} /></li>)}</ul>}
  </article>;
}

import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGAgentSummary, DAGAttemptSnapshot, DAGRunSnapshot, DAGTaskCommand, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { ReviewEvidence } from '../dag/ReviewEvidence';
import { ReviewHoldPanel } from '../dag/ReviewHoldPanel';
import WorkerControlsDisclosure from '../worker-control/WorkerControlsDisclosure';
import { ChildResultProse } from './ChildResultProse';
import { DAGJobsCostCoverage } from './DAGJobsCostCoverage';
import { agentName, dateText, indicator } from './DAGJobsShared';
import type { DAGTaskActions } from './useDAGTaskActions';
import { controlPlaneError } from './useControlPlane';
import { reasonText } from './reasonText';

const terminalStates = new Set(['completed', 'failed', 'cancelled']);
const isLocalAbandonment = (attempt: DAGAttemptSnapshot | undefined) => attempt?.state === 'interrupted'
  ? attempt.results.find((result) => (result.source.kind === 'native_local_abandon' || result.source.kind === 'ordinary_local_abandon') && result.outcome === 'interrupted' && result.source.operation_id === attempt.operation_id)
  : undefined;
const taskTitle = (task: DAGTaskSnapshot): string => task.spec.title || task.spec.key;
/** "attempt 2" for an attempt id of the task, or "earlier attempt" when it is no longer listed. */
const attemptName = (task: DAGTaskSnapshot | undefined, attemptId: string): string => {
  const ordinal = task?.attempts.find((attempt) => attempt.attempt_id === attemptId)?.ordinal;
  return ordinal === undefined ? 'earlier attempt' : `attempt ${ordinal}`;
};

export function DAGJobsTaskDetails({ client, run, task, agents, stopRequested, hasHold, taskActions, stale, onOpenConversation, onOpenBoard, onSelectTask }: {
  readonly client: HostClient; readonly run: DAGRunSnapshot; readonly task: DAGTaskSnapshot; readonly agents: readonly DAGAgentSummary[]; readonly stopRequested: boolean;
  readonly hasHold: boolean; readonly taskActions: DAGTaskActions; readonly stale: boolean;
  readonly onOpenConversation: (conversationId: string) => Promise<void>; readonly onOpenBoard: () => void; readonly onSelectTask: (taskId: string) => void;
}) {
  const current = task.attempts.find((attempt) => attempt.attempt_id === task.current_attempt_id);
  const abandonment = isLocalAbandonment(current);
  const [acknowledged, setAcknowledged] = useState(false);
  const [opening, setOpening] = useState<string | null>(null);
  const [openError, setOpenError] = useState<{ readonly conversationId: string; readonly message: string } | null>(null);
  const localSourceAttempt = abandonment ? current?.attempt_id ?? '' : '';
  const localSourceOperation = abandonment?.source.operation_id ?? '';
  const localSourceReceipt = abandonment?.source.receipt_id ?? '';
  useEffect(() => { setAcknowledged(false); }, [localSourceAttempt, localSourceOperation, localSourceReceipt]);
  const actionMatches = taskActions.scope === null || (taskActions.scope.run_id === run.run_id && taskActions.scope.task_id === task.task_id);
  const busy = taskActions.pending || taskActions.unanswered;
  // A held attempt is cancelled through its hold ruling (Rule on it), not this
  // button too: two affordances for the same cancel_requested effect (see
  // dag-worker-hold.v1.md) is confusing, not extra safety.
  const canCancel = !stale && current !== undefined && ['pending', 'ready', 'running', 'held'].includes(current.state) && !current.cancel_requested && !stopRequested && !hasHold;
  const canRetry = !stale && abandonment === undefined && current !== undefined && ['failed', 'cancelled'].includes(current.state) && !stopRequested;
  const localRetry = current && abandonment ? { source_attempt_id: current.attempt_id, source_operation_id: abandonment.source.operation_id, receipt_id: abandonment.source.receipt_id, native: abandonment.source.kind === 'native_local_abandon' } : undefined;
  const runControl = (action: 'cancel' | 'retry', acknowledged = false) => {
    if (!current) return;
    const command: DAGTaskCommand = { command_id: crypto.randomUUID(), action, run_id: run.run_id, task_id: task.task_id, expected_attempt_id: current.attempt_id,
      ...(acknowledged && localRetry ? { acknowledge_unknown_outcome: true, expected_source_operation_id: localRetry.source_operation_id, ...(localRetry.native ? { native_abandon_receipt_id: localRetry.receipt_id } : { orphan_release_receipt_id: localRetry.receipt_id }) } : {}) };
    void taskActions.issue(command);
  };
  const openChild = async (conversationId: string) => {
    setOpening(conversationId); setOpenError(null);
    try { await onOpenConversation(conversationId); }
    catch (cause) { setOpenError({ conversationId, message: controlPlaneError(cause) }); }
    finally { setOpening(null); }
  };
  const taskById = new Map(run.tasks.map((item) => [item.task_id, item]));
  return <section className="dagJobs__details" aria-label={`Task details for ${taskTitle(task)}`}>
    <div className="dagJobs__detailsHeader"><div><StatusIndicator state={indicator(task.state)} /><h3>{taskTitle(task)}</h3></div></div>
    <ReviewHoldPanel client={client} runId={run.run_id} task={task} className="dagJobs__ids" />
    {task.reason && task.reason !== task.state && !task.review_hold && <p title={task.reason}>Reason: {reasonText(task.reason)}</p>}
    <dl className="dagJobs__facts"><dt>Key</dt><dd>{task.spec.key}</dd><dt>Depends on</dt><dd>{task.spec.depends_on.length ? task.spec.depends_on.join(', ') : 'none observed'}</dd>{task.spec.reviews && <><dt>Reviews</dt><dd>{task.spec.reviews}</dd></>}</dl>
    <p className="dagJobs__instructions">{task.spec.instructions}</p>
    <div className="dagJobs__actions">
      {canCancel && <button type="button" disabled={busy} onClick={() => { void runControl('cancel'); }}>Cancel current attempt</button>}
      {canRetry && <button type="button" disabled={busy} onClick={() => { void runControl('retry'); }}>Start fresh retry</button>}
      {localRetry && <label><input type="checkbox" checked={acknowledged} disabled={busy} onChange={(event) => setAcknowledged(event.target.checked)} /> I acknowledge the remote outcome remains unobserved.</label>}
      {localRetry && <details><summary>Unobserved outcome retry evidence</summary><p>This task’s {attemptName(task, localRetry.source_attempt_id)} was released here{localRetry.native ? ' from its native agent' : ''} before its remote outcome was observed. Retry creates a new task attempt.</p></details>}
      {localRetry && <button type="button" disabled={busy || stale || !acknowledged || stopRequested} onClick={() => { runControl('retry', true); }}>Retry as new task</button>}
      {hasHold && <button type="button" onClick={() => { onSelectTask(task.task_id); onOpenBoard(); }}>Rule on it</button>}
    </div>
    {actionMatches && taskActions.error && <p className="dagJobs__error" role="alert"><CodedMessage text={taskActions.error} /> {taskActions.unanswered ? 'The original command is retained; check it before retrying.' : ''}</p>}
    {actionMatches && taskActions.pending && <p className="dagJobs__status" role="status">Task control request sent; waiting for the saved reply.</p>}
    {!actionMatches && busy && <p className="dagJobs__status" role="status">A control request for {taskActions.scope?.run_id === run.run_id && taskActions.scope ? taskById.get(taskActions.scope.task_id)?.spec.title || 'another task' : 'a task in another run'} is still unresolved. Its original command is retained.</p>}
    {!actionMatches && taskActions.unanswered && <button type="button" disabled={stale} onClick={() => { void taskActions.recover(); }}>Check that original task control command</button>}
    {actionMatches && taskActions.unanswered && <button type="button" disabled={stale} onClick={() => { void taskActions.recover(); }}>Check original task control command</button>}
    {current?.operation_id && <WorkerControlsDisclosure client={client} operationId={current.operation_id} terminal={terminalStates.has(current.state) || abandonment !== undefined} />}
    {current?.child.conversation_id && <DAGJobsCostCoverage client={client} attempt={current} />}
    <details open><summary>Attempts, results, and dependency evidence ({task.attempts.length})</summary>
      {task.attempts.map((attempt) => <Attempt key={attempt.attempt_id} client={client} agentName={agentName(agents, task.spec.standing_agent_id)} task={task} attempt={attempt} current={attempt.attempt_id === current?.attempt_id} taskById={taskById} opening={opening} openError={openError} onOpen={openChild} />)}
    </details>
  </section>;
}

function Attempt({ client, agentName: name, task, attempt, current, taskById, opening, openError, onOpen }: { readonly client: HostClient; readonly agentName: string; readonly task: DAGTaskSnapshot; readonly attempt: DAGAttemptSnapshot; readonly current: boolean; readonly taskById: ReadonlyMap<string, DAGTaskSnapshot>; readonly opening: string | null; readonly openError: { readonly conversationId: string; readonly message: string } | null; readonly onOpen: (id: string) => Promise<void> }) {
  const retry = attempt.ordinary_orphan_retry ?? attempt.native_abandon_retry;
  return <article className="dagJobs__attempt"><h4>{current ? 'Current ' : 'Historical '}attempt · {attempt.ordinal}</h4>
    <p className="dagJobs__ids"><StatusIndicator state={indicator(attempt.state)} /> · started {dateText(attempt.created_at)}</p>
    <button type="button" disabled={!attempt.child.conversation_id || opening !== null} onClick={() => { void onOpen(attempt.child.conversation_id); }}>{opening === attempt.child.conversation_id ? 'Opening child conversation…' : 'Open child conversation'}</button>
    {openError && openError.conversationId === attempt.child.conversation_id && <p className="dagJobs__error" role="alert"><CodedMessage text={openError.message} /></p>}
    {attempt.cancel_requested && <p>Cancellation requested{attempt.cancel_response ? ` · ${attempt.cancel_response}` : ''}; source outcome remains authoritative.</p>}
    {retry && <details><summary>Retry source · unobserved outcome acknowledged</summary><p>This attempt retried this task’s {attemptName(task, retry.source_attempt_id)} and started fresh; the original remote outcome remains unobserved.</p></details>}
    {attempt.worktree && <p className="dagJobs__ids">Worktree {reasonText(attempt.worktree.state).toLowerCase()} · branch {attempt.worktree.branch}{attempt.worktree.error ? ` · ${attempt.worktree.error}` : ''}</p>}
    <ReviewEvidence attempt={attempt} className="dagJobs__ids" />
    {attempt.reports && attempt.reports.length > 0 && <section aria-label="Worker reports"><h5>Worker reports</h5><ul className="dagJobs__reports">{attempt.reports.map((report) => <li key={report.sequence}><strong>{report.kind === 'completed' ? 'Completed' : 'Suggested next'}</strong> · {dateText(report.created_at)}<br />{report.text}</li>)}</ul></section>}
    {attempt.dependencies.length > 0 && <p className="dagJobs__ids">Uses results from: {attempt.dependencies.map((dependency) => { const source = taskById.get(dependency.task_id); return `${source ? taskTitle(source) : 'a task no longer listed'} (${attemptName(source, dependency.attempt_id)})`; }).join('; ')}</p>}
    <ul className="dagJobs__results">{attempt.results.length === 0 ? <li>No result observed.</li> : attempt.results.map((result) => <li key={result.result_id}><ChildResultProse client={client} result={result} child={attempt.child} agentName={name} title={taskTitle(task)} onOpenConversation={onOpen} /></li>)}</ul>
  </article>;
}

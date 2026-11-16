import { Fragment, useState, type ReactNode } from 'react';
import type { DAGAgentSummary, DAGHoldSnapshot, DAGRunSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { CodedMessage } from '../shell/CodedMessage';
import { agentName, elapsedRunning, elapsedText, indicator, isActiveHold, shortId, stateTone, taskSearchMatches, taskShownState, taskStateLabel } from './DAGJobsShared';
import type { HostClient } from '../bridge/client';
import { DAGJobsResultCell } from './DAGJobsResultCell';
import { childResultTextKey } from './childResultTextReader';
import { reasonText } from './reasonText';
import { controlPlaneError } from './useControlPlane';
import { useNow } from './useNow';

export interface DAGJobsTaskTableProps {
  readonly client: HostClient;
  readonly active: boolean;
  readonly run: DAGRunSnapshot;
  /** The run's agent summaries, for the Agent column's display names. */
  readonly agents: readonly DAGAgentSummary[];
  readonly holds: readonly DAGHoldSnapshot[];
  readonly selectedTaskId: string;
  readonly onSelectTask: (id: string) => void;
  readonly onOpenBoard: () => void;
  readonly onOpenConversation: (conversationId: string) => Promise<void>;
  /** Same text as the run-list search; filters this already-loaded run's tasks by title/key/ID. */
  readonly search: string;
  /** The selected task's details, shown inside its expanded row. */
  readonly details?: ReactNode;
}

/**
 * Table view of a run's tasks. Selecting a row expands it in place; the expanded row carries the hold, the
 * inline actions and the task details.
 */
export function DAGJobsTaskTable({ client, active, run, agents, holds, selectedTaskId, onSelectTask, onOpenBoard, onOpenConversation, search, details }: DAGJobsTaskTableProps) {
  const [opening, setOpening] = useState<string | null>(null);
  const [openError, setOpenError] = useState<{ readonly conversationId: string; readonly message: string } | null>(null);
  const now = useNow(run.tasks.some((task) => task.current_attempt_id !== undefined && elapsedRunning(task.state)));
  const openTab = async (conversationId: string) => {
    setOpening(conversationId); setOpenError(null);
    try { await onOpenConversation(conversationId); }
    catch (cause) { setOpenError({ conversationId, message: controlPlaneError(cause) }); }
    finally { setOpening(null); }
  };
  const tasks = run.tasks.filter((task) => taskSearchMatches(task.spec.title, task.spec.key, task.task_id, search));
  return <div className="dagJobs__tableWrap"><table><caption>Tasks in {run.title || run.run_id}</caption><thead><tr><th scope="col">Task</th><th scope="col">Agent</th><th scope="col">State</th><th scope="col">Result</th><th scope="col">Elapsed</th></tr></thead><tbody>{tasks.length === 0 ? <tr><td colSpan={5}>No task matches this search.</td></tr> : tasks.map((task) => {
    const attempt = task.attempts.find((item) => item.attempt_id === task.current_attempt_id);
    const result = attempt?.results.find((item) => item.result_id === task.effective_result_id);
    const ended = (result ?? attempt?.results[attempt.results.length - 1])?.observed_at;
    const target = result && attempt ? { result, child: attempt.child } : undefined;
    const hold = task.current_attempt_id === undefined ? undefined : holds.find((item) => item.run_id === run.run_id && item.task_id === task.task_id && item.attempt_id === task.current_attempt_id);
    const conversationId = attempt?.child.conversation_id;
    const hasHoldAction = hold !== undefined && isActiveHold(hold.state);
    const hasActions = hasHoldAction || Boolean(conversationId) || run.log_export !== undefined;
    const shown = taskShownState(task);
    const gate = task.gated_by ? run.tasks.find((item) => item.task_id === task.gated_by) : undefined;
    const waitingOn = task.state === 'pending' || task.state === 'ready'
      ? task.spec.depends_on.map((key) => run.tasks.find((item) => item.spec.key === key)).find((dependency) => dependency !== undefined && dependency.state !== 'completed')
      : undefined;
    return <Fragment key={task.task_id}>
      <tr className={task.task_id === selectedTaskId ? 'dagJobs__row--selected' : ''}>
        <th scope="row"><button type="button" onClick={() => onSelectTask(task.task_id)} aria-pressed={task.task_id === selectedTaskId}><span className="dagJobs__taskGlyph"><StatusIndicator state={indicator(shown)} showWord={false} /></span><span className="dagJobs__taskName">{task.spec.title || task.spec.key}</span></button></th>
        <td>{task.spec.standing_agent_id ? agentName(agents, task.spec.standing_agent_id) : 'not set'}</td>
        <td data-tone={stateTone(shown)}><span className="dagJobs__stateWord">{taskStateLabel(shown)}</span></td>
        {target ? <DAGJobsResultCell key={childResultTextKey(target)} client={client} target={target} active={active} />
          : shown === 'gated' && gate ? <td><span className="dagJobs__muted">gated on {gate.spec.title || gate.spec.key}</span></td>
          : waitingOn ? <td><span className="dagJobs__muted">waiting on {waitingOn.spec.title || waitingOn.spec.key}</span></td>
            : <td><span className="dagJobs__muted">—</span></td>}
        <td className="dagJobs__mono">{elapsedText(attempt?.created_at, task.state, ended, now)}</td>
      </tr>
      {task.task_id === selectedTaskId && <tr className="dagJobs__expandedRow"><td colSpan={5}><div className="dagJobs__expanded">
        {task.reason && task.reason !== task.state && !task.review_hold && <strong title={task.reason}>{reasonText(task.reason)}</strong>}
        {hold ? <><span>Hold generation {hold.generation} · worker session {shortId(hold.child.conversation_id)}</span><p>{hold.question}</p>{hold.evidence && <pre>{hold.evidence}</pre>}</> : task.review_hold ? <p>{task.review_hold.summary}</p> : task.state === 'held' ? <p>No active hold evidence is present in this host observation. Settled hold details are available from Worker holds with “Show settled history.”</p> : null}
        {hasActions && <div className="dagJobs__actions">
          {hasHoldAction && <button type="button" className="dagJobs__ruleOnIt" onClick={() => { onSelectTask(task.task_id); onOpenBoard(); }}>Rule on it</button>}
          {conversationId && <button type="button" disabled={opening !== null} onClick={() => { void openTab(conversationId); }}>{opening === conversationId ? 'Opening tab…' : 'Open tab'}</button>}
          {run.log_export && <button type="button" onClick={() => { void navigator.clipboard?.writeText(run.log_export!.path).catch(() => undefined); }}>Copy log path</button>}
        </div>}
        {openError && openError.conversationId === conversationId && <p className="dagJobs__error" role="alert"><CodedMessage text={openError.message} /></p>}
        {details}
      </div></td></tr>}
    </Fragment>;
  })}</tbody></table></div>;
}

export default DAGJobsTaskTable;

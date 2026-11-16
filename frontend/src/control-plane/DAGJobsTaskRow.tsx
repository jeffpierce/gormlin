import { Fragment, type ReactNode } from 'react';
import type { DAGAgentSummary, DAGHoldSnapshot, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import type { HostClient } from '../bridge/client';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { useRowMenu } from '../primitives/menu';
import type { RowMenuItem } from '../primitives/menu/rowMenuTypes';
import { CodedMessage } from '../shell/CodedMessage';
import { agentName, elapsedText, indicator, isActiveHold, shortId, stateTone, taskShownState, taskStateLabel } from './DAGJobsShared';
import { DAGJobsResultCell } from './DAGJobsResultCell';
import { childResultTextKey } from './childResultTextReader';
import { reasonText } from './reasonText';
import { copyFromRowMenu } from './rowMenuActions';
import type { TaskRowOpen } from './taskMenuItems';

export interface DAGJobsTaskRowProps {
  readonly client: HostClient;
  readonly active: boolean;
  readonly run: DAGRunSnapshot;
  readonly task: DAGTaskSnapshot;
  readonly agents: readonly DAGAgentSummary[];
  readonly holds: readonly DAGHoldSnapshot[];
  readonly selected: boolean;
  readonly now: number;
  readonly onSelectTask: (id: string) => void;
  readonly onOpenBoard: () => void;
  /** The table's Open tab: one opening at a time, with its error shown under the expanded row. */
  readonly opening: string | null;
  readonly openTab: (conversationId: string) => void;
  readonly openError: { readonly conversationId: string; readonly message: string } | null;
  readonly details?: ReactNode;
  /** The task's menu items, bound by the surface; absent where the surface offers no menu. */
  readonly menuFor?: (task: DAGTaskSnapshot, row: TaskRowOpen) => RowMenuItem[];
}

/** One task in the Jobs table; selecting it expands it in place with its hold, inline actions and details. */
export function DAGJobsTaskRow({ client, active, run, task, agents, holds, selected, now, onSelectTask, onOpenBoard, opening, openTab, openError, details, menuFor }: DAGJobsTaskRowProps) {
  const title = task.spec.title || task.spec.key;
  const menu = useRowMenu({ surface: 'jobs', kind: 'task', state: task.state, id: task.task_id, label: `Task actions for ${title}` },
    menuFor?.(task, { opening: opening !== null, open: openTab }) ?? []);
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
  return <Fragment>
    <tr className={selected ? 'dagJobs__row--selected' : ''} {...menu.rowProps}>
      <th scope="row"><button type="button" onClick={() => onSelectTask(task.task_id)} aria-pressed={selected} {...(menuFor ? menu.triggerProps : {})}><span className="dagJobs__taskGlyph"><StatusIndicator state={indicator(shown)} showWord={false} /></span><span className="dagJobs__taskName">{title}</span></button>{menu.element}</th>
      <td>{task.spec.standing_agent_id ? agentName(agents, task.spec.standing_agent_id) : 'not set'}</td>
      <td data-tone={stateTone(shown)}><span className="dagJobs__stateWord">{taskStateLabel(shown)}</span></td>
      {target ? <DAGJobsResultCell key={childResultTextKey(target)} client={client} target={target} active={active} />
        : shown === 'gated' && gate ? <td><span className="dagJobs__muted">gated on {gate.spec.title || gate.spec.key}</span></td>
        : waitingOn ? <td><span className="dagJobs__muted">waiting on {waitingOn.spec.title || waitingOn.spec.key}</span></td>
          : <td><span className="dagJobs__muted">—</span></td>}
      <td className="dagJobs__mono">{elapsedText(attempt?.created_at, task.state, ended, now)}</td>
    </tr>
    {selected && <tr className="dagJobs__expandedRow"><td colSpan={5}><div className="dagJobs__expanded">
      {task.reason && task.reason !== task.state && !task.review_hold && <strong title={task.reason}>{reasonText(task.reason)}</strong>}
      {hold ? <><span>Hold generation {hold.generation} · worker session {shortId(hold.child.conversation_id)}</span><p>{hold.question}</p>{hold.evidence && <pre>{hold.evidence}</pre>}</> : task.review_hold ? <p>{task.review_hold.summary}</p> : task.state === 'held' ? <p>No active hold evidence is present in this host observation. Settled hold details are available from Worker holds with “Show settled history.”</p> : null}
      {hasActions && <div className="dagJobs__actions">
        {hasHoldAction && <button type="button" className="dagJobs__ruleOnIt" onClick={() => { onSelectTask(task.task_id); onOpenBoard(); }}>Rule on it</button>}
        {conversationId && <button type="button" disabled={opening !== null} onClick={() => { openTab(conversationId); }}>{opening === conversationId ? 'Opening tab…' : 'Open tab'}</button>}
        {run.log_export && <button type="button" onClick={() => copyFromRowMenu(run.log_export!.path, 'log path', 'jobs')}>Copy log path</button>}
      </div>}
      {openError && openError.conversationId === conversationId && <p className="dagJobs__error" role="alert"><CodedMessage text={openError.message} /></p>}
      {details}
    </div></td></tr>}
  </Fragment>;
}

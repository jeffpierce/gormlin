import { useState, type ReactNode } from 'react';
import type { DAGAgentSummary, DAGHoldSnapshot, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { elapsedRunning, taskSearchMatches } from './DAGJobsShared';
import type { HostClient } from '../bridge/client';
import type { RowMenuItem } from '../primitives/menu/rowMenuTypes';
import { controlPlaneError } from './useControlPlane';
import { useNow } from './useNow';
import { DAGJobsTaskRow } from './DAGJobsTaskRow';
import type { TaskRowOpen } from './taskMenuItems';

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
  /** Each task row's menu items, bound by the surface. */
  readonly menuFor?: (task: DAGTaskSnapshot, row: TaskRowOpen) => RowMenuItem[];
}

/**
 * Table view of a run's tasks. Selecting a row expands it in place; the expanded row carries the hold, the
 * inline actions and the task details.
 */
export function DAGJobsTaskTable({ client, active, run, agents, holds, selectedTaskId, onSelectTask, onOpenBoard, onOpenConversation, search, details, menuFor }: DAGJobsTaskTableProps) {
  const [opening, setOpening] = useState<string | null>(null);
  const [openError, setOpenError] = useState<{ readonly conversationId: string; readonly message: string } | null>(null);
  // Elapsed shows seconds; it ticks only while the table is on screen (active) and a task's time still runs.
  const now = useNow(active && run.tasks.some((task) => task.current_attempt_id !== undefined && elapsedRunning(task.state)));
  const openTab = async (conversationId: string) => {
    setOpening(conversationId); setOpenError(null);
    try { await onOpenConversation(conversationId); }
    catch (cause) { setOpenError({ conversationId, message: controlPlaneError(cause) }); }
    finally { setOpening(null); }
  };
  const tasks = run.tasks.filter((task) => taskSearchMatches(task.spec.title, task.spec.key, task.task_id, search));
  // A run with no tasks yet draws no empty table.
  if (run.tasks.length === 0) return null;
  return <div className="dagJobs__tableWrap"><table><caption>Tasks in {run.title || run.run_id}</caption><thead><tr><th scope="col">Task</th><th scope="col">Agent</th><th scope="col">State</th><th scope="col">Result</th><th scope="col">Elapsed</th></tr></thead><tbody>{tasks.length === 0 ? <tr><td colSpan={5}>No task matches this search.</td></tr> : tasks.map((task) =>
    <DAGJobsTaskRow key={task.task_id} client={client} active={active} run={run} task={task} agents={agents} holds={holds} selected={task.task_id === selectedTaskId} now={now}
      onSelectTask={onSelectTask} onOpenBoard={onOpenBoard} opening={opening} openTab={(id) => { void openTab(id); }} openError={openError}
      details={task.task_id === selectedTaskId ? details : undefined} menuFor={menuFor} />)}</tbody></table></div>;
}

export default DAGJobsTaskTable;

import type { DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { reasonText } from './reasonText';

const BLOCKERS: Readonly<Record<string, string>> = { failed: 'failed', cancelled: 'was cancelled', interrupted: 'was interrupted' };

const names = (items: readonly string[]): string => items.length < 3 ? items.join(' and ') : `${items.slice(0, -1).join(', ')}, and ${items[items.length - 1]}`;

/** A task is named by its title; the key is the fallback for an untitled task. */
const taskName = (task: DAGTaskSnapshot): string => task.spec.title || task.spec.key;

/** Says why a held run with no worker question waits: which tasks failed, were cancelled or interrupted, and which unfinished tasks depend on them (directly or through other waiting tasks). */
export function stuckRunText(tasks: readonly DAGTaskSnapshot[]): string {
  const blockers = tasks.filter((task) => task.state in BLOCKERS);
  if (blockers.length === 0) {
    const waitingToStart = tasks.find((task) => task.state === 'held' && task.reason && task.reason !== 'operator_wait');
    return waitingToStart ? waitingToStart.review_hold?.summary ?? `${taskName(waitingToStart)} is waiting to start. ${reasonText(waitingToStart.reason ?? '')}.` : 'No task is running and the run has not finished.';
  }
  const stopped = new Set(blockers.map((task) => task.spec.key));
  const waiting: string[] = [];
  for (let grew = true; grew;) {
    grew = false;
    for (const task of tasks) {
      if ((task.state === 'pending' || task.state === 'held') && !stopped.has(task.spec.key) && task.spec.depends_on.some((key) => stopped.has(key))) {
        stopped.add(task.spec.key); waiting.push(taskName(task)); grew = true;
      }
    }
  }
  const groups = (['failed', 'cancelled', 'interrupted'] as const)
    .map((state) => ({ state, labels: blockers.filter((task) => task.state === state).map(taskName) })).filter((group) => group.labels.length > 0);
  const cause = groups.map((group) => `${names(group.labels)} ${group.labels.length === 1 ? BLOCKERS[group.state] : BLOCKERS[group.state].replace('was', 'were')}`).join(' and ');
  if (waiting.length === 0) return `${cause}.`;
  return `${cause}; ${names(waiting)} ${waiting.length === 1 ? 'waits' : 'wait'} on ${blockers.length === 1 ? 'it' : 'them'}.`;
}

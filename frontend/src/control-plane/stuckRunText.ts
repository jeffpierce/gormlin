import type { DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { reasonText } from './reasonText';

/** What a blocking task did, for one task and for several. */
const BLOCKERS: Readonly<Record<string, readonly [string, string]>> = {
  failed: ['failed', 'failed'], cancelled: ['was cancelled', 'were cancelled'], interrupted: ['stopped before it finished', 'stopped before they finished'],
};

const names = (items: readonly string[]): string => items.length < 3 ? items.join(' and ') : `${items.slice(0, -1).join(', ')}, and ${items[items.length - 1]}`;

/** A task is named by its title; the key is the fallback for an untitled task. */
const taskName = (task: DAGTaskSnapshot): string => task.spec.title || task.spec.key;

/** Says why a held run with no worker question waits: which tasks failed, were cancelled or stopped before they finished, and which unfinished tasks depend on them (directly or through other waiting tasks). */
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
  const cause = groups.map((group) => `${names(group.labels)} ${BLOCKERS[group.state]![group.labels.length === 1 ? 0 : 1]}`).join(' and ');
  if (waiting.length === 0) return `${cause}.`;
  return `${cause}; ${names(waiting)} ${waiting.length === 1 ? 'waits' : 'wait'} on ${blockers.length === 1 ? 'it' : 'them'}.`;
}

/** The host's cause tokens for an attempt that was running when Gormlin closed. */
const cutByRestart = (task: DAGTaskSnapshot): boolean => /(gormlin_restarted_child_unfinished|host_shutdown)$/.test(task.reason ?? '');

/**
 * The words for a run whose tasks stopped before they finished: the sentence, and the
 * label of the one Retry that starts every one of them again. `cut` is the interrupted tasks that can be retried.
 * The sentence names a restart only when the host recorded that cause.
 */
export function interruptedRetryText(cut: readonly DAGTaskSnapshot[]): { readonly text: string; readonly label: string } | undefined {
  if (cut.length === 0) return undefined;
  if (cut.length > 1) return { text: cut.every(cutByRestart) ? `Cut off by a restart while ${cut.length} tasks were running.` : `${cut.length} tasks stopped before they finished.`, label: `Retry ${cut.length} interrupted tasks` };
  const name = taskName(cut[0]!);
  return { text: cutByRestart(cut[0]!) ? `Cut off by a restart while ${name} was running.` : `${name} stopped before it finished.`, label: `Retry ${name}` };
}

import type { DAGTaskSnapshot } from '../bridge/generated/dag.gen';

/** When a task's completion was observed: its latest result. Empty when the host reported none. */
export function taskCompletedAt(task: DAGTaskSnapshot): string {
  let latest = '';
  for (const attempt of task.attempts) {
    for (const result of attempt.results) {
      if (result.observed_at !== undefined && result.observed_at > latest) latest = result.observed_at;
    }
  }
  return latest;
}

function list(names: readonly string[]): string {
  return names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;
}

/**
 * The polite line for tasks of one run that completed since the last read. It names tasks by
 * their titles, at most three; a task without a title, or the rest, is counted.
 */
export function taskCompletionText(tasks: readonly DAGTaskSnapshot[], runTitle: string): string {
  const titles = tasks.map((task) => task.spec.title.trim()).filter((title) => title !== '').slice(0, 3);
  const rest = tasks.length - titles.length;
  if (titles.length === 0) return taskCountText(tasks.length, runTitle);
  if (tasks.length === 1) return `Task completed: ${titles[0]}.`;
  return rest > 0 ? `Tasks completed: ${titles.join(', ')} and ${rest} more.` : `Tasks completed: ${list(titles)}.`;
}

/** The line when the run's tasks could not be read: the count and the run, never an id. */
export function taskCountText(count: number, runTitle: string): string {
  const where = runTitle.trim() === '' ? '' : ` in ${runTitle.trim()}`;
  return count === 1 ? `A task completed${where}.` : `${count} tasks completed${where}.`;
}

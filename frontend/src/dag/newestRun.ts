import type { DAGRunSummary } from '../bridge/generated/dag.gen';

// The default run is the newest by its own created_at stamp, the only
// timestamp a run summary carries. The host pages runs by sequence, which is
// not a creation clock. A stamp that does not parse never outranks one that
// does; equal stamps keep the host's page order.
const createdAt = (run: DAGRunSummary): number => {
  const parsed = Date.parse(run.created_at);
  return Number.isNaN(parsed) ? -Infinity : parsed;
};

export const newestRun = (runs: readonly DAGRunSummary[]): DAGRunSummary | undefined =>
  runs.reduce<DAGRunSummary | undefined>((best, run) => best === undefined || createdAt(run) > createdAt(best) ? run : best, undefined);

/** Run states the host reports while a run has work under way or waiting on a ruling. */
export const liveRunStates: ReadonlySet<string> = new Set(['pending', 'ready', 'running', 'held']);

export type DefaultRunReason = 'live' | 'kept' | 'newest';

/**
 * The run shown before the operator picks one: the newest live run; with no live run, the current default while
 * the page still lists it, so a run that just finished stays in view; otherwise the newest run.
 */
export const defaultRun = (runs: readonly DAGRunSummary[], currentRunId: string): { readonly run: DAGRunSummary; readonly reason: DefaultRunReason } | undefined => {
  const live = newestRun(runs.filter((run) => liveRunStates.has(run.state)));
  if (live) return { run: live, reason: 'live' };
  const kept = currentRunId ? runs.find((run) => run.run_id === currentRunId) : undefined;
  if (kept) return { run: kept, reason: 'kept' };
  const newest = newestRun(runs);
  return newest ? { run: newest, reason: 'newest' } : undefined;
};

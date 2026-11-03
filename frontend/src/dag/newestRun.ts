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

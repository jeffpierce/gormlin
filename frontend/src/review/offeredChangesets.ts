import type { DAGRunSnapshot } from '../bridge/generated/dag.gen';

const NONE: readonly string[] = [];

/**
 * The changesets the DAG run projection says its task-end worktree offers
 * published (attempt worktree state "offered" with its proposal id), sorted so
 * the set has one stable key. The host sets them in the same run mutation that
 * records the offer, so they arrive with the projection the Board already reads.
 */
export function offeredChangesetIds(run: DAGRunSnapshot | undefined): readonly string[] {
  const ids = new Set<string>();
  for (const task of run?.tasks ?? []) {
    for (const attempt of task.attempts) {
      if (attempt.worktree?.state === 'offered' && attempt.worktree.proposal_id) ids.add(attempt.worktree.proposal_id);
    }
  }
  return ids.size === 0 ? NONE : [...ids].sort();
}

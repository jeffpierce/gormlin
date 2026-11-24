import { useCallback, useEffect, useMemo, useState } from 'react';
import type { DAGRunSummary, DAGRunSummariesPage, DAGSnapshot } from '../bridge/generated/dag.gen';
import type { ControlPlane } from './useControlPlane';
import { runSearchMatches } from './DAGJobsShared';

type RunPage = Pick<DAGSnapshot, 'runs' | 'has_more' | 'next_before_sequence'> & Pick<DAGRunSummariesPage, 'authority_fallback' | 'next_before_run_id'>;

interface LoadedPage { readonly hasMore: boolean; readonly nextBeforeSequence?: number; readonly nextBeforeRunId?: string }
interface StoredObservation {
  readonly pageRuns: ReadonlyMap<string, DAGRunSummary>;
  readonly pages: ReadonlyMap<string, LoadedPage>;
}
const pageKey = (before?: number, runId?: string) => before === undefined ? 'newest' : `before:${before}:${runId ?? ''}`;
function completeChain(pages: ReadonlyMap<string, LoadedPage>): boolean {
  let key = pageKey(); const seen = new Set<string>();
  while (!seen.has(key)) {
    seen.add(key); const page = pages.get(key);
    if (!page) return false;
    if (!page.hasMore) return true;
    if (page.nextBeforeSequence === undefined) return false;
    key = pageKey(page.nextBeforeSequence, page.nextBeforeRunId);
  }
  return false;
}

/** Page cache and search state outlive the Jobs/Admin surface boundary. */
export function useDAGJobsRunListObservation(plane: ControlPlane) {
  const [stored, setStored] = useState<StoredObservation>(() => ({ pageRuns: new Map(), pages: new Map() }));
  const [search, setSearch] = useState('');
  const observePage = useCallback((snapshot: RunPage, before?: number, beforeRunId?: string) => {
    setStored((previous) => {
      const pageRuns = new Map(previous.pageRuns);
      const pages = new Map(previous.pages);
      // The page holds every run with a sequence below `before`, down to its last run when it has more:
      // a cached run in that range that the page no longer lists has been deleted. Older runs are outside it.
      const above = before ?? Number.POSITIVE_INFINITY;
      const floor = snapshot.has_more && snapshot.runs.length > 0 ? Math.min(...snapshot.runs.map((run) => run.sequence)) : Number.NEGATIVE_INFINITY;
      const listed = new Set(snapshot.runs.map((run) => run.run_id));
      if (!snapshot.authority_fallback) {
        for (const [id, run] of previous.pageRuns) if ((run.sequence < above || (run.sequence === above && beforeRunId !== undefined && id < beforeRunId)) && (run.sequence > floor || (run.sequence === floor && (snapshot.next_before_run_id === undefined || id >= snapshot.next_before_run_id))) && !listed.has(id)) pageRuns.delete(id);
        pages.set(pageKey(before, beforeRunId), { hasMore: snapshot.has_more, nextBeforeSequence: snapshot.next_before_sequence, nextBeforeRunId: snapshot.next_before_run_id });
      }
      for (const run of snapshot.runs) pageRuns.set(run.run_id, run);
      return { pageRuns, pages };
    });
  }, []);
  const observed = plane.stageJobs ? plane.runPage.page : plane.snapshot;
  const observedBefore = plane.stageJobs ? plane.runPage.observedBefore : plane.beforeSequence;
  const observedBeforeRunId = plane.stageJobs ? plane.runPage.observedBeforeRunId : undefined;
  useEffect(() => {
    if (observed) observePage(observed, observedBefore, observedBeforeRunId);
  }, [observePage, observed, observedBefore, observedBeforeRunId]);
  const pageRuns = stored.pageRuns;
  const coverageComplete = completeChain(stored.pages);
  const knownRuns = useMemo(() => pageRuns.size
    ? Array.from(pageRuns.values()).sort((left, right) => right.sequence - left.sequence)
    : observed?.runs ?? [], [pageRuns, observed]);
  const matches = useMemo(() => knownRuns.filter((run) => runSearchMatches(run, search)), [knownRuns, search]);
  return { knownRuns, coverageComplete, search, setSearch, matches, observePage };
}

export type DAGJobsRunListObservation = ReturnType<typeof useDAGJobsRunListObservation>;

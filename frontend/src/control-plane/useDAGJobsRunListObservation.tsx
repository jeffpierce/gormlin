import { useCallback, useEffect, useMemo, useState } from 'react';
import type { DAGRunSummary, DAGSnapshot } from '../bridge/generated/dag.gen';
import type { ControlPlane } from './useControlPlane';
import { runSearchMatches } from './DAGJobsShared';

interface LoadedPage { readonly hasMore: boolean; readonly nextBeforeSequence?: number }
interface StoredObservation {
  readonly pageRuns: ReadonlyMap<string, DAGRunSummary>;
  readonly pages: ReadonlyMap<string, LoadedPage>;
}
const pageKey = (before?: number) => before === undefined ? 'newest' : `before:${before}`;
function completeChain(pages: ReadonlyMap<string, LoadedPage>): boolean {
  let key = pageKey(); const seen = new Set<string>();
  while (!seen.has(key)) {
    seen.add(key); const page = pages.get(key);
    if (!page) return false;
    if (!page.hasMore) return true;
    if (page.nextBeforeSequence === undefined) return false;
    key = pageKey(page.nextBeforeSequence);
  }
  return false;
}

/** Page cache and search state outlive the Jobs/Admin surface boundary. */
export function useDAGJobsRunListObservation(plane: ControlPlane) {
  const [stored, setStored] = useState<StoredObservation>(() => ({ pageRuns: new Map(), pages: new Map() }));
  const [search, setSearch] = useState('');
  const observePage = useCallback((snapshot: DAGSnapshot, before?: number) => {
    setStored((previous) => {
      const pageRuns = new Map(previous.pageRuns);
      const pages = new Map(previous.pages);
      // QueryDAG returns the same bounded global page even
      // when it also includes the selected exact run in `snapshot.run`.
      // Cache only that page; the selected detail is not page membership.
      // The page holds every run with a sequence below `before`, down to its last run when it has more:
      // a cached run in that range that the page no longer lists has been deleted. Older runs are outside it.
      const above = before ?? Number.POSITIVE_INFINITY;
      const floor = snapshot.has_more && snapshot.runs.length > 0 ? Math.min(...snapshot.runs.map((run) => run.sequence)) : Number.NEGATIVE_INFINITY;
      const listed = new Set(snapshot.runs.map((run) => run.run_id));
      for (const [id, run] of previous.pageRuns) if (run.sequence < above && run.sequence >= floor && !listed.has(id)) pageRuns.delete(id);
      for (const run of snapshot.runs) pageRuns.set(run.run_id, run);
      pages.set(pageKey(before), { hasMore: snapshot.has_more, nextBeforeSequence: snapshot.next_before_sequence });
      return { pageRuns, pages };
    });
  }, []);
  useEffect(() => {
    if (plane.snapshot) observePage(plane.snapshot, plane.beforeSequence);
  }, [observePage, plane.snapshot, plane.beforeSequence]);
  const pageRuns = stored.pageRuns;
  const coverageComplete = completeChain(stored.pages);
  const knownRuns = useMemo(() => pageRuns.size
    ? Array.from(pageRuns.values()).sort((left, right) => right.sequence - left.sequence)
    : plane.snapshot?.runs ?? [], [pageRuns, plane.snapshot]);
  const matches = useMemo(() => knownRuns.filter((run) => runSearchMatches(run, search)), [knownRuns, search]);
  return { knownRuns, coverageComplete, search, setSearch, matches, observePage };
}

export type DAGJobsRunListObservation = ReturnType<typeof useDAGJobsRunListObservation>;

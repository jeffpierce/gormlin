import { useEffect, useMemo, useState } from 'react';
import type { DAGRunSummary } from '../bridge/dagWire';
import type { ControlPlane } from './useControlPlane';
import { runSearchMatches } from './DAGJobsShared';

interface LoadedPage { readonly hasMore: boolean; readonly nextBeforeSequence?: number }
interface StoredObservation {
  readonly scopeKey: string;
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
export function useDAGJobsRunListObservation(plane: ControlPlane, scopeKey: string) {
  const [stored, setStored] = useState<StoredObservation>(() => ({ scopeKey, pageRuns: new Map(), pages: new Map() }));
  const [search, setSearch] = useState('');
  useEffect(() => {
    const snapshot = plane.snapshot;
    if (!snapshot) return;
    setStored((previous) => {
      const pageRuns = new Map(previous.scopeKey === scopeKey ? previous.pageRuns : []);
      const pages = new Map(previous.scopeKey === scopeKey ? previous.pages : []);
      // QueryDAG returns the same principal-scoped bounded global page even
      // when it also includes the selected exact run in `snapshot.run`.
      // Cache only that page; the selected detail is not page membership.
      for (const run of snapshot.runs) pageRuns.set(run.run_id, run);
      pages.set(pageKey(plane.beforeSequence), { hasMore: snapshot.has_more, nextBeforeSequence: snapshot.next_before_sequence });
      return { scopeKey, pageRuns, pages };
    });
  }, [plane.snapshot, plane.beforeSequence, scopeKey]);
  const pageRuns = stored.scopeKey === scopeKey ? stored.pageRuns : new Map<string, DAGRunSummary>();
  const coverageComplete = stored.scopeKey === scopeKey && completeChain(stored.pages);
  const knownRuns = useMemo(() => pageRuns.size
    ? Array.from(pageRuns.values()).sort((left, right) => right.sequence - left.sequence)
    : plane.snapshot?.runs ?? [], [pageRuns, plane.snapshot]);
  const matches = useMemo(() => knownRuns.filter((run) => runSearchMatches(run, search)), [knownRuns, search]);
  return { knownRuns, coverageComplete, search, setSearch, matches };
}

export type DAGJobsRunListObservation = ReturnType<typeof useDAGJobsRunListObservation>;

import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewProposal } from '../bridge/generated/review.gen';
import { recordDiagnosticMetadata } from '../diagnostic/metadataRing';

const unique = (items: readonly ReviewProposal[]) => {
  const seen = new Set<string>();
  return items.filter((item) => seen.has(item.proposal_id) ? false : (seen.add(item.proposal_id), true));
};
const mergeLatest = (base: readonly ReviewProposal[], incoming: readonly ReviewProposal[]) => {
  const merged = new Map(base.map((item) => [item.proposal_id, item] as const));
  for (const item of incoming) merged.set(item.proposal_id, item);
  return [...merged.values()];
};
const validCursor = (cursor: unknown): cursor is string => typeof cursor === 'string' && /^[1-9]\d*$/.test(cursor);
const noteReviewPage = (runId: string, scope: string, outcome: string, count: number, hasMore: boolean, level: 'info' | 'warn' = 'info') =>
  recordDiagnosticMetadata('review.history.page', { run_id: runId, scope, outcome, proposals: count, has_more: hasMore }, level);
type ErrorScope = 'none' | 'list' | 'older';

/** One retained review reader shared by Board while its selected run changes. */
export function useDAGJobsReviews(client: HostClient, runId?: string, revision?: number) {
  const [proposals, setProposals] = useState<readonly ReviewProposal[]>();
  const [loading, setLoading] = useState(false); const [olderLoading, setOlderLoading] = useState(false);
  const [hasMore, setHasMore] = useState(false); const [error, setError] = useState(''); const [errorScope, setErrorScope] = useState<ErrorScope>('none');
  const [listRetryId, setListRetryId] = useState(0);
  const proposalsRef = useRef<readonly ReviewProposal[]>([]); const cursorRef = useRef<string>();
  const hasMoreRef = useRef(false); const olderReadRef = useRef(false); const olderBusyRef = useRef(false);
  const seenCursorsRef = useRef(new Set<string>());
  const runRef = useRef<string>(); const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, []);
  useEffect(() => {
    let current = true;
    if (!runId) {
      generation.current++; olderReadRef.current = false; runRef.current = undefined;
      proposalsRef.current = []; cursorRef.current = undefined; hasMoreRef.current = false; olderBusyRef.current = false; seenCursorsRef.current.clear();
      setProposals(undefined); setOlderLoading(false); setHasMore(false); setError(''); setErrorScope('none');
      return () => { current = false; };
    }
    const newRun = runRef.current !== runId;
    if (newRun) {
      generation.current++; olderReadRef.current = false; runRef.current = runId;
      proposalsRef.current = []; cursorRef.current = undefined; hasMoreRef.current = false; olderBusyRef.current = false; seenCursorsRef.current.clear();
      setProposals(undefined); setOlderLoading(false); setHasMore(false); setErrorScope('none');
    }
    const requestGeneration = generation.current;
    setLoading(true); setError(''); setErrorScope('none');
    void client.reviewQuery({ action: 'list', run_id: runId }).then((reply) => {
      if (!current || requestGeneration !== generation.current || runRef.current !== runId) return;
      const incoming = unique(reply.proposals ?? []);
      const next = newRun ? incoming : unique([...incoming, ...proposalsRef.current]);
      proposalsRef.current = next; setProposals(next);
      const more = olderReadRef.current ? hasMoreRef.current : reply.has_more;
      const cursor = olderReadRef.current ? cursorRef.current : hasMoreRef.current ? cursorRef.current : reply.next_cursor;
      const incomplete = (reply.has_more && (!validCursor(reply.next_cursor) || incoming.length === 0))
        || (incoming.length === 0 && (olderReadRef.current || proposalsRef.current.length > 0));
      if (incomplete) {
        setError('The review list returned an incomplete first page. Retry reading the list.'); setErrorScope('list');
        noteReviewPage(runId, 'first', 'incomplete_page', incoming.length, reply.has_more, 'warn');
        return;
      }
      if (!olderReadRef.current && !hasMoreRef.current) seenCursorsRef.current.clear();
      if (more && cursor !== undefined) seenCursorsRef.current.add(cursor);
      hasMoreRef.current = more; cursorRef.current = cursor; setHasMore(more);
      setError(''); setErrorScope('none');
      noteReviewPage(runId, 'first', 'page_loaded', incoming.length, more);
    }).catch((cause) => {
      if (current && requestGeneration === generation.current && runRef.current === runId) {
        setError(cause instanceof Error ? cause.message : 'Retained review records could not be read.'); setErrorScope('list');
        noteReviewPage(runId, 'first', 'read_failed', 0, hasMoreRef.current, 'warn');
      }
    }).finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [client, listRetryId, runId, revision]);
  const retryList = () => { if (runId && runRef.current === runId) setListRetryId((id) => id + 1); };
  const loadOlder = () => {
    const cursor = cursorRef.current;
    // reviewQuery has no AbortSignal; the run generation fences a late reply from its successor.
    if (!runId || runRef.current !== runId || !hasMoreRef.current || !validCursor(cursor) || olderBusyRef.current) return;
    olderBusyRef.current = true; setOlderLoading(true); setError(''); setErrorScope('none');
    const requestGeneration = generation.current;
    void client.reviewQuery({ action: 'list', run_id: runId, cursor }).then((reply) => {
      if (requestGeneration !== generation.current || runRef.current !== runId) return;
      const page = unique(reply.proposals ?? []);
      const nextCursor = reply.has_more ? reply.next_cursor : undefined;
      if (reply.has_more && (page.length === 0 || !validCursor(nextCursor) || nextCursor === cursor || seenCursorsRef.current.has(nextCursor)))
        throw new Error('Older retained review history returned an empty page or invalid/repeated cursor. Retry the same page.');
      const next = mergeLatest(proposalsRef.current, page);
      proposalsRef.current = next; setProposals(next); hasMoreRef.current = reply.has_more; cursorRef.current = nextCursor; setHasMore(reply.has_more);
      if (nextCursor !== undefined) seenCursorsRef.current.add(nextCursor);
      olderReadRef.current = true; setError(''); setErrorScope('none');
      noteReviewPage(runId, 'older', 'page_loaded', page.length, reply.has_more);
    }).catch((cause) => {
      if (requestGeneration === generation.current && runRef.current === runId) {
        setError(cause instanceof Error ? cause.message : 'Older retained review records could not be read.'); setErrorScope('older');
        noteReviewPage(runId, 'older', 'read_failed', 0, hasMoreRef.current, 'warn');
      }
    }).finally(() => { if (requestGeneration === generation.current && runRef.current === runId) { olderBusyRef.current = false; setOlderLoading(false); } });
  };
  const currentRun = Boolean(runId) && runRef.current === runId;
  return { proposals: currentRun ? proposals : undefined, loading: runId ? !currentRun || loading : false,
    olderLoading: currentRun && olderLoading, hasMore: currentRun && hasMore, error: currentRun ? error : '', errorScope: currentRun ? errorScope : 'none', loadOlder, retryList };
}

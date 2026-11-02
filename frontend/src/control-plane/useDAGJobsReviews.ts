import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ReviewProposal } from '../bridge/generated/review.gen';

const unique = (items: readonly ReviewProposal[]) => {
  const seen = new Set<string>();
  return items.filter((item) => seen.has(item.proposal_id) ? false : (seen.add(item.proposal_id), true));
};

/** One retained review reader shared by Jobs and Board while their surfaces switch. */
export function useDAGJobsReviews(client: HostClient, runId?: string, revision?: number) {
  const [proposals, setProposals] = useState<readonly ReviewProposal[]>();
  const [loading, setLoading] = useState(false); const [olderLoading, setOlderLoading] = useState(false);
  const [hasMore, setHasMore] = useState(false); const [error, setError] = useState('');
  const proposalsRef = useRef<readonly ReviewProposal[]>([]); const cursorRef = useRef<string>();
  const hasMoreRef = useRef(false); const olderReadRef = useRef(false); const olderBusyRef = useRef(false);
  const runRef = useRef<string>(); const generation = useRef(0);
  useEffect(() => () => { generation.current++; }, []);
  useEffect(() => {
    let current = true;
    if (!runId) {
      generation.current++; olderReadRef.current = false; runRef.current = undefined;
      proposalsRef.current = []; cursorRef.current = undefined; hasMoreRef.current = false; olderBusyRef.current = false;
      setProposals(undefined); setOlderLoading(false); setHasMore(false); setError('');
      return () => { current = false; };
    }
    const newRun = runRef.current !== runId;
    if (newRun) {
      generation.current++; olderReadRef.current = false; runRef.current = runId;
      proposalsRef.current = []; cursorRef.current = undefined; hasMoreRef.current = false; olderBusyRef.current = false;
      setProposals(undefined); setOlderLoading(false); setHasMore(false);
    }
    const requestGeneration = generation.current;
    setLoading(true); setError('');
    void client.reviewQuery({ action: 'list', run_id: runId }).then((reply) => {
      if (!current || requestGeneration !== generation.current || runRef.current !== runId) return;
      const incoming = unique(reply.proposals ?? []);
      const next = newRun ? incoming : unique([...incoming, ...proposalsRef.current]);
      proposalsRef.current = next; setProposals(next);
      const more = olderReadRef.current ? hasMoreRef.current : reply.has_more;
      const cursor = olderReadRef.current ? cursorRef.current : cursorRef.current ?? reply.next_cursor;
      hasMoreRef.current = more; cursorRef.current = cursor; setHasMore(more);
    }).catch((cause) => {
      if (current && requestGeneration === generation.current && runRef.current === runId) setError(cause instanceof Error ? cause.message : 'Retained review records could not be read.');
    }).finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [client, runId, revision]);
  const loadOlder = () => {
    const cursor = cursorRef.current;
    if (!runId || !hasMoreRef.current || !cursor || olderBusyRef.current) return;
    olderBusyRef.current = true; setOlderLoading(true); setError(''); const requestGeneration = generation.current;
    void client.reviewQuery({ action: 'list', run_id: runId, cursor }).then((reply) => {
      if (requestGeneration !== generation.current || runRef.current !== runId) return;
      olderReadRef.current = true; const next = unique([...proposalsRef.current, ...(reply.proposals ?? [])]);
      proposalsRef.current = next; setProposals(next); hasMoreRef.current = reply.has_more; cursorRef.current = reply.next_cursor; setHasMore(reply.has_more);
    }).catch((cause) => {
      if (requestGeneration === generation.current && runRef.current === runId) setError(cause instanceof Error ? cause.message : 'Older retained review records could not be read.');
    }).finally(() => { if (requestGeneration === generation.current && runRef.current === runId) { olderBusyRef.current = false; setOlderLoading(false); } });
  };
  return { proposals, loading, olderLoading, hasMore, error, loadOlder };
}

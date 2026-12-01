import { useEffect, useId, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PalaceSimilarityClient } from '../bridge/palaceSimilarityClient';
import type { PalaceSimilarityNeighborsReply, PalaceSimilarityTaskReply } from '../bridge/generated/palace.gen';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { MemoryBankController } from './useMemoryBankController';
import './memoryRelationships.css';
import './memorySimilarityProjection.css';

type Operation = { id: string; key: string; state: string };
type Snapshot = { key: string; reply: PalaceSimilarityNeighborsReply };
export type SimilarityClient = PalaceSimilarityClient & Pick<HostClient, 'subscribeEvents' | 'uiEvent'>;
type Props = { readonly client: SimilarityClient; readonly memory: MemoryBankController; readonly busy: boolean };
const errorText = (error: unknown): string => error instanceof Error ? error.message :
  typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string' ? error.message : 'The similarity operation could not be observed.';

// This reads the projection for the selected memory, not semantic text search.
// The host owns the calculation; short status calls have no effect on its lifetime.
export function MemorySimilarityProjection({ client, memory, busy }: Props) {
  const heading = useId();
  const [open, setOpen] = useState(false);
  const [operation, setOperation] = useState<Operation | null>(null);
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [error, setError] = useState('');
  const [includeArchived, setIncludeArchived] = useState(false);
  const mounted = useRef(true);
  const active = useRef<Operation | null>(null);
  const stopWanted = useRef(false);
  const key = JSON.stringify([memory.database, memory.selectedID, memory.draft.updated_at, memory.savedStatus, includeArchived]);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      const pending = active.current;
      if (!pending) return;
      stopWanted.current = true;
      // Stop may arrive before Start is admitted. Its completion handler below
      // retries Stop after the Start response; neither request asserts success.
      void client.palaceSimilarityTask({ action: 'stop', operation_id: pending.id }).catch(() => undefined);
    };
  }, [client]);

  const apply = (id: string, reply: PalaceSimilarityTaskReply) => {
    if (!mounted.current || active.current?.id !== id || reply.operation_id !== id) return;
    const current = active.current;
    setError('');
    if (reply.state === 'complete') {
      if (!reply.neighbors || reply.neighbors.database !== memory.database || !reply.neighbors.generation || !reply.neighbors.cohort ||
        (!reply.neighbors.coverage_stamp && !reply.neighbors.coverage_unavailable) || !Array.isArray(reply.neighbors.records)) {
        setError('The host returned an unqualified similarity result. Run it again.');
      } else setSnapshot({ key: current.key, reply: reply.neighbors });
      active.current = null; setOperation(null);
      void client.palaceSimilarityTask({ action: 'release', operation_id: id }).catch(() => undefined);
    } else if (reply.state === 'failed' || reply.state === 'cancelled') {
      setError(reply.error_message || (reply.state === 'cancelled' ? 'Similarity calculation was stopped.' : 'Similarity calculation failed.'));
      active.current = null; setOperation(null);
      void client.palaceSimilarityTask({ action: 'release', operation_id: id }).catch(() => undefined);
    } else {
      const next = { ...current, state: reply.state }; active.current = next; setOperation(next);
    }
  };
  const stop = async (id: string) => {
    stopWanted.current = true;
    try { apply(id, await client.palaceSimilarityTask({ action: 'stop', operation_id: id })); }
    catch { if (mounted.current && active.current?.id === id) setError('Stop could not be confirmed. Check status or try Stop again.'); }
  };
  const read = async (id: string) => {
    try {
      const reply = await client.palaceSimilarityTask({ action: 'read', operation_id: id });
      if (stopWanted.current && reply.state === 'working') await stop(id);
      else apply(id, reply);
    } catch (cause) {
      if (mounted.current && active.current?.id === id) {
        const next = { ...active.current, state: 'unknown' }; active.current = next; setOperation(next);
        setError(`Status is unknown. ${errorText(cause)} Check status again or try Stop.`);
      }
    }
  };
  const readLatest = useRef(read); readLatest.current = read;
  // The host pushes palace.similarity for this operation when Stop takes effect and when it completes, fails or is
  // cancelled. One read when the watch starts catches a calculation that settled before it.
  const watched = operation !== null && operation.state !== 'starting' ? operation.id : '';
  useEffect(() => {
    if (watched === '') return undefined;
    return subscribePushedRead(client, 'palace.similarity', () => readLatest.current(watched), { scope: watched });
  }, [client, watched]);

  const start = async () => {
    if (!memory.database || memory.selectedID === null || memory.dirty || active.current) return;
    if (typeof globalThis.crypto?.randomUUID !== 'function') { setError('A similarity operation identity could not be created.'); return; }
    const id = globalThis.crypto.randomUUID();
    const initial = { id, key, state: 'starting' }; active.current = initial; setOperation(initial); setError(''); stopWanted.current = false;
    try {
      const reply = await client.palaceSimilarityTask({ action: 'start', operation_id: id, neighbors: {
        database: memory.database, memory_id: memory.selectedID, limit: 100,
        include_archived: includeArchived, min_score: -1, reciprocal_only: false, freshness: 'current',
      } });
      apply(id, reply);
      if (stopWanted.current && active.current?.id === id) await stop(id);
    } catch (cause) {
      if (active.current?.id === id && stopWanted.current) await stop(id);
      if (mounted.current && active.current?.id === id) {
        const next = { ...initial, state: 'unknown' }; active.current = next; setOperation(next);
        setError(`Start could not be confirmed. ${errorText(cause)} Check status before trying again.`);
      }
    }
  };
  const forgetUnknown = () => {
    const prior = active.current;
    if (!prior || prior.state !== 'unknown') return;
    stopWanted.current = true;
    void client.palaceSimilarityTask({ action: 'stop', operation_id: prior.id }).catch(() => undefined);
    active.current = null;
    setOperation(null);
    setError('Stop was requested, but the prior calculation could not be confirmed stopped. A new calculation may overlap.');
  };
  const result = snapshot?.reply;
  const stale = !!snapshot && (snapshot.key !== key || memory.dirty);
  return <section className="memoryRelationships memorySimilarityProjection" aria-labelledby={heading}>
    <button id={heading} type="button" className="memoryRelationships__toggle" aria-expanded={open} disabled={busy}
      onClick={() => setOpen((value) => !value)}>{open ? '-' : '+'} Similar memories</button>
    {open && <div className="memoryRelationships__body">
      <p>Compare the selected memory with compatible indexed memories in {memory.database}. This is separate from semantic text search and does not create relationships.</p>
      <p>Leaving this view requests Stop; the calculation may still be finishing. Completed results expire after ten minutes.</p>
      <label className="memoryRelationships__check"><input type="checkbox" checked={includeArchived} disabled={busy} onChange={(event) => setIncludeArchived(event.target.checked)} /> Include archived neighbors</label>
      <div className="memoryRelationships__controls">
        <button type="button" onClick={() => void start()} disabled={busy || memory.dirty || !!operation}>Calculate similarity</button>
        <button type="button" aria-disabled={!operation || operation.state === 'stopping'} onClick={() => { if (operation && operation.state !== 'stopping') void stop(operation.id); }}>Stop calculation</button>
        <button type="button" aria-disabled={!operation} onClick={() => { if (operation) void read(operation.id); }}>Check status</button>
        <button type="button" aria-disabled={operation?.state !== 'unknown'} onClick={forgetUnknown}>Stop and forget status</button>
      </div>
      {memory.dirty && <p>Save or discard the draft before calculating. Earlier results describe the saved memory.</p>}
      {operation && <p role="status">{operation.state === 'starting' ? 'Starting similarity calculation.' : operation.state === 'stopping' ? 'Stopping similarity calculation.' : operation.state === 'unknown' ? 'Calculation status is unknown.' : 'Calculating similarity. This may take time.'}</p>}
      {error && <p role="alert">{error}</p>}
      {result && <>
        <p>{stale ? 'Earlier result; calculate again for the current selection. ' : ''}Database {result.database}; {result.state}. Generation {result.generation.sequence}, digest {result.generation.digest}.</p>
        {result.coverage_unavailable ? <p>{result.coverage_unavailable.note} ({result.coverage_unavailable.cause}).</p> :
          <p>Compatible cohort: {result.cohort_memories} memories ({result.cohort_archived} archived), model {result.cohort.model}, {result.cohort.dimensions} dimensions. {result.unrecorded_provenance} with unrecorded provenance.</p>}
        {(result.other_cohorts ?? []).length > 0 && <p>{(result.other_cohorts ?? []).length} other indexed {(result.other_cohorts ?? []).length === 1 ? 'cohort is' : 'cohorts are'} excluded from this comparison.</p>}
        <p>{result.total} {result.total === 1 ? 'neighbor' : 'neighbors'}; showing {result.records.length}.</p>
        {result.total > result.records.length && <p>Additional neighbors are not shown.</p>}
        {result.records.length > 0 ? <ul>{result.records.map((record) => <li key={record.target_id}>#{record.target_id}: similarity {record.score.toFixed(3)}{record.reciprocal ? ', reciprocal' : ''}</li>)}</ul> :
          <p>No neighbors were found within the compatible cohort and policy shown.</p>}
      </>}
    </div>}
  </section>;
}

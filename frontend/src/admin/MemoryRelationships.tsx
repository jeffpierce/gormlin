import { useEffect, useId, useRef, useState } from 'react';
import type { PalaceGraphClient } from '../bridge/palaceGraphClient';
import type { PalaceGraphDirection as GraphDirection, PalaceGraphMemory as GraphMemory, PalaceGraphPage as GraphPage } from '../bridge/generated/palace.gen';
import { displayMemoryDate, type MemoryBankController } from './useMemoryBankController';
import { MemoryRelationshipEditor } from './MemoryRelationshipEditor';
import type { MemoryGraphMutationController } from './useMemoryGraphMutationController';
import './memoryRelationships.css';

interface Props { readonly client: PalaceGraphClient; readonly memory: MemoryBankController; readonly busy: boolean; readonly mutation: MemoryGraphMutationController }
const errorMessage = (cause: unknown): string => cause instanceof Error ? cause.message :
  typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'Relationships could not be read.';
const isUnavailable = (cause: unknown): boolean => typeof cause === 'object' && cause !== null && 'code' in cause && cause.code === 'ERR-ROUTE-UNAVAILABLE';
const creationMetadata = (bidirectional: boolean, sourceID: number, targetID: number): string => {
  if (!bidirectional) return '';
  return sourceID === targetID ? ' · Created with bidirectional option (self-link stored once)' : ' · Created with reverse link';
};

// Parent keys this disclosure by exact database + memory identity. An obsolete
// reply cannot become the next selected memory's relationship list.
export function MemoryRelationships({ client, memory, busy, mutation }: Props) {
  const heading = useId(); const [open, setOpen] = useState(false); const [direction, setDirection] = useState<GraphDirection>('both');
  const [page, setPage] = useState<GraphPage | null>(null); const [loading, setLoading] = useState(false); const [error, setError] = useState('');
  const [unavailable, setUnavailable] = useState(false);
  const generation = useRef(0); const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; generation.current++; }; }, []);
  const load = async (selectedDirection = direction, offset = 0): Promise<void> => {
    if (busy || memory.selectedID === null) return;
    const requestGeneration = ++generation.current; setLoading(true); setError(''); setUnavailable(false); setPage(null);
    try {
      const next = await client.palaceGraphQuery({ database: memory.database, memory_id: memory.selectedID, direction: selectedDirection, offset, limit: 25 });
      if (mounted.current && generation.current === requestGeneration) { mutation.observePage(next); setPage(next); }
    } catch (cause) {
      if (mounted.current && generation.current === requestGeneration) { setUnavailable(isUnavailable(cause)); setError(errorMessage(cause)); }
      throw cause;
    } finally { if (mounted.current && generation.current === requestGeneration) setLoading(false); }
  };
  const endpoint = (record: GraphMemory) => <button type="button" disabled={record.missing || busy || memory.dirty || loading || mutation.crossTargetBusy}
    onClick={() => { if (!memory.dirty && !record.missing && !busy && !mutation.crossTargetBusy) void memory.selectMemory(record.id); }}>
    #{record.id} {record.missing ? 'Missing memory' : record.subject || '(untitled)'}{record.archived && !record.missing ? ' · Archived' : ''}
  </button>;
  return <section className="memoryRelationships" aria-labelledby={heading}>
    <button id={heading} type="button" className="memoryRelationships__toggle" aria-expanded={open} disabled={busy}
      onClick={() => { setOpen(!open); if (!open) void load().catch(() => undefined); }}>{open ? '▾' : '▸'} Relationships</button>
    {open && <div className="memoryRelationships__body">
      <p>Stored relationships for {memory.database} #{memory.selectedID}. Arrows show the saved direction.</p>
      <div className="memoryRelationships__controls"><label>Direction<select value={direction} disabled={busy || loading}
        onChange={(event) => { const next = event.target.value as GraphDirection; setDirection(next); void load(next).catch(() => undefined); }}>
        <option value="both">Incoming and outgoing</option><option value="outgoing">Outgoing</option><option value="incoming">Incoming</option>
      </select></label><button type="button" onClick={() => void load().catch(() => undefined)} disabled={busy || loading}>Refresh relationships</button></div>
      {loading && <p role="status">Reading relationships…</p>}{error && <p role="alert">{unavailable ? 'Relationships unavailable. ' : 'Relationship query failed. '}{error}</p>}
      {memory.dirty && <p>Save or discard your draft before opening a related memory.</p>}
      {page && <><p role="status">{page.total} {page.total === 1 ? 'relationship' : 'relationships'} · Observed {displayMemoryDate(page.observed_at)}</p>
        <p>The creation flag records how a link was added; it does not confirm that a current reverse relationship still exists.</p>
        {page.edges.length === 0 ? <p>{page.total === 0 ? 'No stored relationships in this direction.' : 'No relationships on this page. Refresh to return to the first page.'}</p> :
          <ul>{page.edges.map((item, index) => <li key={`${page.offset + index}`}>
            <div className="memoryRelationships__edge">{endpoint(item.source)}<span aria-label="points to">→</span>{endpoint(item.target)}</div>
            <p>{item.relation_type || '(no relation label)'} · {item.class.startsWith('class_') ? `Class ${item.class_value} (not in the registered set)` : item.class} · Strength {item.strength}
              {creationMetadata(item.bidirectional, item.source.id, item.target.id)}</p>
          </li>)}</ul>}
        <div className="memoryRelationships__controls"><button type="button" onClick={() => void load(direction, Math.max(0, page.offset - page.limit)).catch(() => undefined)} disabled={busy || loading || page.offset === 0}>Previous relationships</button>
          <button type="button" onClick={() => void load(direction, page.offset + page.limit).catch(() => undefined)} disabled={busy || loading || page.offset + page.edges.length >= page.total}>Next relationships</button></div>
      </>}
      <MemoryRelationshipEditor page={page} memory={memory} mutation={mutation} busy={busy} loading={loading} unavailable={unavailable} queryError={error} onRefresh={() => load(direction, page?.offset ?? 0)} />
    </div>}
  </section>;
}

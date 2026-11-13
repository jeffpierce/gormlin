import { useCallback, useEffect, useRef, useState } from 'react';
import type { PalaceClient } from '../bridge/palaceClient';
import type { PalaceArchive as PalaceMemoryArchive } from '../bridge/generated/palace.gen';

/** The whole-graph view draws at most this many memories; the rest are named as truncated. */
export const GRAPH_VIEW_NODE_LIMIT = 40;
/** Outgoing edges read per drawn memory; a memory with more is named as truncated. */
export const GRAPH_VIEW_EDGES_PER_NODE = 50;
const GRAPH_VIEW_PARALLEL = 4;

export interface GraphViewNode { readonly id: number; readonly subject: string; readonly memoryType: string; readonly archived: boolean }
export interface GraphViewEdge { readonly from: number; readonly to: number; readonly relation: string; readonly strength: number }
export interface GraphViewData {
  readonly database: string; readonly nodes: readonly GraphViewNode[]; readonly edges: readonly GraphViewEdge[];
  readonly totalMemories: number; readonly outsideEdges: number; readonly cutNodes: readonly number[]; readonly observedAt: string;
}
type GraphViewClient = Pick<PalaceClient, 'palaceMemoryQuery' | 'palaceGraphQuery'>;

const message = (cause: unknown): string => cause instanceof Error ? cause.message
  : typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' ? cause.message : 'The Palace graph could not be read.';

/**
 * Reads one page of memories (the first GRAPH_VIEW_NODE_LIMIT in the Memory
 * Bank's order) and each one's outgoing edges, with a generation fence so an
 * obsolete reply never replaces a newer database's graph.
 */
export function useMemoryGraphView(client: GraphViewClient, database: string, archive: PalaceMemoryArchive, enabled: boolean) {
  const [data, setData] = useState<GraphViewData | null>(null); const [error, setError] = useState(''); const [loading, setLoading] = useState(false);
  const generation = useRef(0);
  const load = useCallback(async () => {
    if (!database) return;
    const mine = ++generation.current; setLoading(true); setError('');
    const log = (state: string, extra: object = {}) => console.debug('[admin.memory.graph]', { state, database, generation: mine, ...extra });
    try {
      log('read_nodes');
      const page = await client.palaceMemoryQuery({ database, archive, offset: 0, limit: GRAPH_VIEW_NODE_LIMIT });
      if (generation.current !== mine) { log('superseded'); return; }
      const nodes = page.memories.slice(0, GRAPH_VIEW_NODE_LIMIT).map((m) => ({ id: m.id, subject: m.subject, memoryType: m.memory_type, archived: m.archived }));
      const known = new Set(nodes.map((n) => n.id)); const edges: GraphViewEdge[] = []; const cut: number[] = []; let outside = 0; let observedAt = '';
      for (let i = 0; i < nodes.length; i += GRAPH_VIEW_PARALLEL) {
        const replies = await Promise.all(nodes.slice(i, i + GRAPH_VIEW_PARALLEL).map((n) => client.palaceGraphQuery({ database, memory_id: n.id, direction: 'outgoing', offset: 0, limit: GRAPH_VIEW_EDGES_PER_NODE })));
        if (generation.current !== mine) { log('superseded'); return; }
        for (const reply of replies) {
          observedAt = reply.observed_at;
          if (reply.total > reply.edges.length) cut.push(reply.memory.id);
          for (const e of reply.edges) {
            if (known.has(e.target.id)) edges.push({ from: e.source.id, to: e.target.id, relation: e.relation_type, strength: e.strength }); else outside++;
          }
        }
      }
      setData({ database, nodes, edges, totalMemories: page.total, outsideEdges: outside, cutNodes: cut, observedAt });
      log('read_done', { nodes: nodes.length, edges: edges.length, outside, cut: cut.length, total: page.total });
    } catch (cause) {
      if (generation.current === mine) { setData(null); setError(message(cause)); console.warn('[admin.memory.graph]', { state: 'read_failed', database, generation: mine, cause: message(cause), effect: 'memory graph not shown' }); }
    } finally { if (generation.current === mine) setLoading(false); }
  }, [client, database, archive]);
  useEffect(() => { generation.current++; setData(null); setError(''); if (enabled && database) void load(); }, [enabled, database, archive, load]);
  return { data, error, loading, reload: load };
}

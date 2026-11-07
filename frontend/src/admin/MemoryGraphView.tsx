import { CodedMessage } from '../shell/CodedMessage';
import { useMemo } from 'react';
import type { PalaceClient } from '../bridge/palaceClient';
import type { PalaceArchive as PalaceMemoryArchive } from '../bridge/generated/palace.gen';
import { GRAPH_VIEW_EDGES_PER_NODE, GRAPH_VIEW_NODE_LIMIT, useMemoryGraphView } from './useMemoryGraphView';
import { layoutGraph } from './memoryGraphLayout';
import './memoryGraphView.css';

const WIDTH = 640; const HEIGHT = 420;
interface Props {
  readonly client: PalaceClient; readonly database: string; readonly archive: PalaceMemoryArchive; readonly active: boolean;
  readonly selectedID: number | null; readonly blocked: boolean; readonly onOpen: (id: number) => void;
}

// The Palace memories of one database drawn as nodes and their outgoing edges.
// Clicking (or pressing Enter on) a node, or choosing it in the list below,
// opens that memory in the editor beside the other search modes.
export function MemoryGraphView({ client, database, archive, active, selectedID, blocked, onOpen }: Props) {
  const { data, error, loading, reload } = useMemoryGraphView(client, database, archive, active);
  const placed = useMemo(() => data ? layoutGraph(data.nodes.map((n) => n.id), data.edges, WIDTH, HEIGHT) : [], [data]);
  const at = new Map(placed.map((p) => [p.id, p]));
  const label = (id: number) => { const n = data?.nodes.find((x) => x.id === id); return `#${id} ${n?.subject || '(untitled)'}`; };
  return <section className="memoryGraphView" aria-labelledby="memory-graph-heading">
    <div className="memoryBank__cardHeader"><div><h2 id="memory-graph-heading">Memory graph</h2>
      <p className="memoryBank__semanticHelp">Memories of this database as nodes, with their outgoing relationships as lines. Up to {GRAPH_VIEW_NODE_LIMIT} memories and {GRAPH_VIEW_EDGES_PER_NODE} relationships per memory are read.</p></div>
      <button type="button" onClick={() => void reload()} disabled={!database || loading}>{loading ? 'Reading…' : 'Refresh graph'}</button></div>
    {!database && <p className="memoryBank__notice">Choose a database to draw its graph.</p>}
    {error && <p className="memoryBank__notice memoryBank__notice--error" role="alert"><CodedMessage text={error} /></p>}
    {blocked && <p className="memoryBank__notice">Save or discard the current draft before opening another memory.</p>}
    {data && <>
      <p className="memoryGraphView__coverage" role="status">
        {data.nodes.length} of {data.totalMemories} memories drawn{data.totalMemories > data.nodes.length ? ` (truncated: the ${data.totalMemories - data.nodes.length} others are not drawn; narrow with Archive or use Browse)` : ''}; {data.edges.length} relationships between them
        {data.outsideEdges > 0 ? `; ${data.outsideEdges} more lead to memories not drawn` : ''}
        {data.cutNodes.length > 0 ? `; ${data.cutNodes.length} memories have more than ${GRAPH_VIEW_EDGES_PER_NODE} outgoing relationships and show only the first ${GRAPH_VIEW_EDGES_PER_NODE} (${data.cutNodes.map((id) => `#${id}`).join(', ')})` : ''}.
      </p>
      {data.nodes.length === 0 ? <p className="memoryBank__notice">This database has no memories for the chosen Archive filter.</p> :
        <svg className="memoryGraphView__canvas" viewBox={`0 0 ${WIDTH} ${HEIGHT}`} role="group" aria-label="Memory graph drawing; the same memories are listed below">
          <defs><marker id="memory-graph-arrow" viewBox="0 0 8 8" refX="14" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0 8 4 0 8z" className="memoryGraphView__arrow" /></marker></defs>
          {data.edges.map((e, i) => { const a = at.get(e.from); const b = at.get(e.to); return a && b ? <line key={i} x1={a.x} y1={a.y} x2={b.x} y2={b.y} className="memoryGraphView__edge" markerEnd="url(#memory-graph-arrow)"><title>{`${label(e.from)} ${e.relation} ${label(e.to)}`}</title></line> : null; })}
          {data.nodes.map((n) => { const p = at.get(n.id); if (!p) return null; const cls = `memoryGraphView__node${n.id === selectedID ? ' memoryGraphView__node--selected' : ''}${n.archived ? ' memoryGraphView__node--archived' : ''}`;
            return <g key={n.id} className={cls} transform={`translate(${p.x} ${p.y})`} tabIndex={blocked ? -1 : 0} role="button" aria-label={`Open ${label(n.id)}`} aria-disabled={blocked}
              onClick={() => { if (!blocked) onOpen(n.id); }} onKeyDown={(ev) => { if ((ev.key === 'Enter' || ev.key === ' ') && !blocked) { ev.preventDefault(); onOpen(n.id); } }}>
              <circle r="9" /><text y="22" textAnchor="middle">{(n.subject || '(untitled)').slice(0, 18)}</text><title>{label(n.id)}</title></g>; })}
        </svg>}
      <h3 className="memoryGraphView__listHeading">Memories and their outgoing relationships</h3>
      <ul className="memoryGraphView__list">{data.nodes.map((n) => { const out = data.edges.filter((e) => e.from === n.id); return <li key={n.id}>
        <button type="button" onClick={() => onOpen(n.id)} disabled={blocked} aria-current={n.id === selectedID ? 'true' : undefined}>#{n.id} {n.subject || '(untitled)'}{n.archived ? ' · Archived' : ''}</button>
        <span>{out.length === 0 ? 'no outgoing relationships drawn' : out.map((e) => `${e.relation} → #${e.to}`).join(', ')}</span></li>; })}</ul>
    </>}
  </section>;
}

import { useEffect, useMemo, useRef, useState } from 'react';
import type { DAGAgentSummary, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import { stateFor } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { agentName } from './DAGJobsShared';

const NODE_WIDTH = 204;
const NODE_HEIGHT = 52;
const COLUMN_GAP = 58;
const ROW_GAP = 20;
const PADDING = 24;
const fittedZoom = (viewport: { readonly width: number; readonly height: number }, layout: Layout) => {
  const width = viewport.width - 32;
  const height = viewport.height - 32;
  return width > 0 && height > 0 ? Math.min(1, width / layout.width, height / layout.height) : undefined;
};
const indicator = (state: string) => {
  if (state === 'held') return stateFor('holding');
  if (state === 'interrupted') return stateFor('interrupted');
  if (state === 'ready') return stateFor('pending');
  if (state === 'pending' || state === 'running' || state === 'completed' || state === 'failed' || state === 'cancelled') return stateFor(state);
  return stateFor('unavailable');
};
const taskVisual = (state: string) => state === 'held' ? 'holding' : state === 'ready' ? 'pending' : state;
const taskLabel = (state: string) => ({ pending: 'Pending', ready: 'Pending', running: 'Running', held: 'Holding', completed: 'Completed', failed: 'Failed', cancelled: 'Cancelled', interrupted: 'Interrupted' } as Record<string, string>)[state] ?? state;
type Point = { readonly x: number; readonly y: number };
type Layout = { readonly nodes: readonly { readonly task: DAGTaskSnapshot; readonly point: Point }[]; readonly edges: readonly { readonly from: Point; readonly to: Point; readonly state: string }[]; readonly width: number; readonly height: number };

function makeLayout(run: DAGRunSnapshot): Layout {
  const byKey = new Map(run.tasks.map((task) => [task.spec.key, task]));
  const depth = new Map<string, number>();
  const visit = (task: DAGTaskSnapshot, path: Set<string>): number => {
    if (depth.has(task.spec.key)) return depth.get(task.spec.key) as number;
    if (path.has(task.spec.key)) return 0;
    const nextPath = new Set(path).add(task.spec.key);
    const value = task.spec.depends_on.reduce((max, key) => {
      const dependency = byKey.get(key);
      return dependency === undefined ? max : Math.max(max, visit(dependency, nextPath) + 1);
    }, 0);
    depth.set(task.spec.key, value); return value;
  };
  run.tasks.forEach((task) => { visit(task, new Set()); });
  const columns = new Map<number, DAGTaskSnapshot[]>();
  run.tasks.forEach((task) => { const level = depth.get(task.spec.key) ?? 0; const column = columns.get(level) ?? []; column.push(task); columns.set(level, column); });
  const positions = new Map<string, Point>();
  let maxRows = 0;
  [...columns.entries()].sort(([a], [b]) => a - b).forEach(([column, tasks]) => {
    maxRows = Math.max(maxRows, tasks.length);
    tasks.forEach((task, row) => positions.set(task.spec.key, { x: PADDING + column * (NODE_WIDTH + COLUMN_GAP), y: PADDING + row * (NODE_HEIGHT + ROW_GAP) }));
  });
  const nodes = run.tasks.map((task) => ({ task, point: positions.get(task.spec.key) ?? { x: PADDING, y: PADDING } }));
  const edges = run.tasks.flatMap((task) => task.spec.depends_on.flatMap((key) => {
    const from = positions.get(key); const to = positions.get(task.spec.key);
    return from && to ? [{ state: byKey.get(key)?.state ?? 'pending', from: { x: from.x + NODE_WIDTH, y: from.y + NODE_HEIGHT / 2 }, to: { x: to.x, y: to.y + NODE_HEIGHT / 2 } }] : [];
  }));
  return { nodes, edges, width: Math.max(NODE_WIDTH + PADDING * 2, columns.size * (NODE_WIDTH + COLUMN_GAP) - COLUMN_GAP + PADDING * 2), height: Math.max(NODE_HEIGHT + PADDING * 2, maxRows * (NODE_HEIGHT + ROW_GAP) - ROW_GAP + PADDING * 2) };
}

export function DAGJobsGraph({ run, agents, selectedTaskId, onSelectTask }: { readonly run: DAGRunSnapshot; readonly agents: readonly DAGAgentSummary[]; readonly selectedTaskId: string; readonly onSelectTask: (taskId: string) => void }) {
  const layout = useMemo(() => makeLayout(run), [run]);
  const viewport = useRef<HTMLDivElement>(null);
  const [viewportSize, setViewportSize] = useState({ width: 900, height: 600 });
  const [zoom, setZoom] = useState(1);
  useEffect(() => {
    const element = viewport.current;
    if (!element || typeof ResizeObserver === 'undefined') return;
    const measure = () => { const bounds = element.getBoundingClientRect(); if (bounds.width > 0 && bounds.height > 0) setViewportSize({ width: bounds.width, height: bounds.height }); };
    const observer = new ResizeObserver(measure);
    observer.observe(element); measure(); return () => observer.disconnect();
  }, []);
  useEffect(() => { const next = fittedZoom(viewportSize, layout); if (next !== undefined && next > 0) setZoom(next); }, [viewportSize.width, viewportSize.height, layout.width, layout.height]);
  const fit = () => { const next = fittedZoom(viewportSize, layout); if (next !== undefined && next > 0) setZoom(next); };
  return <div className="dagJobs__graphPanel"><div className="dagJobs__graphTools" role="group" aria-label="Graph zoom controls"><div className="dagJobs__zoomCapsule"><button type="button" className="target-size" aria-label="Zoom out" onClick={() => setZoom((value) => Math.max(Number.MIN_VALUE, value > .15 ? value - .15 : value / 2))}>−</button><span aria-live="polite">{Math.round(zoom * 100)}%</span><button type="button" className="target-size" aria-label="Zoom in" onClick={() => setZoom((value) => Math.min(2, value + .15))}>+</button><i aria-hidden="true" /><button type="button" className="target-size" onClick={fit}>Fit</button></div></div><div className="dagJobs__graphViewport" ref={viewport} tabIndex={0} aria-label="Jobs graph viewport; use the task buttons to select a task"><svg width={layout.width * zoom} height={layout.height * zoom} viewBox={`0 0 ${layout.width} ${layout.height}`} role="group" aria-label="Job dependency graph">
    <defs><marker id="dagJobsArrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="9" markerHeight="9" markerUnits="userSpaceOnUse" orient="auto"><path d="M0 1 L9 5 L0 9 z" fill="context-stroke" /></marker></defs>
    <g aria-hidden="true" className="dagJobs__edges">{layout.edges.map((edge, index) => <path key={index} className={`dagJobs__edge--${taskVisual(edge.state)}`} markerEnd="url(#dagJobsArrow)" strokeDasharray={['pending', 'ready', 'gated', 'interrupted'].includes(edge.state) ? '4 4' : undefined} d={edge.from.y === edge.to.y ? `M${edge.from.x} ${edge.from.y} H${edge.to.x}` : `M${edge.from.x} ${edge.from.y} H${edge.to.x - COLUMN_GAP / 2} V${edge.to.y} H${edge.to.x}`} />)}</g>
    {layout.nodes.map(({ task, point }) => <foreignObject key={task.task_id} x={point.x} y={point.y} width={NODE_WIDTH} height={NODE_HEIGHT}><button type="button" className={`dagJobs__node dagJobs__node--${taskVisual(task.state)}${task.task_id === selectedTaskId ? ' dagJobs__node--selected' : ''}`} aria-pressed={task.task_id === selectedTaskId} onClick={() => onSelectTask(task.task_id)}><span className="dagJobs__nodeTitle"><StatusIndicator state={indicator(task.state)} showWord={false} /><span className="dagJobs__nodeLabel">{task.spec.title || task.spec.key}</span></span><span className="dagJobs__nodeMeta">{task.spec.standing_agent_id ? agentName(agents, task.spec.standing_agent_id) : 'agent not observed'} · {taskLabel(task.state)}</span></button></foreignObject>)}
  </svg></div></div>;
}

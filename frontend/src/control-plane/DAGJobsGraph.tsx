import { useEffect, useMemo, useRef, useState } from 'react';
import type { DAGAgentSummary, DAGRunSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { useRowMenu } from '../primitives/menu';
import type { RowMenuItem } from '../primitives/menu/rowMenuTypes';
import { agentName, indicator, taskShownState, taskStateLabel } from './DAGJobsShared';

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
const taskVisual = (state: string) => state === 'held' ? 'holding' : state === 'ready' ? 'pending' : state;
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
    const upstream = byKey.get(key);
    return from && to ? [{ state: upstream ? taskShownState(upstream) : 'pending', from: { x: from.x + NODE_WIDTH, y: from.y + NODE_HEIGHT / 2 }, to: { x: to.x, y: to.y + NODE_HEIGHT / 2 } }] : [];
  }));
  return { nodes, edges, width: Math.max(NODE_WIDTH + PADDING * 2, columns.size * (NODE_WIDTH + COLUMN_GAP) - COLUMN_GAP + PADDING * 2), height: Math.max(NODE_HEIGHT + PADDING * 2, maxRows * (NODE_HEIGHT + ROW_GAP) - ROW_GAP + PADDING * 2) };
}

/** One task node; its menu is the task's menu in the table, bound by the surface. */
function GraphNode({ task, agents, selected, onSelectTask, menuFor }: { readonly task: DAGTaskSnapshot; readonly agents: readonly DAGAgentSummary[]; readonly selected: boolean; readonly onSelectTask: (taskId: string) => void; readonly menuFor?: (task: DAGTaskSnapshot) => RowMenuItem[] }) {
  const shown = taskShownState(task);
  const title = task.spec.title || task.spec.key;
  const menu = useRowMenu({ surface: 'jobs', kind: 'task', state: task.state, id: task.task_id, label: `Task actions for ${title}` }, menuFor?.(task) ?? []);
  return <><button type="button" className={`dagJobs__node dagJobs__node--${taskVisual(shown)}${selected ? ' dagJobs__node--selected' : ''}`} aria-pressed={selected} onClick={() => onSelectTask(task.task_id)} {...menu.rowProps} {...(menuFor ? menu.triggerProps : {})}><span className="dagJobs__nodeGlyph"><StatusIndicator state={indicator(shown)} showWord={false} /></span><span className="dagJobs__nodeText"><span className="dagJobs__nodeLabel">{title}</span><span className="dagJobs__nodeMeta">{task.spec.standing_agent_id ? agentName(agents, task.spec.standing_agent_id) : 'agent not observed'} · {taskStateLabel(shown)}</span></span></button>{menu.element}</>;
}

export function DAGJobsGraph({ run, agents, selectedTaskId, onSelectTask, live = false, menuFor }: { readonly live?: boolean; readonly run: DAGRunSnapshot; readonly agents: readonly DAGAgentSummary[]; readonly selectedTaskId: string; readonly onSelectTask: (taskId: string) => void; readonly menuFor?: (task: DAGTaskSnapshot) => RowMenuItem[] }) {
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
    <g aria-hidden="true" className="dagJobs__edges">{layout.edges.map((edge, index) => <path key={index} className={`dagJobs__edge--${taskVisual(edge.state)}`} strokeDasharray={['pending', 'ready', 'gated', 'interrupted'].includes(edge.state) ? '4 4' : undefined} d={edge.from.y === edge.to.y ? `M${edge.from.x} ${edge.from.y} H${edge.to.x}` : `M${edge.from.x} ${edge.from.y} H${edge.to.x - COLUMN_GAP / 2} V${edge.to.y} H${edge.to.x}`} />)}</g>
    {layout.nodes.map(({ task, point }) => <foreignObject key={task.task_id} x={point.x} y={point.y} width={NODE_WIDTH} height={NODE_HEIGHT}><GraphNode task={task} agents={agents} selected={task.task_id === selectedTaskId} onSelectTask={onSelectTask} menuFor={menuFor} /></foreignObject>)}
  </svg></div>{live && <span className="dagJobs__live">Live · updates as tasks change</span>}</div>;
}

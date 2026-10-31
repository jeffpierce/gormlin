export interface LayoutNode { readonly id: number; x: number; y: number }
export interface LayoutEdge { readonly from: number; readonly to: number }

/** Fixed iteration count: the layout is a bounded, deterministic relaxation, not an open-ended simulation. */
export const GRAPH_LAYOUT_STEPS = 160;

/**
 * Hand-rolled force layout in a width x height box. Nodes start on a circle in
 * list order (so the result is stable for the same input), repel each other,
 * and edges pull their ends together. Cost is steps x nodes^2, bounded by the
 * node limit the caller declares.
 */
export function layoutGraph(ids: readonly number[], edges: readonly LayoutEdge[], width: number, height: number): LayoutNode[] {
  const n = ids.length;
  const nodes: LayoutNode[] = ids.map((id, i) => ({
    id, x: width / 2 + Math.cos((2 * Math.PI * i) / Math.max(1, n)) * width * 0.35,
    y: height / 2 + Math.sin((2 * Math.PI * i) / Math.max(1, n)) * height * 0.35,
  }));
  const index = new Map(nodes.map((node, i) => [node.id, i]));
  const k = Math.sqrt((width * height) / Math.max(1, n)) * 0.6;
  for (let step = 0; step < GRAPH_LAYOUT_STEPS; step++) {
    const temperature = (1 - step / GRAPH_LAYOUT_STEPS) * k * 0.5;
    const dx = new Array<number>(n).fill(0); const dy = new Array<number>(n).fill(0);
    for (let a = 0; a < n; a++) for (let b = a + 1; b < n; b++) {
      let vx = nodes[a].x - nodes[b].x; let vy = nodes[a].y - nodes[b].y;
      let d = Math.hypot(vx, vy);
      if (d < 0.01) { vx = 0.01 * (a + 1); vy = 0.01 * (b + 1); d = Math.hypot(vx, vy); }
      const push = (k * k) / d;
      dx[a] += (vx / d) * push; dy[a] += (vy / d) * push; dx[b] -= (vx / d) * push; dy[b] -= (vy / d) * push;
    }
    for (const edge of edges) {
      const a = index.get(edge.from); const b = index.get(edge.to);
      if (a === undefined || b === undefined || a === b) continue;
      const vx = nodes[a].x - nodes[b].x; const vy = nodes[a].y - nodes[b].y;
      const d = Math.max(0.01, Math.hypot(vx, vy)); const pull = (d * d) / k;
      dx[a] -= (vx / d) * pull; dy[a] -= (vy / d) * pull; dx[b] += (vx / d) * pull; dy[b] += (vy / d) * pull;
    }
    for (let i = 0; i < n; i++) {
      const d = Math.max(0.01, Math.hypot(dx[i], dy[i])); const move = Math.min(d, temperature);
      nodes[i].x = Math.min(width - 24, Math.max(24, nodes[i].x + (dx[i] / d) * move));
      nodes[i].y = Math.min(height - 24, Math.max(24, nodes[i].y + (dy[i] / d) * move));
    }
  }
  return nodes;
}

import { palaceGraphMutationRequests, type PalaceGraphMutationClient } from './palaceGraphMutationRequests';
export const PALACE_GRAPH_QUERY = 'gormlin.palace.graph.query.v1';
export type GraphDirection = 'outgoing' | 'incoming' | 'both';
export interface GraphMemory { readonly id: number; readonly subject: string; readonly updated_at: string; readonly archived: boolean; readonly missing: boolean }
export interface GraphEdge { readonly source: GraphMemory; readonly target: GraphMemory; readonly relation_type: string; readonly class: string; readonly class_value: number; readonly strength: number; readonly created_at: string; readonly bidirectional: boolean }
export interface GraphPage { readonly database: string; readonly memory: GraphMemory; readonly direction: GraphDirection; readonly edges: readonly GraphEdge[]; readonly total: number; readonly offset: number; readonly limit: number; readonly observed_at: string; readonly graph_revision: number }
export interface GraphQuery { readonly database: string; readonly memory_id: number; readonly direction: GraphDirection; readonly offset: number; readonly limit: number }
export interface PalaceGraphClient extends PalaceGraphMutationClient { readonly palaceGraphQuery: (payload: GraphQuery) => Promise<GraphPage> }
type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Row = Record<string, unknown>;
const fail = (): never => { throw new Error('Malformed Palace relationship reply.'); };
const object = (value: unknown): Row => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Row : fail();
const string = (value: unknown): string => typeof value === 'string' ? value : fail();
const bool = (value: unknown): boolean => typeof value === 'boolean' ? value : fail();
const integer = (value: unknown, min = 0): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= min ? value : fail();
const finite = (value: unknown): number => typeof value === 'number' && Number.isFinite(value) ? value : fail();
const memory = (value: unknown): GraphMemory => { const row = object(value); return { id: integer(row.id, 1), subject: string(row.subject), updated_at: string(row.updated_at), archived: bool(row.archived), missing: bool(row.missing) }; };
const edge = (value: unknown): GraphEdge => {
  const row = object(value); const classValue = finite(row.class_value); if (!Number.isSafeInteger(classValue)) return fail();
  const className = string(row.class); const names: Record<number, string> = { 0: 'unclassified', 1: 'semantic', 2: 'citation', 3: 'similarity', 4: 'suggestion' };
  if (className !== (names[classValue] ?? `class_${classValue}`)) return fail();
  return { source: memory(row.source), target: memory(row.target), relation_type: string(row.relation_type), class: className, class_value: classValue, strength: finite(row.strength), created_at: string(row.created_at), bidirectional: bool(row.bidirectional) };
};
export function palaceGraphRequests(request: Request): PalaceGraphClient {
  return { ...palaceGraphMutationRequests(request), palaceGraphQuery: async (payload) => {
    if (!payload.database || !Number.isSafeInteger(payload.memory_id) || payload.memory_id < 1 ||
      !['incoming', 'outgoing', 'both'].includes(payload.direction) || !Number.isSafeInteger(payload.offset) || payload.offset < 0 ||
      !Number.isSafeInteger(payload.limit) || payload.limit < 1 || payload.limit > 100) throw new Error('Invalid Palace relationship query.');
    const row = object(await request('query', PALACE_GRAPH_QUERY, { ...payload }, [PALACE_GRAPH_QUERY], 30_000));
    if (!Array.isArray(row.edges) || row.edges.length > payload.limit) return fail();
    const root = memory(row.memory); const database = string(row.database);
    const total = integer(row.total); const offset = integer(row.offset); const limit = integer(row.limit, 1);
    if (database !== payload.database || root.id !== payload.memory_id || root.missing || row.direction !== payload.direction ||
      offset !== payload.offset || limit !== payload.limit || row.edges.length > Math.max(0, total - offset)) return fail();
    const edges = row.edges.map(edge);
    if (edges.some((item) => payload.direction === 'incoming' ? item.target.id !== root.id :
      payload.direction === 'outgoing' ? item.source.id !== root.id : item.source.id !== root.id && item.target.id !== root.id)) return fail();
    return { database, memory: root, direction: payload.direction, edges, total, offset, limit, observed_at: string(row.observed_at), graph_revision: integer(row.graph_revision) };
  } };
}

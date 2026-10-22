export const PALACE_GRAPH_MUTATE = 'gormlin.palace.graph.mutate.v1';

export interface GraphMutation {
  readonly command_id: string;
  readonly database: string;
  readonly action: 'link' | 'unlink';
  readonly source_id: number;
  readonly target_id: number;
  readonly relation_type: string;
  readonly expected_revision?: number;
  readonly strength?: number;
  readonly bidirectional: boolean;
}

export interface GraphReceipt {
  readonly command_id: string;
  readonly database: string;
  readonly action: 'link' | 'unlink';
  readonly source_id: number;
  readonly target_id: number;
  readonly relation_type: string;
  readonly bidirectional: boolean;
  readonly added: number;
  readonly removed: number;
  readonly graph_revision: number;
  readonly saved_at: string;
  readonly replayed: boolean;
}

export interface PalaceGraphMutationClient {
  readonly palaceGraphMutate: (payload: GraphMutation) => Promise<GraphReceipt>;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
const bytes = (value: string): number => new TextEncoder().encode(value).length;
const validID = (value: number): boolean => Number.isSafeInteger(value) && value > 0;
const malformed = (): never => { throw new Error('Palace returned a relationship receipt with mismatched command or effect details.'); };
const nonnegative = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : malformed();

export function validateGraphMutation(payload: GraphMutation): void {
  if (!payload.command_id.trim() || bytes(payload.command_id) > 128 ||
    !payload.database.trim() || payload.database !== payload.database.trim() || bytes(payload.database) > 256 ||
    !validID(payload.source_id) || !validID(payload.target_id) || !payload.relation_type.trim() || bytes(payload.relation_type) > 256 ||
    (payload.expected_revision !== undefined && (!Number.isSafeInteger(payload.expected_revision) || payload.expected_revision < 0 || payload.expected_revision >= Number.MAX_SAFE_INTEGER)) ||
    typeof payload.bidirectional !== 'boolean' || (payload.action !== 'link' && payload.action !== 'unlink')) {
    throw new Error('Invalid Palace relationship command. Check the database, target and relation.');
  }
  if (payload.action === 'link' ? typeof payload.strength !== 'number' || !Number.isFinite(payload.strength) || payload.strength < 0 : payload.strength !== undefined) {
    throw new Error('Invalid Palace relationship strength. Link requires a finite nonnegative strength; unlink omits it.');
  }
}

function receipt(value: unknown, payload: GraphMutation): GraphReceipt {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return malformed();
  const row = value as Record<string, unknown>;
  if (row.command_id !== payload.command_id || row.database !== payload.database || row.action !== payload.action ||
    row.source_id !== payload.source_id || row.target_id !== payload.target_id || row.relation_type !== payload.relation_type ||
    row.bidirectional !== payload.bidirectional || typeof row.replayed !== 'boolean' || typeof row.saved_at !== 'string' ||
    !row.saved_at || !Number.isFinite(Date.parse(row.saved_at))) return malformed();
  const added = nonnegative(row.added); const removed = nonnegative(row.removed); const revision = nonnegative(row.graph_revision);
  if (revision < 1 ||
    (payload.action === 'link' ? removed !== 0 || added !== (payload.bidirectional && payload.source_id !== payload.target_id ? 2 : 1) : added !== 0 || removed === 0)) return malformed();
  return { command_id: payload.command_id, database: payload.database, action: payload.action,
    source_id: payload.source_id, target_id: payload.target_id, relation_type: payload.relation_type,
    bidirectional: payload.bidirectional, added, removed, graph_revision: revision, saved_at: row.saved_at, replayed: row.replayed };
}

export function palaceGraphMutationRequests(request: Request): PalaceGraphMutationClient {
  return { palaceGraphMutate: async (payload) => {
    validateGraphMutation(payload);
    // The host owns the current graph revision; the command identity is stable.
    const admitted = { ...payload };
    return receipt(await request('command', PALACE_GRAPH_MUTATE, admitted, [PALACE_GRAPH_MUTATE], 30_000), admitted);
  } };
}

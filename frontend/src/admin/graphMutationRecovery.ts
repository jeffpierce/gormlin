import type { GraphMutation } from '../bridge/palaceGraphMutationRequests';
import { validateGraphMutation } from '../bridge/palaceGraphMutationRequests';

const PREFIX = 'gormlin.graph-mutation.pending.v1:';
const MAX_ENTRY_BYTES = 4096;
const GRAPH_MUTATION_KEYS = ['action', 'bidirectional', 'command_id', 'database', 'expected_revision', 'relation_type', 'source_id', 'target_id', 'strength'] as const;

export interface PendingGraphMutation { readonly payload: GraphMutation; readonly raw: string }
export class GraphMutationRecoveryError extends Error { readonly kind = 'recovery-storage'; }
const storage = (): Storage => { if (typeof globalThis.localStorage === 'undefined') throw new GraphMutationRecoveryError('Pending relationship recovery is unavailable in this browser profile.'); return globalThis.localStorage; };
const keyFor = (principal: string): string => `${PREFIX}${encodeURIComponent(principal)}`;
const parse = (raw: string): GraphMutation => {
  if (new TextEncoder().encode(raw).length > MAX_ENTRY_BYTES) throw new GraphMutationRecoveryError('Pending relationship recovery is too large to read.');
  let value: unknown; try { value = JSON.parse(raw); } catch { throw new GraphMutationRecoveryError('Pending relationship recovery is malformed.'); }
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new GraphMutationRecoveryError('Pending relationship recovery is malformed.');
  const payload = value as Record<string, unknown>; const keys = Object.keys(payload).sort(); const allowed = GRAPH_MUTATION_KEYS.filter((key) => key in payload).sort();
  if (keys.join('\u0000') !== allowed.join('\u0000')) throw new GraphMutationRecoveryError('Pending relationship recovery has unknown fields.');
  try { validateGraphMutation(payload as unknown as GraphMutation); } catch { throw new GraphMutationRecoveryError('Pending relationship recovery failed validation.'); }
  return payload as unknown as GraphMutation;
};
export const readPendingGraphMutation = (principal: string): PendingGraphMutation | null => { const raw = storage().getItem(keyFor(principal)); return raw === null ? null : { payload: parse(raw), raw }; };
export const persistPendingGraphMutation = (principal: string, payload: GraphMutation): string => {
  const serialized = JSON.stringify(payload); if (new TextEncoder().encode(serialized).length > MAX_ENTRY_BYTES) throw new GraphMutationRecoveryError('Pending relationship command is too large to retain.');
  const store = storage(); const key = keyFor(principal); const existing = store.getItem(key); if (existing !== null && existing !== serialized) throw new GraphMutationRecoveryError('Another pending relationship command already requires reconciliation.'); if (existing === null) store.setItem(key, serialized); return serialized;
};
export const retirePendingGraphMutation = (principal: string, expectedRaw: string): void => { const store = storage(); const key = keyFor(principal); if (store.getItem(key) !== expectedRaw) throw new GraphMutationRecoveryError('Pending relationship recovery changed before retirement.'); store.removeItem(key); };

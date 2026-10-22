import type { DAGAgentSummary, DAGTaskCounts, DAGLaneDismissal } from './dagWire';

function record(value: unknown, label: string): Record<string, unknown> {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Record<string, unknown>;
}
function count(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed ${label}.`);
  return value as number;
}
export function parseTaskCounts(value: unknown): DAGTaskCounts {
  const x = record(value, 'DAG task counts');
  const out = { total: count(x.total, 'total'), completed: count(x.completed, 'completed'),
    active: count(x.active, 'active'), held: count(x.held, 'held'), failed: count(x.failed, 'failed'),
    cancelled: count(x.cancelled, 'cancelled'), pending: count(x.pending, 'pending'), unknown: count(x.unknown, 'unknown') };
  if (out.completed + out.active + out.held + out.failed + out.cancelled + out.pending + out.unknown !== out.total) {
    throw new Error('Malformed DAG task counts: categories do not match the total.');
  }
  return out;
}
export function parseDAGAgents(value: unknown): readonly DAGAgentSummary[] {
  if (!Array.isArray(value) || value.length > 33) throw new Error('Malformed DAG agent summaries.');
  const seen = new Set<string>();
  return value.map((entry) => {
    const x = record(entry, 'DAG agent');
    if (typeof x.standing_agent_id !== 'string' || !x.standing_agent_id || seen.has(x.standing_agent_id)) throw new Error('Malformed DAG agent identity.');
    seen.add(x.standing_agent_id);
    const dismissal = x.dismissal === undefined ? {} : { dismissal: parseDismissal(x.dismissal) };
    if (x.definition_revision === undefined) {
      if (x.display_name !== undefined || x.enabled !== undefined) throw new Error('Unpinned DAG agent metadata.');
      return { standing_agent_id: x.standing_agent_id, ...dismissal };
    }
    const revision = count(x.definition_revision, 'agent definition revision');
    if (revision === 0) throw new Error('Malformed current DAG agent definition.');
    if (x.definition_refusal !== undefined) {
      const refusal = record(x.definition_refusal, 'DAG agent definition refusal');
      if (refusal.standing_agent_id !== x.standing_agent_id || refusal.revision !== revision
        || typeof refusal.code !== 'string' || !refusal.code.startsWith('ERR-')
        || typeof refusal.cause !== 'string' || !/^[A-Za-z0-9_.:-]{1,128}$/.test(refusal.cause)
        || x.display_name !== undefined || x.enabled !== undefined) throw new Error('Malformed DAG agent definition refusal.');
      return { standing_agent_id: x.standing_agent_id, definition_revision: revision,
        definition_refusal: { standing_agent_id: x.standing_agent_id, revision, code: refusal.code, cause: refusal.cause }, ...dismissal };
    }
    if (typeof x.display_name !== 'string' || !x.display_name || typeof x.enabled !== 'boolean') throw new Error('Malformed current DAG agent definition.');
    return { standing_agent_id: x.standing_agent_id, definition_revision: revision, display_name: x.display_name, enabled: x.enabled, ...dismissal };
  });
}

function parseDismissal(value: unknown): DAGLaneDismissal {
  const x = record(value, 'Board lane dismissal');
  if (typeof x.allowed !== 'boolean' || !['settled', 'work_unsettled'].includes(String(x.reason))
    || x.allowed !== (x.reason === 'settled') || typeof x.activity_token !== 'string'
    || !/^[a-f0-9]{64}$/.test(x.activity_token)) throw new Error('Malformed Board lane dismissal observation.');
  return { allowed: x.allowed, reason: x.reason as DAGLaneDismissal['reason'], activity_token: x.activity_token };
}

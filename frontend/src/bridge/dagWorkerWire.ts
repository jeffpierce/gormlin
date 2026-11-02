// Worker isolation and worker reports on a DAG attempt (dag log_completed /
// log_suggested, and the attempt's git worktree). Both are optional on the wire.
export interface DAGWorktree {
  readonly branch: string; readonly path: string;
  readonly state: 'active' | 'offered' | 'empty' | 'offer_failed';
  readonly proposal_id?: string; readonly error?: string;
}
export interface DAGWorkerReport {
  readonly sequence: number; readonly kind: 'completed' | 'suggested'; readonly text: string; readonly created_at: string;
}

const bad = (label: string): never => { throw new Error(`Malformed ${label}.`); };
const obj = (value: unknown, label: string): Record<string, unknown> => (typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : bad(label));
const str = (value: unknown, label: string): string => (typeof value === 'string' ? value : bad(label));

export function parseDAGWorktree(value: unknown, label: string): DAGWorktree {
  const x = obj(value, label); const state = str(x.state, `${label}.state`);
  if (!['active', 'offered', 'empty', 'offer_failed'].includes(state)) bad(`${label}.state`);
  return { branch: str(x.branch, `${label}.branch`), path: str(x.path, `${label}.path`), state: state as DAGWorktree['state'],
    ...(x.proposal_id === undefined ? {} : { proposal_id: str(x.proposal_id, `${label}.proposal_id`) }),
    ...(x.error === undefined ? {} : { error: str(x.error, `${label}.error`) }) };
}

export function parseDAGWorkerReports(value: unknown, label: string): readonly DAGWorkerReport[] {
  if (!Array.isArray(value)) return bad(label);
  return value.map((item, index) => {
    const x = obj(item, `${label}[${index}]`); const kind = str(x.kind, `${label}[${index}].kind`);
    if (kind !== 'completed' && kind !== 'suggested') bad(`${label}[${index}].kind`);
    if (!Number.isSafeInteger(x.sequence)) bad(`${label}[${index}].sequence`);
    return { sequence: x.sequence as number, kind: kind as DAGWorkerReport['kind'], text: str(x.text, `${label}[${index}].text`), created_at: str(x.created_at, `${label}[${index}].created_at`) };
  });
}

export interface DAGRunWorkspace {
  readonly selection: {
    readonly conversation_id: string;
    readonly revision: number;
    readonly path: string;
    readonly source: 'operation' | 'conversation' | 'general' | 'boot';
  };
  readonly config_revision: number | string;
}

export function parseDAGWorkspace(value: unknown): DAGRunWorkspace {
  const invalid = (): never => { throw new Error('Malformed job workspace observation.'); };
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return invalid();
  const x = value as Record<string, unknown>;
  if (typeof x.selection !== 'object' || x.selection === null || Array.isArray(x.selection)) return invalid();
  const s = x.selection as Record<string, unknown>;
  if (typeof s.conversation_id !== 'string' || !s.conversation_id || !Number.isSafeInteger(s.revision) || (s.revision as number) < 0
    || typeof s.path !== 'string' || (s.path !== '' && !s.path.startsWith('/') && !s.path.startsWith('\\\\') && !/^[A-Za-z]:[\\/]/.test(s.path))
    || typeof s.source !== 'string' || !['operation', 'conversation', 'general', 'boot'].includes(s.source)) return invalid();
  const revision = x.config_revision;
  if (!(typeof revision === 'number' && Number.isSafeInteger(revision) && revision > 0)
    && !(typeof revision === 'string' && /^[1-9][0-9]*$/.test(revision))) return invalid();
  return { selection: { conversation_id: s.conversation_id, revision: s.revision as number, path: s.path,
    source: s.source as DAGRunWorkspace['selection']['source'] }, config_revision: revision as number | string };
}

export const ONBOARDING_WORKSPACE = 'gormlin.onboarding.workspace.v1';
export interface WorkspaceSelection {
  readonly command_id: string;
  readonly status: 'choosing' | 'selected' | 'cancelled' | 'failed';
  readonly path?: string;
  readonly cause?: string;
  readonly config_revision: number;
}
export interface WorkspaceSnapshot {
  readonly schema_version: typeof ONBOARDING_WORKSPACE;
  readonly config_revision: number;
  readonly path: string;
  readonly source: string;
  readonly repository_observed: boolean;
  readonly observed_at: string;
  readonly selection?: WorkspaceSelection;
  readonly selection_error?: string;
}
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const invalid = (): never => { throw new Error('The host returned an incomplete repository observation.'); };
const object = (value: unknown): Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : invalid();
const text = (value: unknown, max = 32768): string => typeof value === 'string' && value.length <= max ? value : invalid();
const revision = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : invalid();
function parse(value: unknown, id?: string): WorkspaceSnapshot {
  const x = object(value);
  if (x.schema_version !== ONBOARDING_WORKSPACE || typeof x.repository_observed !== 'boolean') return invalid();
  let selection: WorkspaceSelection | undefined;
  if (x.selection !== undefined) {
    const s = object(x.selection);
    if (!['choosing', 'selected', 'cancelled', 'failed'].includes(String(s.status))) return invalid();
    selection = { command_id: text(s.command_id, 128), status: s.status as WorkspaceSelection['status'], config_revision: revision(s.config_revision),
      path: s.path === undefined ? undefined : text(s.path), cause: s.cause === undefined ? undefined : text(s.cause, 128) };
    if (!id || selection.command_id !== id || (selection.status === 'selected' && !selection.path)) return invalid();
  }
  const result: WorkspaceSnapshot = { schema_version: ONBOARDING_WORKSPACE, config_revision: revision(x.config_revision), path: text(x.path), source: text(x.source, 64), repository_observed: x.repository_observed,
    observed_at: text(x.observed_at, 64), selection, selection_error: x.selection_error === undefined ? undefined : text(x.selection_error, 128) };
  if (!result.path || !Number.isFinite(Date.parse(result.observed_at)) || (id && !selection && result.selection_error !== 'selection_not_found')) return invalid();
  return result;
}
export function onboardingWorkspaceRequests(request: Request) {
  const invoke = async (action: 'read' | 'choose' | 'cancel', command_id?: string) => parse(await request(action === 'read' ? 'query' : 'command', ONBOARDING_WORKSPACE,
    { action, ...(command_id ? { command_id } : {}) }, [ONBOARDING_WORKSPACE], 15_000), command_id);
  return { readWorkspace: (id?: string) => invoke('read', id), chooseRepository: (id: string) => invoke('choose', id), cancelRepositoryChoice: (id: string) => invoke('cancel', id) };
}

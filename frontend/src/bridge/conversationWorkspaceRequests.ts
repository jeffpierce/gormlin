export const CONVERSATION_WORKSPACE = 'gormlin.conversation.workspace.v1';
export interface WorkspaceScope {
  readonly conversation_id: string;
  readonly attachment_id: string;
  readonly expected_attachment_revision: number;
}
export interface ConversationWorkspace { readonly conversation_id: string; readonly revision: number; readonly path: string }
export interface WorkspaceCommand extends WorkspaceScope {
  readonly command_id: string;
  readonly expected_workspace_revision: number;
  readonly path: string;
}
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const invalid = (): never => { throw new Error('The host returned an incomplete conversation repository observation.'); };
const object = (v: unknown): Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : invalid();
function parse(v: unknown, scope: WorkspaceScope) {
  const x = object(v), w = object(x.workspace);
  if (x.schema_version !== CONVERSATION_WORKSPACE || w.conversation_id !== scope.conversation_id
    || !Number.isSafeInteger(w.revision) || Number(w.revision) < 0 || typeof w.path !== 'string' || w.path.length > 32768) return invalid();
  return { envelope: x, workspace: { conversation_id: scope.conversation_id, revision: Number(w.revision), path: w.path } };
}
export function conversationWorkspaceRequests(request: Request) {
  return {
    async readConversationWorkspace(scope: WorkspaceScope): Promise<ConversationWorkspace> {
      return parse(await request('query', CONVERSATION_WORKSPACE, { action: 'read', ...scope }, [CONVERSATION_WORKSPACE], 15_000), scope).workspace;
    },
    async setConversationWorkspace(command: WorkspaceCommand) {
      const reply = parse(await request('command', CONVERSATION_WORKSPACE, { action: 'set', ...command }, [CONVERSATION_WORKSPACE], 15_000), command);
      if (reply.envelope.command_id !== command.command_id || typeof reply.envelope.receipt_id !== 'string' || !reply.envelope.receipt_id
        || reply.workspace.path !== command.path || reply.workspace.revision <= command.expected_workspace_revision) return invalid();
      return { workspace: reply.workspace, command_id: command.command_id, receipt_id: reply.envelope.receipt_id };
    },
  };
}

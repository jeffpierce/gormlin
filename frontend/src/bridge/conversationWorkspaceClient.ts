import { SchemaConversationWorkspace } from './generated/conversationWorkspace.gen';
import type { ConversationWorkspaceReadReply, ConversationWorkspaceRequest, ConversationWorkspaceScope, ConversationWorkspaceSetReply } from './generated/conversationWorkspace.gen';

export type WorkspaceScope = ConversationWorkspaceScope;
export type WorkspaceCommand = Omit<ConversationWorkspaceRequest, 'action'>;

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationWorkspaceRequests(request: Request) {
  return {
    async readConversationWorkspace(scope: WorkspaceScope) {
      const reply = await request('query', SchemaConversationWorkspace, { action: 'read', ...scope }, [SchemaConversationWorkspace], 15_000) as ConversationWorkspaceReadReply;
      return reply.workspace;
    },
    async setConversationWorkspace(command: WorkspaceCommand) {
      const reply = await request('command', SchemaConversationWorkspace, { action: 'set', ...command }, [SchemaConversationWorkspace], 15_000) as ConversationWorkspaceSetReply;
      return { workspace: reply.workspace, command_id: reply.command_id, receipt_id: reply.receipt_id };
    },
  };
}

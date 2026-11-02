import { SchemaAgentRoute, SchemaConversationSelection, SchemaConversationWindowState } from './generated/conversationContinuity.gen';
import type {
  AgentRouteReadReply, AgentRouteSelectReply, ConversationSelectionCommand, ConversationSelectionReply,
  SelectAgentRouteCommand, StandingRoute, WindowConversationStateCommand, WindowConversationStateReply,
} from './generated/conversationContinuity.gen';

// The host stamps the command identity of a selection; the page sends the rest.
export type ConversationSelectionRequest = Omit<ConversationSelectionCommand, 'command_id'>;

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationContinuityRequests(request: Request) {
  return {
    async conversationSelectionRead() {
      return (await request('query', SchemaConversationSelection, {}, [SchemaConversationSelection]) as ConversationSelectionReply).selection;
    },
    async conversationSelectionSet(command: ConversationSelectionRequest) {
      return (await request('command', SchemaConversationSelection, { ...command }, [SchemaConversationSelection]) as ConversationSelectionReply).selection;
    },
    async conversationWindowStateRead() {
      return (await request('query', SchemaConversationWindowState, {}, [SchemaConversationWindowState]) as WindowConversationStateReply).window_state;
    },
    async conversationWindowStateSet(command: WindowConversationStateCommand) {
      return (await request('command', SchemaConversationWindowState, { ...command }, [SchemaConversationWindowState]) as WindowConversationStateReply).window_state;
    },
    async agentRouteRead(standing_agent_id: string): Promise<StandingRoute> {
      return (await request('query', SchemaAgentRoute, { standing_agent_id }, [SchemaAgentRoute]) as AgentRouteReadReply).agent_route;
    },
    async agentRouteSelect(command: SelectAgentRouteCommand) {
      const reply = await request('command', SchemaAgentRoute, { ...command }, [SchemaAgentRoute]) as AgentRouteSelectReply;
      return { agent_route: reply.agent_route, command_id: command.command_id, receipt_id: reply.receipt_id };
    },
  };
}

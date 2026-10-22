import type { StandingRoute } from './conversationWire';

export const CONVERSATION_SELECTION = 'gormlin.conversation.selection.v1';
export const AGENT_ROUTE = 'gormlin.conversation.agent-route.v1';
export const CONVERSATION_WINDOW_STATE = 'gormlin.conversation.window-state.v1';
export interface ConversationSelection {
  readonly conversation_id: string | null;
  readonly revision: number;
  readonly updated_at: string | null;
}
export interface ConversationSelectionCommand {
  readonly command_id: string;
  readonly conversation_id: string;
  readonly attachment_id: string;
  readonly expected_attachment_revision: number;
  readonly expected_selection_revision: number;
}
export interface AgentRouteCommand {
  readonly command_id: string;
  readonly standing_agent_id: string;
  readonly expected_route_revision: number;
  readonly conversation_id: string;
  readonly expected_head_id: string;
  readonly expected_conversation_generation: number;
}
export interface WindowConversationTab {
  readonly conversation_id: string;
  readonly attachment_id?: string;
  readonly attachment_revision?: number;
}
export interface WindowConversationState {
  readonly window_id: string;
  readonly revision: number;
  readonly initialized: boolean;
  readonly tabs: readonly WindowConversationTab[];
  readonly active_conversation_id: string | null;
  readonly updated_at: string | null;
}
export interface WindowConversationStateCommand {
  readonly command_id: string;
  readonly expected_revision: number;
  readonly tabs: readonly WindowConversationTab[];
  readonly active_conversation_id: string | null;
}
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const invalid = (): never => { throw new Error('The host returned an incomplete conversation continuity observation.'); };
const object = (v: unknown): Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : invalid();
const nonempty = (v: unknown): v is string => typeof v === 'string' && v.length > 0;
const count = (v: unknown): v is number => Number.isSafeInteger(v) && Number(v) >= 0;
function selection(value: unknown): { envelope: Record<string, unknown>; value: ConversationSelection } {
  const envelope = object(value), s = object(envelope.selection);
  if (envelope.schema_version !== CONVERSATION_SELECTION || !count(s.revision)) return invalid();
  if (s.revision === 0) {
    if (s.conversation_id !== null || s.updated_at !== null) return invalid();
  } else if (!nonempty(s.conversation_id) || typeof s.updated_at !== 'string' || !Number.isFinite(Date.parse(s.updated_at))) return invalid();
  return { envelope, value: s as unknown as ConversationSelection };
}
function route(value: unknown, agent: string) {
  const envelope = object(value), r = object(envelope.agent_route), target = object(r.target);
  if (envelope.schema_version !== AGENT_ROUTE || !nonempty(r.standing_route_id) || r.route_key !== agent
    || !count(r.route_revision) || r.route_revision === 0 || target.standing_agent_id !== agent
    || !nonempty(target.conversation_id) || !nonempty(target.head_id) || !count(target.generation)) return invalid();
  return { envelope, value: r as unknown as StandingRoute };
}
function windowState(value: unknown): { envelope: Record<string, unknown>; state: WindowConversationState } {
  const envelope = object(value), s = object(envelope.window_state);
  if (envelope.schema_version !== CONVERSATION_WINDOW_STATE || !nonempty(s.window_id)
    || !count(s.revision) || typeof s.initialized !== 'boolean' || !Array.isArray(s.tabs)
    || (s.active_conversation_id !== null && !nonempty(s.active_conversation_id))
    || (s.updated_at !== null && (typeof s.updated_at !== 'string' || !Number.isFinite(Date.parse(s.updated_at))))) return invalid();
  const ids = new Set<string>();
  for (const item of s.tabs) {
    const tab = object(item);
    if (!nonempty(tab.conversation_id) || ids.has(tab.conversation_id)
      || (tab.attachment_id !== undefined && !nonempty(tab.attachment_id))
      || (tab.attachment_revision !== undefined && !count(tab.attachment_revision))) return invalid();
    ids.add(tab.conversation_id);
  }
  if (s.active_conversation_id !== null && !ids.has(s.active_conversation_id)) return invalid();
  return { envelope, state: s as unknown as WindowConversationState };
}
export function conversationContinuityRequests(request: Request) {
  return {
    async conversationSelectionRead(): Promise<ConversationSelection> {
      return selection(await request('query', CONVERSATION_SELECTION, {}, [CONVERSATION_SELECTION])).value;
    },
    async conversationSelectionSet(command: ConversationSelectionCommand) {
      const reply = selection(await request('command', CONVERSATION_SELECTION, { ...command }, [CONVERSATION_SELECTION]));
      if (reply.envelope.command_id !== command.command_id || !nonempty(reply.envelope.receipt_id)
        || reply.value.conversation_id !== command.conversation_id || reply.value.revision <= command.expected_selection_revision) return invalid();
      return { ...reply.value, command_id: command.command_id, receipt_id: reply.envelope.receipt_id };
    },
    async conversationWindowStateRead(): Promise<WindowConversationState> {
      return windowState(await request('query', CONVERSATION_WINDOW_STATE, {}, [CONVERSATION_WINDOW_STATE])).state;
    },
    async conversationWindowStateSet(command: WindowConversationStateCommand): Promise<WindowConversationState> {
      const reply = windowState(await request('command', CONVERSATION_WINDOW_STATE, { ...command }, [CONVERSATION_WINDOW_STATE]));
      if (reply.envelope.command_id !== command.command_id || !nonempty(reply.envelope.receipt_id)
        || reply.state.revision <= command.expected_revision
        || reply.state.active_conversation_id !== command.active_conversation_id
        || reply.state.tabs.map((tab) => tab.conversation_id).join('\u0000') !== command.tabs.map((tab) => tab.conversation_id).join('\u0000')) return invalid();
      return reply.state;
    },
    async agentRouteRead(standing_agent_id: string): Promise<StandingRoute> {
      return route(await request('query', AGENT_ROUTE, { standing_agent_id }, [AGENT_ROUTE]), standing_agent_id).value;
    },
    async agentRouteSelect(command: AgentRouteCommand) {
      const reply = route(await request('command', AGENT_ROUTE, { ...command }, [AGENT_ROUTE]), command.standing_agent_id);
      if (reply.envelope.command_id !== command.command_id || !nonempty(reply.envelope.receipt_id)
        || reply.value.target.conversation_id !== command.conversation_id || reply.value.target.head_id !== command.expected_head_id
        || reply.value.target.generation !== command.expected_conversation_generation || reply.value.route_revision < command.expected_route_revision) return invalid();
      return { agent_route: reply.value, command_id: command.command_id, receipt_id: reply.envelope.receipt_id };
    },
  };
}

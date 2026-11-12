import { SchemaConversationModelChoice } from './generated/conversationModelChoice.gen';
import type { ConversationModelChoice, ConversationModelChoiceReply, ConversationModelChoiceRequest, ConversationModelDefault } from './generated/conversationModelChoice.gen';
import type { RouteModelChoice } from './routeModelChoiceClient';

export type { ConversationModelChoice, ConversationModelDefault } from './generated/conversationModelChoice.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface ConversationModelChoiceScope {
  readonly attachment_id: string;
  readonly conversation_id: string;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here. The host
// validates every request.
export function conversationModelChoiceRequests(request: Request) {
  const call = async (kind: 'query' | 'command', payload: ConversationModelChoiceRequest): Promise<ConversationModelChoiceReply> =>
    (await request(kind, SchemaConversationModelChoice, { ...payload }, [SchemaConversationModelChoice])) as ConversationModelChoiceReply;
  const choice = (reply: ConversationModelChoiceReply): ConversationModelChoice => {
    if (!reply.model_choice) throw new Error('The host reply carried no conversation model choice.');
    return reply.model_choice;
  };
  const selected = (reply: ConversationModelChoiceReply): ConversationModelDefault => {
    if (!reply.model_default) throw new Error('The host reply carried no principal model default.');
    return reply.model_default;
  };
  return {
    async conversationModelChoiceRead(scope: ConversationModelChoiceScope): Promise<ConversationModelChoice> {
      return choice(await call('query', { action: 'read', ...scope }));
    },
    async conversationModelChoiceSet(scope: ConversationModelChoiceScope, route: RouteModelChoice): Promise<ConversationModelChoice> {
      return choice(await call('command', { action: 'set', command_id: crypto.randomUUID(), ...scope, route_model: route }));
    },
    async conversationModelEffortSet(scope: ConversationModelChoiceScope, effort: string): Promise<ConversationModelChoice> {
      return choice(await call('command', { action: 'set_effort', command_id: crypto.randomUUID(), ...scope, effort }));
    },
    /** An empty choice returns the conversation to "not chosen" (the account setting applies). */
    async conversationModelWindowSet(scope: ConversationModelChoiceScope, windowChoice: '' | 'price_line' | 'full'): Promise<ConversationModelChoice> {
      return choice(await call('command', { action: 'set_window', command_id: crypto.randomUUID(), ...scope, ...(windowChoice === '' ? {} : { window_choice: windowChoice }) }));
    },
    async conversationModelDefaultRead(): Promise<ConversationModelDefault> {
      return selected(await call('query', { action: 'read_default' }));
    },
    async conversationModelDefaultSet(route: RouteModelChoice, callerCommandID?: string): Promise<ConversationModelDefault> {
      return selected(await call('command', { action: 'set_default', command_id: callerCommandID ?? crypto.randomUUID(), route_model: route }));
    },
  };
}

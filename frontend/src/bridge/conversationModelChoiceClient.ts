import { SchemaConversationModelChoice } from './generated/conversationModelChoice.gen';
import type { ConversationModelChoice, ConversationModelChoiceReply, ConversationModelChoiceRequest, ConversationModelDefault } from './generated/conversationModelChoice.gen';
import type { RouteModelChoice } from './routeModelChoiceClient';

export type { ConversationModelChoice, ConversationModelDefault } from './generated/conversationModelChoice.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/** A conversation's model, effort and window choice belong to the conversation; no tab attachment is named. */
export interface ConversationModelChoiceScope {
  readonly conversation_id: string;
}

const record = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);
const nonnegativeInteger = (value: unknown): boolean =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;

/** A response qualifies one exact conversation and its host-owned revision. */
export function isQualifiedModelChoice(value: unknown, conversationId: string): value is ConversationModelChoice {
  if (!record(value) || value.conversation_id !== conversationId || !nonnegativeInteger(value.revision)
    || !['saved', 'agent_preference', 'global_default', 'none'].includes(String(value.source))
    || !['effort', 'effort_override', 'inherited_effort'].every((key) => typeof value[key] === 'string')
    || !['chat', 'agent', 'admin'].includes(String(value.effort_source))
    || !['chat', 'agent', 'admin'].includes(String(value.inherited_effort_source))
    || !['', 'price_line', 'full'].includes(String(value.window_choice))) return false;
  const route = value.route_model;
  if (route === null) return true;
  if (!record(route)) return false;
  return ['account_id', 'route_instance_id', 'route_type_id', 'credential_reference_id', 'billing_lane_id',
    'vendor_model_id', 'execution_mode', 'observation_id'].every((key) => typeof route[key] === 'string')
    && ['route_generation', 'credential_generation', 'configuration_revision'].every((key) => nonnegativeInteger(route[key]))
    && (route.pool_id === undefined || typeof route.pool_id === 'string')
    && (route.explicit_unverified === undefined || typeof route.explicit_unverified === 'boolean');
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here. The host
// validates every request.
export function conversationModelChoiceRequests(request: Request) {
  const call = async (kind: 'query' | 'command', payload: ConversationModelChoiceRequest): Promise<ConversationModelChoiceReply> =>
    (await request(kind, SchemaConversationModelChoice, { ...payload }, [SchemaConversationModelChoice])) as ConversationModelChoiceReply;
  const choice = (reply: ConversationModelChoiceReply, scope: ConversationModelChoiceScope): ConversationModelChoice => {
    if (!isQualifiedModelChoice(reply.model_choice, scope.conversation_id)) throw new Error('The host returned an invalid conversation model choice. Refresh saved state and try again.');
    return reply.model_choice;
  };
  const selected = (reply: ConversationModelChoiceReply): ConversationModelDefault => {
    if (!reply.model_default) throw new Error('The host reply carried no principal model default.');
    return reply.model_default;
  };
  return {
    async conversationModelChoiceRead(scope: ConversationModelChoiceScope): Promise<ConversationModelChoice> {
      return choice(await call('query', { action: 'read', ...scope }), scope);
    },
    async conversationModelChoiceSet(scope: ConversationModelChoiceScope, route: RouteModelChoice): Promise<ConversationModelChoice> {
      return choice(await call('command', { action: 'set', command_id: crypto.randomUUID(), ...scope, route_model: route }), scope);
    },
    async conversationModelEffortSet(scope: ConversationModelChoiceScope, effort: string): Promise<ConversationModelChoice> {
      return choice(await call('command', { action: 'set_effort', command_id: crypto.randomUUID(), ...scope, effort }), scope);
    },
    /** An empty choice returns the conversation to "not chosen" (the account setting applies). */
    async conversationModelWindowSet(scope: ConversationModelChoiceScope, windowChoice: '' | 'price_line' | 'full'): Promise<ConversationModelChoice> {
      return choice(await call('command', { action: 'set_window', command_id: crypto.randomUUID(), ...scope, ...(windowChoice === '' ? {} : { window_choice: windowChoice }) }), scope);
    },
    async conversationModelDefaultRead(): Promise<ConversationModelDefault> {
      return selected(await call('query', { action: 'read_default' }));
    },
    async conversationModelDefaultSet(route: RouteModelChoice, callerCommandID?: string): Promise<ConversationModelDefault> {
      return selected(await call('command', { action: 'set_default', command_id: callerCommandID ?? crypto.randomUUID(), route_model: route }));
    },
  };
}

import { Schema } from './schemas';
import type { RouteModelChoice } from './routeModelChoiceWire';
import { sameRouteModelSelection, validRouteModelChoice } from './routeModelChoiceWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type JsonObject = Record<string, unknown>;

export interface ConversationModelChoice {
  readonly conversation_id: string;
  readonly route_model: RouteModelChoice | null;
  readonly effort: string;
  readonly effort_override: string;
  readonly effort_source: 'chat' | 'agent' | 'admin';
  /** Agent/Admin default with the chat override left out (what applies when the override is not a model level). */
  readonly inherited_effort: string;
  readonly inherited_effort_source: 'agent' | 'admin';
  readonly revision: number;
  readonly source: 'saved' | 'agent_preference' | 'global_default' | 'last_used' | 'none';
}

export interface ConversationModelDefault {
  readonly principal_id: string;
  readonly route_model: RouteModelChoice | null;
  readonly revision: number;
  readonly source: 'global_default' | 'none';
}

export interface ConversationModelChoiceScope {
  readonly attachment_id: string;
  readonly expected_attachment_revision: number;
  readonly conversation_id: string;
}

const object = (value: unknown): JsonObject => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('The host returned an incomplete model choice.');
  return value as JsonObject;
};
const nonempty = (value: unknown): value is string => typeof value === 'string' && value.length > 0;
const revision = (value: unknown): value is number => Number.isSafeInteger(value) && Number(value) >= 0;

function routeModel(value: unknown): RouteModelChoice | null {
  if (value === null) return null;
  if (!validRouteModelChoice(value)) throw new Error('The host returned an incomplete route model selection.');
  return value;
}

export function parseConversationModelChoice(value: unknown, expectedConversationID?: string): ConversationModelChoice {
  const envelope = object(value);
  const raw = object(envelope.model_choice);
  const choice = routeModel(raw.route_model);
  const source = raw.source;
  if (!nonempty(raw.conversation_id) || (expectedConversationID && raw.conversation_id !== expectedConversationID)
    || typeof raw.effort !== 'string' || typeof raw.effort_override !== 'string'
    || !['chat', 'agent', 'admin'].includes(String(raw.effort_source)) || !revision(raw.revision)
    || !['saved', 'agent_preference', 'global_default', 'last_used', 'none'].includes(String(source))
    || ((source === 'none') !== (choice === null))) {
    throw new Error('The host returned an incomplete conversation model choice.');
  }
  return { conversation_id: raw.conversation_id, route_model: choice, effort: raw.effort,
    effort_override: raw.effort_override, effort_source: raw.effort_source as ConversationModelChoice['effort_source'],
    inherited_effort: typeof raw.inherited_effort === 'string' ? raw.inherited_effort : '',
    inherited_effort_source: raw.inherited_effort_source === 'agent' ? 'agent' : 'admin',
    revision: raw.revision, source: source as ConversationModelChoice['source'] };
}

function parseDefault(value: unknown): ConversationModelDefault {
  const envelope = object(value);
  const raw = object(envelope.model_default);
  const choice = routeModel(raw.route_model);
  if (!nonempty(raw.principal_id) || !revision(raw.revision)
    || !['global_default', 'none'].includes(String(raw.source))
    || ((raw.source === 'none') !== (choice === null))) {
    throw new Error('The host returned an incomplete principal model default.');
  }
  return { principal_id: raw.principal_id, route_model: choice, revision: raw.revision,
    source: raw.source as ConversationModelDefault['source'] };
}

export function conversationModelChoiceRequests(request: Request) {
  return {
    async conversationModelChoiceRead(scope: ConversationModelChoiceScope): Promise<ConversationModelChoice> {
      return parseConversationModelChoice(await request('query', Schema.ConversationModelChoice,
        { action: 'read', ...scope }, [Schema.ConversationModelChoice]), scope.conversation_id);
    },
    async conversationModelChoiceSet(scope: ConversationModelChoiceScope, route: RouteModelChoice): Promise<ConversationModelChoice> {
      if (!validRouteModelChoice(route)) throw new Error('The selected route model is incomplete.');
      const commandID = crypto.randomUUID();
      const reply = await request('command', Schema.ConversationModelChoice,
        { action: 'set', command_id: commandID, ...scope, route_model: route }, [Schema.ConversationModelChoice]);
      const envelope = object(reply);
      if (envelope.command_id !== commandID) throw new Error('The host acknowledgement did not match the model choice command.');
      const choice = parseConversationModelChoice(reply, scope.conversation_id);
      if (choice.source !== 'saved' || choice.route_model === null || choice.revision < 1
        || !sameRouteModelSelection(choice.route_model, route)) {
        throw new Error('The host acknowledgement did not contain the saved model choice.');
      }
      return choice;
    },
    async conversationModelEffortSet(scope: ConversationModelChoiceScope, effort: string): Promise<ConversationModelChoice> {
      if (typeof effort !== 'string' || effort.length > 128 || /[\u0000-\u001f]/.test(effort)) throw new Error('The selected effort is invalid.');
      const commandID = crypto.randomUUID();
      const reply = await request('command', Schema.ConversationModelChoice,
        { action: 'set_effort', command_id: commandID, ...scope, effort }, [Schema.ConversationModelChoice]);
      const envelope = object(reply);
      if (envelope.command_id !== commandID) throw new Error('The host acknowledgement did not match the effort command.');
      const choice = parseConversationModelChoice(reply, scope.conversation_id);
      if (choice.effort_override !== effort || choice.revision < 1) throw new Error('The host acknowledgement did not contain the saved effort choice.');
      return choice;
    },
    async conversationModelDefaultRead(): Promise<ConversationModelDefault> {
      return parseDefault(await request('query', Schema.ConversationModelChoice,
        { action: 'read_default' }, [Schema.ConversationModelChoice]));
    },
    async conversationModelDefaultSet(route: RouteModelChoice, callerCommandID?: string): Promise<ConversationModelDefault> {
      if (!validRouteModelChoice(route)) throw new Error('The selected route model is incomplete.');
      const commandID = callerCommandID ?? crypto.randomUUID();
      if (!nonempty(commandID) || commandID.length > 128) throw new Error('The default model command identity is invalid.');
      const reply = await request('command', Schema.ConversationModelChoice,
        { action: 'set_default', command_id: commandID, route_model: route }, [Schema.ConversationModelChoice]);
      const envelope = object(reply);
      if (envelope.command_id !== commandID) throw new Error('The host acknowledgement did not match the default model command.');
      const selected = parseDefault(reply);
      if (selected.source !== 'global_default' || selected.route_model === null || selected.revision < 1
        || !sameRouteModelSelection(selected.route_model, route)) {
        throw new Error('The host acknowledgement did not contain the saved principal model default.');
      }
      return selected;
    },
  };
}

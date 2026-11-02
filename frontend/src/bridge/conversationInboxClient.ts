import {
  SchemaConversationStop, SchemaInboxEdit, SchemaInboxList, SchemaInboxRemove, SchemaInboxSubmit,
} from './generated/conversationInbox.gen';
import type {
  Content, ConversationStopReply, InboxItem, InboxItemReply, InboxListReply, InboxStopIntent,
} from './generated/conversationInbox.gen';
import type { RouteModelChoice } from './routeModelChoiceClient';

export type { InboxItem } from './generated/conversationInbox.gen';

/** The open conversation attachment a page request is made against. */
export interface ConversationScope {
  readonly conversation_id: string;
  readonly standing_agent_id: string;
  readonly head_id: string;
  readonly generation: number;
  readonly attachment_id: string;
  readonly attachment_revision: number;
  readonly endpoint_id?: string;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

const attachment = (scope: ConversationScope) =>
  ({ attachment_id: scope.attachment_id, attachment_revision: scope.attachment_revision, conversation_id: scope.conversation_id });

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationInboxRequests(request: Request) {
  const invoke = <R>(kind: 'query' | 'command', schema: string, payload: Record<string, unknown>) =>
    request(kind, schema, payload, [schema]) as Promise<R>;
  return {
    conversationInboxSubmit: async (scope: ConversationScope, itemID: string, content: Content, mode: 'accumulate' | 'interrupt', routeModel?: RouteModelChoice): Promise<InboxItem> =>
      (await invoke<InboxItemReply>('command', SchemaInboxSubmit, { ...attachment(scope), item_id: itemID, content, mode, route_model: routeModel })).item,
    conversationInboxList: async (scope: ConversationScope): Promise<readonly InboxItem[]> =>
      (await invoke<InboxListReply>('query', SchemaInboxList, attachment(scope))).items,
    conversationInboxEdit: async (scope: ConversationScope, target: InboxItem, content: Content): Promise<InboxItem> =>
      (await invoke<InboxItemReply>('command', SchemaInboxEdit, { ...attachment(scope), item_id: target.item_id, expected_revision: target.revision, content })).item,
    conversationInboxRemove: async (scope: ConversationScope, target: InboxItem): Promise<InboxItem> =>
      (await invoke<InboxItemReply>('command', SchemaInboxRemove, { ...attachment(scope), item_id: target.item_id, expected_revision: target.revision })).item,
    conversationStop: (scope: ConversationScope, intent: InboxStopIntent = 'stop') =>
      invoke<ConversationStopReply>('command', SchemaConversationStop, { ...attachment(scope), intent }),
  };
}

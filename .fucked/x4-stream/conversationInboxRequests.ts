import type { ConversationScope } from './conversationWire';
import type { RouteModelChoice } from './routeModelChoiceClient';
import type { TranscriptProvenance } from '../shell/Transcript';

export interface InboxItem {
  readonly provenance?: TranscriptProvenance;
  readonly item_id: string; readonly conversation_id: string; readonly arrival_sequence?: number;
  readonly origin: 'operator' | 'agent' | 'wake' | 'job'; readonly source_ref?: string; readonly transport?: string; readonly edited_by?: string;
  readonly content: { readonly blocks: readonly Record<string, unknown>[] };
  readonly state: 'pending' | 'preparing' | 'delivered' | 'removed' | 'failed';
  readonly revision: number; readonly created_at: string; readonly operation_id?: string;
  readonly boundary?: 'tool_round' | 'next_turn'; readonly sequence?: number; readonly cause?: string;
}
type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
const prefix = 'gormlin.conversation.inbox.';
function item(value: unknown): InboxItem {
  const row = (value as { item?: InboxItem })?.item;
  if (!row || typeof row.item_id !== 'string' || typeof row.revision !== 'number' || !Array.isArray(row.content?.blocks)) throw new Error('Malformed conversation inbox reply.');
  return row;
}
export function conversationInboxRequests(request: Request) {
  const invoke = (action: string, payload: Record<string, unknown>, query = false) => {
    const schema = `${prefix}${action}.v1`;
    return request(query ? 'query' : 'command', schema, payload, [schema]);
  };
  return {
    conversationInboxSubmit: (scope: ConversationScope, itemID: string, content: InboxItem['content'], mode: 'accumulate' | 'interrupt', routeModel?: RouteModelChoice) =>
      invoke('submit', { ...scope, item_id: itemID, content, mode, route_model: routeModel }).then(item),
    conversationInboxList: async (scope: ConversationScope): Promise<readonly InboxItem[]> => {
      const result = await invoke('list', { ...scope }, true) as { items?: unknown };
      if (!Array.isArray(result?.items)) throw new Error('Malformed conversation inbox list.');
      return result.items.map((value) => item({ item: value }));
    },
    conversationInboxEdit: (scope: ConversationScope, target: InboxItem, content: InboxItem['content']) =>
      invoke('edit', { ...scope, item_id: target.item_id, expected_revision: target.revision, content }).then(item),
    conversationInboxRemove: (scope: ConversationScope, target: InboxItem) =>
      invoke('remove', { ...scope, item_id: target.item_id, expected_revision: target.revision }).then(item),
    conversationStop: (scope: ConversationScope, intent: 'stop' | 'interrupt' = 'stop') => request('command', 'gormlin.conversation.stop.v1', { ...scope, intent }, ['gormlin.conversation.stop.v1']),
  };
}

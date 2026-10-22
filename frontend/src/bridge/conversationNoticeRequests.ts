import type { ConversationScope } from './conversationWire';
export interface ConversationNotice {
  readonly notice_id: string; readonly conversation_id: string; readonly code: string; readonly message: string;
  readonly anchor_operation_id?: string; readonly generation: number; readonly sequence: number; readonly historical: boolean;
  readonly occurrences: readonly { readonly event_id: string; readonly observed_at: string }[];
}
type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
export function conversationNoticeRequests(request: Request) {
  return {
    conversationNoticeRecord: async (scope: ConversationScope, notice: ConversationNotice, eventID: string): Promise<ConversationNotice> => {
      const schema = 'gormlin.conversation.notice.record.v1';
      const result = await request('command', schema, { ...scope, notice, event_id: eventID }, [schema]) as { notice: ConversationNotice };
      if (!result.notice || !Array.isArray(result.notice.occurrences)) throw new Error('Malformed notice receipt.');
      return result.notice;
    },
    conversationNoticeList: async (scope: ConversationScope): Promise<readonly ConversationNotice[]> => {
      const schema = 'gormlin.conversation.notice.list.v1';
      const result = await request('query', schema, { ...scope }, [schema]) as { notices: ConversationNotice[] };
      if (!Array.isArray(result.notices)) throw new Error('Malformed notice history.');
      return result.notices;
    },
  };
}

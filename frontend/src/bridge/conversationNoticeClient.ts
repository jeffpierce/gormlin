import { SchemaNoticeList, SchemaNoticeRecord } from './generated/conversationNotice.gen';
import type { ConversationNotice, ConversationNoticeListReply, ConversationNoticeListRequest, ConversationNoticeRecordReply } from './generated/conversationNotice.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function conversationNoticeRequests(request: Request) {
  return {
    conversationNoticeRecord: async (scope: ConversationNoticeListRequest, notice: ConversationNotice, eventID: string): Promise<ConversationNotice> =>
      (await request('command', SchemaNoticeRecord, { ...scope, notice, event_id: eventID }, [SchemaNoticeRecord]) as ConversationNoticeRecordReply).notice,
    conversationNoticeList: async (scope: ConversationNoticeListRequest): Promise<readonly ConversationNotice[]> =>
      (await request('query', SchemaNoticeList, { ...scope }, [SchemaNoticeList]) as ConversationNoticeListReply).notices,
  };
}

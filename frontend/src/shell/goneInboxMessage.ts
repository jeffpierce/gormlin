import { mergeControllerFrames, type ConversationController } from './conversationControllerState';
import { typedErrorRow } from './transcriptModel';
import type { ConversationJournal } from './useConversationJournal';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

export function noteGoneMessage(chat: ConversationController, itemID: string, text: string,
  mutate: ConversationJournal['mutate'], announce?: (level: 'polite', message: string) => void) {
  const delivered = chat.inbox.some((item) => item.item_id === itemID && item.state === 'delivered')
    || chat.messages.some((row) => row.segments.some((part) => part.kind === 'inbox'
      && part.deliveryState === 'delivered' && part.itemIDs.includes(itemID)));
  const message = delivered ? 'This message was already delivered.'
    : 'This message is no longer queued. It may already have been delivered.';
  // Local notice history retains the message field. Only its first line is a summary.
  const row = typedErrorRow('NOTICE-INBOX-GONE', `${message}\n${text}`);
  mutate(chat.id, (latest) => mergeControllerFrames({ ...latest, notices: [...latest.notices, row] }, [], true));
  announce?.('polite', message);
  reportActiveUIEvent({ level: 'info', event: 'conversation.send.take_back', surface: 'chat', conversation_id: chat.id,
    cause: 'already-gone', fields: { item_id: itemID, decision: delivered ? 'delivered' : 'delivery_unknown' } });
}

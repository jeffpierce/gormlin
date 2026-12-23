import { mergeControllerFrames, type ConversationController } from './conversationControllerState';
import { typedErrorRow } from './transcriptModel';
import type { ConversationJournal } from './useConversationJournal';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

export function noteGoneMessage(chat: ConversationController, itemID: string, text: string,
  mutate: ConversationJournal['mutate'], announce?: (level: 'polite', message: string) => void) {
  const message = 'This message is no longer queued. It may already have been delivered.';
  // Local notice history retains the message field. Only its first line is a summary.
  const row = typedErrorRow('NOTICE-INBOX-GONE', `${message}\n${text}`);
  mutate(chat.id, (latest) => mergeControllerFrames({ ...latest, notices: [...latest.notices, row] }, [], true));
  announce?.('polite', message);
  reportActiveUIEvent({ level: 'info', event: 'conversation.send.take_back', surface: 'chat', conversation_id: chat.id,
    cause: 'already-gone', fields: { item_id: itemID } });
}

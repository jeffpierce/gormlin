import type { ConversationAttachment } from '../bridge/generated/conversation.gen';
import {
  readConversationSelection,
  rememberConversationSelection,
  type ConversationSelectionClient,
  type ConversationSelectionSnapshot,
} from './conversationSelectionPersistence';

export function createConversationSelectionWriter(client: ConversationSelectionClient, announce: (text: string) => void) {
  let queue = Promise.resolve();
  const read = (): Promise<ConversationSelectionSnapshot | null> => readConversationSelection(client);
  const write = (conversationID: string, attachment: ConversationAttachment): void => {
    queue = queue.then(async () => {
      await rememberConversationSelection(client, { conversation_id: conversationID, attachment_id: attachment.attachment_id });
    }).catch((cause: unknown) => {
      announce(`The selected conversation is open, but it could not be saved for the next start: ${cause instanceof Error ? cause.message : 'the host did not confirm it'}.`);
    });
  };
  return { read, write };
}

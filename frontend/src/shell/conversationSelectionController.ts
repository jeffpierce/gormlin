import type { ConversationAttachment } from '../bridge/conversationWire';
import {
  newConversationSelectionCommandID,
  readConversationSelection,
  rememberConversationSelection,
  type ConversationSelectionClient,
  type ConversationSelectionSnapshot,
} from './conversationSelectionPersistence';

export function createConversationSelectionWriter(client: ConversationSelectionClient, announce: (text: string) => void) {
  let revision = 0;
  let queue = Promise.resolve();
  const read = async (): Promise<ConversationSelectionSnapshot | null> => {
    const snapshot = await readConversationSelection(client);
    if (snapshot !== null) revision = snapshot.revision;
    return snapshot;
  };
  const write = (conversationID: string, attachment: ConversationAttachment): void => {
    let commandID: string;
    try { commandID = newConversationSelectionCommandID(); }
    catch { announce('The conversation selection could not be saved because command identity is unavailable.'); return; }
    queue = queue.then(async () => {
      const current = await read();
      const snapshot = await rememberConversationSelection(client, {
        command_id: commandID, conversation_id: conversationID, attachment_id: attachment.attachment_id,
        expected_attachment_revision: attachment.attachment_revision,
        expected_selection_revision: current?.revision ?? revision,
      });
      if (snapshot !== null) revision = snapshot.revision;
    }).catch(async () => {
      // A lost reply does not establish that the host rejected the write.
      // Reconcile the durable preference without sending a replacement command.
      try {
        const saved = await read();
        if (saved?.conversation_id === conversationID) return;
        announce('The selected conversation is open, but its saved selection was not confirmed. A restart may open the previously saved conversation.');
      } catch {
        announce('The selected conversation is open, but the host could not confirm which conversation will reopen after a restart.');
      }
    });
  };
  return { read, write };
}

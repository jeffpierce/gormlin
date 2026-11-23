import type { HostClient } from '../bridge/client';
import type { ConversationScope, InboxItem } from '../bridge/conversationInboxClient';
import { typedErrorOf } from './transcriptModel';

/** The person's removal of their own queued message. A host that does not have the
 * message (yet) answers inbox_missing; that is not a failure: a submit still on its
 * way is removed when it lands (useConversationInbox). Any other answer, such as
 * "already handed to the model", is the host's plain reply and is shown as it is. */
export async function removeInboxItem(client: HostClient, scope: ConversationScope, item: InboxItem): Promise<void> {
  try { await client.conversationInboxRemove(scope, item); }
  catch (error) { if (typedErrorOf(error)?.causeType !== 'inbox_missing') throw error; }
}

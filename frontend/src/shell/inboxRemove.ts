import type { HostClient } from '../bridge/client';
import type { InboxItem } from '../bridge/conversationInboxClient';
import { causeTypeOf } from '../bridge/refusalCause';

/** What the host's answer to a removal means. 'removed' is the host dropping the
 * queued copy now. 'already-gone' is the host holding no queued copy of this
 * message at all: it was delivered, settled or dropped, so there is nothing
 * left to take back and the person's text is the only copy left. */
export type InboxRemoval = 'removed' | 'already-gone';

/** The person's removal of their own queued message. A host that does not have
 * the message queued cannot remove it: that is the outcome the person asked
 * for, not a failure. The host classifies that refusal as a target that is not
 * there; any other answer, such as "already handed to the model", is the
 * host's plain reply and is shown as it is. */
export async function removeInboxItem(client: HostClient, item: InboxItem): Promise<InboxRemoval> {
  try { await client.conversationInboxRemove(item); return 'removed'; }
  catch (error) { if (causeTypeOf(error) !== 'target-not-found') throw error; return 'already-gone'; }
}

/** What the page already did with one message. */
export type ReturnState = 'none' | 'attempted' | 'returned';
export interface ReturnLedger {
  readonly state: (itemID: string) => ReturnState;
  /** Claims the one take-back of a message. An automatic take-back (the page
   * returning an undelivered message by itself) is claimed once; the person's
   * own button may try again after a failure, but never once the text is back. */
  readonly claim: (itemID: string, automatic: boolean) => boolean;
  readonly markReturned: (itemID: string) => void;
}

/** One take-back per message. The page shows the same queue in more than one
 * place (the chat and a board pane draw it), and a message taken back twice
 * would put the person's text into the composer twice. */
export function createReturnLedger(): ReturnLedger {
  const states = new Map<string, ReturnState>();
  return {
    state: (itemID) => states.get(itemID) ?? 'none',
    claim: (itemID, automatic) => {
      const state = states.get(itemID) ?? 'none';
      if (state === 'returned') return false;
      if (automatic && state === 'attempted') return false;
      states.set(itemID, 'attempted');
      return true;
    },
    markReturned: (itemID) => { states.set(itemID, 'returned'); },
  };
}

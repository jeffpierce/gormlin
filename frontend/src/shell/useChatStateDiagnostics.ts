import { useEffect, useRef } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { newChatStateReports, type ChatStateCauses } from './chatStateReports';

/** The host's own bookkeeping (a read that failed, a list that is stale, state not ready) is never drawn in the chat.
 * Each cause goes to the diagnostic log once instead, at INFO: the read runs again on the next push that moves it, so
 * nobody can act on it, and Diagnostics shows only what Jeff can act on ('Chat state model inventory unread' was a
 * WARN there, Mon 2026-11-30 15:01 PT). */
export function useChatStateDiagnostics(conversationId: string | undefined, causes: ChatStateCauses): void {
  const last = useRef(new Map<string, string>());
  const key = JSON.stringify([conversationId ?? '', causes]);
  useEffect(() => {
    for (const { event, cause } of newChatStateReports(last.current, causes)) {
      reportActiveUIEvent({ level: 'info', event, surface: 'chat', cause, ...(conversationId ? { conversation_id: conversationId } : {}) });
    }
  // The key is the causes as text; the record itself is a new object on every render.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
}

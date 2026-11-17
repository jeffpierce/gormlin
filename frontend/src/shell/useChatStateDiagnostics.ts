import { useEffect, useRef } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { newChatStateReports, type ChatStateCauses } from './chatStateReports';

/** The host's own bookkeeping (a read that failed, a list that is stale, state not ready) is never drawn in the chat.
 * Each cause goes to the diagnostic log once instead; the read itself runs again on the next push that moves it. */
export function useChatStateDiagnostics(conversationId: string | undefined, causes: ChatStateCauses): void {
  const last = useRef(new Map<string, string>());
  const key = JSON.stringify([conversationId ?? '', causes]);
  useEffect(() => {
    for (const { event, cause } of newChatStateReports(last.current, causes)) {
      reportActiveUIEvent({ level: 'warn', event, surface: 'chat', cause, ...(conversationId ? { conversation_id: conversationId } : {}) });
    }
  // The key is the causes as text; the record itself is a new object on every render.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
}

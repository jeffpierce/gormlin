import { useCallback, type MutableRefObject } from 'react';
import type { HostClient } from '../bridge/client';
import { prependControllerHistory, sameAttachment, type ConversationController } from './conversationControllerState';
import type { ConversationHistoryWindow } from './conversationHistory';
import { typedErrorOf } from './transcriptModel';

export function useOlderConversationHistory(
  client: HostClient,
  current: MutableRefObject<Record<string, ConversationController>>,
  mutate: (id: string, apply: (item: ConversationController) => ConversationController) => void,
  alive: MutableRefObject<boolean>,
  epochs: MutableRefObject<Map<string, number>>,
) {
  return useCallback(async (id: string, signal: AbortSignal) => {
    const before = current.current[id];
    const attachment = before?.attachment ?? null;
    const history = before?.history;
    const cursor = history?.olderCursor;
    if (!alive.current || signal.aborted || !before?.hydrated || !attachment ||
        !history || !sameAttachment(history.attachment, attachment) || !cursor || history.loadingOlder || history.olderFailure === 'refresh') return;

    const epoch = epochs.current.get(id);
    const update = (apply: (item: ConversationController, window: ConversationHistoryWindow) => ConversationController) => {
      if (!alive.current || epochs.current.get(id) !== epoch) return;
      mutate(id, (item) => item.history?.olderCursor === cursor && sameAttachment(item.attachment, attachment)
        ? apply(item, item.history) : item);
    };
    update((item, window) => ({ ...item, history: { ...window, loadingOlder: true, olderFailure: null } }));
    const cancel = () => update((item, window) => ({ ...item, history: { ...window, loadingOlder: false } }));
    signal.addEventListener('abort', cancel, { once: true });
    try {
      const page = await client.conversationHistory({ conversation_id: id, older_cursor: cursor });
      if (!signal.aborted) update((item) => prependControllerHistory(item, page));
    } catch (error) {
      if (!signal.aborted) update((item, window) => {
        const code = typedErrorOf(error)?.code;
        const needsFreshHistory = code === 'ERR-ATTACHMENT-STALE' || code === 'ERR-PROTOCOL-UNQUALIFIED';
        void client.uiEvent({ level: 'warn', event: 'chat.history.older_failed', surface: 'chat',
          conversation_id: id, cause: code ?? 'history_read_failed', fields: { recovery: needsFreshHistory ? 'refresh' : 'retry' } })
          .catch(() => undefined);
        return { ...item, history: { ...window, loadingOlder: false, olderFailure: needsFreshHistory ? 'refresh' : 'retry' } };
      });
    } finally {
      signal.removeEventListener('abort', cancel);
    }
  }, [client, current, mutate, alive, epochs]);
}

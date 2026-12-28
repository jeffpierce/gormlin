import { useCallback, useRef, type MutableRefObject } from 'react';
import type { ConversationController } from './conversationControllerState';

type DraftMutation = (id: string, update: (item: ConversationController) => ConversationController) => void;
export interface ConversationDraftStore {
  readonly getSnapshot: () => string;
  readonly subscribe: (listener: () => void) => () => void;
}

/** Gives each composer a draft subscription without sending keystrokes through Layout state.
 * The id '' is the message box while no chat is open: what is typed there belongs to the chat that opens next. */
export function useConversationDraftStore(current: MutableRefObject<Record<string, ConversationController>>, activeID: MutableRefObject<string | null>, mutateController: DraftMutation) {
  const beforeChat = useRef('');
  const listeners = useRef(new Map<string, Set<() => void>>());
  const stores = useRef(new Map<string, ConversationDraftStore>());
  const notify = useCallback((id: string) => { for (const listener of listeners.current.get(id) ?? []) listener(); }, []);
  const mutate = useCallback((id: string, update: (item: ConversationController) => ConversationController) => {
    const before = current.current[id]?.draft;
    mutateController(id, update);
    if (current.current[id]?.draft !== before) notify(id);
  }, [current, mutateController, notify]);
  const setDraft = useCallback((id: string, draft: string) => {
    if (id === '') { if (beforeChat.current !== draft) { beforeChat.current = draft; notify(id); } return; }
    const item = current.current[id];
    if (item && item.draft !== draft) { current.current = { ...current.current, [id]: { ...item, draft } }; notify(id); }
  }, [current, notify]);
  /** The chat about to be shown takes the text over, before the box is drawn for it, so the box sees no other text. */
  const giveTyped = useCallback((id: string) => {
    if (beforeChat.current === '' || current.current[id] === undefined) return;
    mutate(id, (item) => ({ ...item, draft: [item.draft, beforeChat.current].filter(Boolean).join('\n') }));
    beforeChat.current = '';
  }, [current, mutate]);
  const storeFor = useCallback((id: string) => {
    let store = stores.current.get(id);
    if (!store) {
      store = { getSnapshot: () => id === '' ? current.current[activeID.current ?? '']?.draft ?? beforeChat.current : current.current[id]?.draft ?? '', subscribe: (listener) => {
        const target = listeners.current.get(id) ?? new Set(); target.add(listener); listeners.current.set(id, target);
        return () => { target.delete(listener); if (target.size === 0) listeners.current.delete(id); };
      } };
      stores.current.set(id, store);
    }
    return store;
  }, [activeID, current]);
  return { mutate, setDraft, giveTyped, storeFor, notify };
}

import { useCallback, useRef, type MutableRefObject } from 'react';
import type { ConversationController } from './conversationControllerState';

type DraftMutation = (id: string, update: (item: ConversationController) => ConversationController) => void;
export interface ConversationDraftStore {
  readonly getSnapshot: () => string;
  readonly subscribe: (listener: () => void) => () => void;
}

/** Gives each composer a draft subscription without sending keystrokes through Layout state. */
export function useConversationDraftStore(current: MutableRefObject<Record<string, ConversationController>>, mutateController: DraftMutation) {
  const listeners = useRef(new Map<string, Set<() => void>>());
  const stores = useRef(new Map<string, ConversationDraftStore>());
  const notify = useCallback((id: string) => { for (const listener of listeners.current.get(id) ?? []) listener(); }, []);
  const mutate = useCallback((id: string, update: (item: ConversationController) => ConversationController) => {
    const before = current.current[id]?.draft;
    mutateController(id, update);
    if (current.current[id]?.draft !== before) notify(id);
  }, [current, mutateController, notify]);
  const setDraft = useCallback((id: string, draft: string) => {
    const item = current.current[id];
    if (item && item.draft !== draft) { current.current = { ...current.current, [id]: { ...item, draft } }; notify(id); }
  }, [current, notify]);
  const storeFor = useCallback((id: string) => {
    let store = stores.current.get(id);
    if (!store) {
      store = { getSnapshot: () => current.current[id]?.draft ?? '', subscribe: (listener) => {
        const target = listeners.current.get(id) ?? new Set(); target.add(listener); listeners.current.set(id, target);
        return () => { target.delete(listener); if (target.size === 0) listeners.current.delete(id); };
      } };
      stores.current.set(id, store);
    }
    return store;
  }, [current]);
  return { mutate, setDraft, storeFor, notify };
}

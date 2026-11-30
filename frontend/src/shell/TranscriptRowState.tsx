import { createContext, useCallback, useContext, useEffect, useRef, useSyncExternalStore, type ReactNode } from 'react';

type Listener = () => void;
interface RowStateStore {
  get<T>(key: string, initial: T): T;
  set<T>(key: string, value: T): void;
  subscribe(key: string, listener: Listener): () => void;
  trackCleanup(key: string, cleanup: () => void): void;
  dispose(): void;
}

const MAX_CACHED_ROW_VALUES = 50_000;
function createStore(): RowStateStore {
  const values = new Map<string, unknown>();
  const listeners = new Map<string, Set<Listener>>();
  const cleanups = new Map<string, () => void>();
  return {
    get<T>(key: string, initial: T): T { return values.has(key) ? values.get(key) as T : initial; },
    set(key, value) {
      values.delete(key);
      values.set(key, value);
      while (values.size > MAX_CACHED_ROW_VALUES) {
        const oldest = values.keys().next().value as string;
        values.delete(oldest);
        cleanups.get(oldest)?.(); cleanups.delete(oldest);
      }
      listeners.get(key)?.forEach((listener) => listener());
    },
    subscribe(key, listener) {
      const set = listeners.get(key) ?? new Set<Listener>();
      set.add(listener); listeners.set(key, set);
      return () => { set.delete(listener); if (set.size === 0) listeners.delete(key); };
    },
    trackCleanup(key, cleanup) {
      cleanups.get(key)?.(); cleanups.delete(key); cleanups.set(key, cleanup);
      while (cleanups.size > MAX_CACHED_ROW_VALUES) {
        const oldest = cleanups.keys().next().value as string;
        cleanups.get(oldest)?.(); cleanups.delete(oldest);
      }
    },
    dispose() { for (const cleanup of cleanups.values()) cleanup(); cleanups.clear(); values.clear(); listeners.clear(); },
  };
}

const EMPTY_STORE = createStore();
const TranscriptRowStateContext = createContext<RowStateStore>(EMPTY_STORE);

/** State belongs to this mounted conversation transcript, not a virtual row instance. */
export function TranscriptRowStateProvider({ children }: { readonly children: ReactNode }) {
  const storeRef = useRef<RowStateStore | null>(null);
  if (storeRef.current === null) storeRef.current = createStore();
  const store = storeRef.current;
  useEffect(() => () => store.dispose(), [store]);
  return <TranscriptRowStateContext.Provider value={store}>{children}</TranscriptRowStateContext.Provider>;
}

export function useTranscriptRowCleanup(rowKey: string, field: string): (cleanup: () => void) => void {
  const store = useContext(TranscriptRowStateContext);
  const key = `${rowKey}\u0000${field}`;
  return useCallback((cleanup: () => void) => store.trackCleanup(key, cleanup), [store, key]);
}

export function useTranscriptRowValue<T>(rowKey: string, field: string, initial: T): readonly [T, (next: T | ((current: T) => T)) => void] {
  const store = useContext(TranscriptRowStateContext);
  const key = `${rowKey}\u0000${field}`;
  const subscribe = useCallback((listener: Listener) => store.subscribe(key, listener), [store, key]);
  const getSnapshot = useCallback(() => store.get(key, initial), [store, key, initial]);
  const value = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  const setValue = useCallback((next: T | ((current: T) => T)) => {
    store.set(key, typeof next === 'function' ? (next as (current: T) => T)(store.get(key, initial)) : next);
  }, [store, key, initial]);
  return [value, setValue];
}

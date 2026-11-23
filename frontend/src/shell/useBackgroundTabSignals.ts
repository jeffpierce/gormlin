import { useEffect, useRef } from 'react';
import type { HostClient } from '../bridge/client';
import type { ComposerOperationState } from './composerTypes';
import type { ConversationController, TabSignal } from './conversationControllerState';
import { operationStates, signalAnnouncement, signalFor, strongerSignal } from './backgroundTabSignals';

type Baseline = { readonly key: string; readonly states: ReadonlyMap<string, ComposerOperationState> };
type Announce = (level: 'polite' | 'assertive', text: string) => void;

/**
 * Marks inactive chat tabs when one of their turns finishes, fails, or starts
 * waiting on the operator. Every opened tab is already polled, so this only
 * compares each controller's operations with what was seen before. A dormant
 * tab (listed, never opened this session) has no operations to compare; its
 * glyph comes from chatTabState's host-pushed live-operations rule instead. A tab's
 * baseline resets on (re)hydration so restored history never reads as new.
 * Mute suppresses the unread count and the announcement; the glyph stays,
 * because it is the tab's state, not a notification. Whatever made a tab
 * active (a click, closing its neighbour, a restore), its outcome is now in
 * view, so its unread count and signal clear here, not only in select().
 */
export function useBackgroundTabSignals(client: HostClient, controllers: Readonly<Record<string, ConversationController>>,
  activeId: string | null, mutate: (id: string, update: (item: ConversationController) => ConversationController) => void,
  announce?: Announce) {
  const baselines = useRef(new Map<string, Baseline>());
  const announceRef = useRef(announce); announceRef.current = announce;
  useEffect(() => {
    const events: { id: string; signal: TabSignal; count: number; title: string; muted: boolean }[] = [];
    const seen: string[] = [];
    for (const id of [...baselines.current.keys()]) if (controllers[id] === undefined) baselines.current.delete(id);
    for (const [id, item] of Object.entries(controllers)) {
      const key = `${item.attachment?.attachment_id ?? ''}:${item.attachment?.attachment_revision ?? 0}:${item.hydrated}`;
      const states = operationStates(item);
      const previous = baselines.current.get(id);
      baselines.current.set(id, { key, states });
      if (id === activeId && (item.unread > 0 || item.signal !== null)) seen.push(id);
      if (!item.hydrated || previous === undefined || previous.key !== key || id === activeId) continue;
      let signal: TabSignal | null = null; let count = 0;
      for (const [operation, state] of states) {
        const next = signalFor(previous.states.get(operation), state);
        if (next !== null) { count += 1; signal = strongerSignal(signal, next); }
      }
      if (signal !== null) events.push({ id, signal, count, title: item.title, muted: item.muted });
    }
    for (const id of seen) mutate(id, (item) => ({ ...item, unread: 0, signal: null }));
    for (const event of events) {
      mutate(event.id, (item) => ({ ...item, signal: strongerSignal(item.signal, event.signal),
        unread: item.muted ? item.unread : item.unread + event.count }));
      // A failure or a wait for the operator changes what to do next, so it interrupts; a finish waits its turn.
      const level = event.signal === 'finished' ? 'polite' : 'assertive';
      if (!event.muted) announceRef.current?.(level, signalAnnouncement(event.title, event.signal));
      void client.uiEvent({ level: 'info', event: 'conversation.tab.signal', surface: 'chat', conversation_id: event.id,
        fields: { signal: event.signal, operations: event.count, muted: event.muted } }).catch(() => undefined);
    }
  }, [activeId, client, controllers, mutate]);
}

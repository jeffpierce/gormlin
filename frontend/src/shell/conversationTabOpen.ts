import type { MutableRefObject } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationMutationReply } from '../bridge/conversationClient';
import type { ConversationController } from './conversationControllerState';
import type { GuardedTabHydrate, TabEffectGuard } from './conversationTabRecovery';
import { attachEvent } from './attachTimeline';
import { typedErrorOf } from './transcriptModel';
import { beginOpenTimings, takeOpenTimings } from './conversationOpenTimings';

type Ref<T> = MutableRefObject<T>;
/** What opening a dormant tab reads and moves, handed over by useConversationWindowTabs. */
export interface TabOpenDeps {
  readonly client: HostClient; readonly readyRef: Ref<HostReady | null>;
  readonly current: Ref<Record<string, ConversationController>>;
  readonly order: Ref<readonly string[]>; readonly selectionEpoch: Ref<number>;
  /** One open per conversation at a time: a second click on a tab that is still opening joins the first. */
  readonly inflight: Map<string, Promise<void>>;
  readonly capture: () => TabEffectGuard;
  readonly hydrate: (id: string) => Promise<void>;
  readonly hydrateGuarded?: GuardedTabHydrate;
  readonly openMutation: (mutation: ConversationMutationReply, title: string, activate: false, guard: TabEffectGuard) => Promise<void>;
  readonly activate: (id: string) => void;
  readonly setOpening: (id: string, on: boolean) => void;
  readonly setFailure: (id: string, message: string | null) => void;
  readonly forget: (id: string) => void;
  readonly announce: (text: string) => void;
}

const since = (start: number) => Math.round(performance.now() - start);
const fallbackTitle = (id: string) => `Conversation ${id.slice(0, 8)}`;

/**
 * A tab the person clicked that was only listed (dormant): resume it, open it, load its newest transcript, then
 * activate it. The strip shows a loading state on that tab until then. A failure keeps the person where they were
 * and hands the tab to the saved-tab retry (restoreFailures -> useSavedTabRetry); a conversation the host says is
 * gone leaves the window instead.
 */
export function openSavedTab(d: TabOpenDeps, id: string): Promise<void> {
  const running = d.inflight.get(id);
  if (running) return running;
  // Taken at click time: a tab chosen after this one must not lose the view to it when it finishes.
  const epoch = d.selectionEpoch.current, begun = performance.now();
  const before = d.current.current[id];
  const cold = before?.hydrated !== true;
  const guard = d.capture();
  d.setOpening(id, true); beginOpenTimings(id);
  const run = Promise.resolve().then(async () => {
    let msResume = 0;
    try {
      if (before?.attachment == null) {
        const mutation = await d.client.conversationResume({ conversation_id: id });
        guard.check(); msResume = since(begun);
        if (!d.order.current.includes(id)) return;
        await d.openMutation(mutation, before?.title || fallbackTitle(id), false, guard);
      } else if (d.hydrateGuarded) await d.hydrateGuarded(id, guard);
      else await d.hydrate(id);
      guard.check();
      const after = d.current.current[id];
      // The journal records a failed read on the controller instead of throwing, so an unhydrated tab is a failed open.
      if (after?.hydrated !== true) throw new Error(after?.stale ?? 'The conversation could not be loaded.');
      d.setFailure(id, null);
      const activated = d.selectionEpoch.current === epoch && d.order.current.includes(id);
      if (activated) d.activate(id);
      attachEvent(d.client, d.readyRef.current, 'chat.tab.opened', { cold, activated, ms: since(begun),
        ...takeOpenTimings(id, msResume) }, id);
    } catch (error) {
      if (!guard.isCurrent()) return;
      const typed = typedErrorOf(error);
      const message = typed?.message ?? (error instanceof Error ? error.message : 'The conversation could not be opened.');
      const missing = typed?.code === 'ERR-CONVERSATION-MISSING';
      void d.client.uiEvent({ level: 'warn', event: 'chat.tab.open_failed', surface: 'chat', conversation_id: id,
        cause: typed?.code ?? 'open_failed', fields: { cold, ms: since(begun), missing,
          effect: missing ? 'tab removed from this window' : 'tab stays listed; the saved-tab retry opens it on the next conversation-list change' } })
        .catch(() => undefined);
      if (missing) d.forget(id);
      else { d.setFailure(id, message); d.announce(`That conversation could not be opened: ${message}`); }
    } finally { d.setOpening(id, false); d.inflight.delete(id); }
  });
  d.inflight.set(id, run);
  return run;
}

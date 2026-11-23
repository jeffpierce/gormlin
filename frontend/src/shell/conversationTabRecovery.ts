import type { MutableRefObject } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { RecoveryContext } from '../bridge/reconnectController';
import { ReconnectFailure } from '../bridge/reconnectController';
import type { ConversationMutationReply } from '../bridge/conversationClient';
import type { ConversationController } from './conversationControllerState';
import { attachEvent, markReady } from './attachTimeline';

export type TabEffectGuard = Readonly<{ context?: RecoveryContext; selectionEpoch: number; isCurrent(): boolean; check(): void }>;
export type DesiredTabSnapshot = Readonly<{ ids: readonly string[]; activeId: string | null; selectionEpoch: number }>;
/** Must check guard after EVERY await and inside reducer writes; reject failed reads.
 * B09b owns cursor reset, hydration/frame scan/ack and visible-pane refresh. */
export type GuardedTabHydrate = (id: string, guard: TabEffectGuard) => Promise<void>;
type Ref<T> = MutableRefObject<T>;

export function createConversationTabRecovery(refs: {
  client: HostClient; readyRef: Ref<HostReady | null>; alive: Ref<boolean>;
  order: Ref<readonly string[]>; desiredActive: Ref<string | null>; selectionEpoch: Ref<number>;
  current: Ref<Record<string, ConversationController>>; stateAvailable: Ref<boolean>;
}) {
  let context: RecoveryContext | undefined;
  let generation = 0;
  let recovering = false;
  const snapshot = (): DesiredTabSnapshot => ({
    ids: [...refs.order.current], activeId: refs.desiredActive.current,
    selectionEpoch: refs.selectionEpoch.current,
  });
  const capture = (): TabEffectGuard => {
    const version = generation, attempt = context, ready = refs.readyRef.current;
    const endpoint = refs.client.lastReady()?.endpoint?.endpoint_id;
    const isCurrent = () => refs.alive.current && generation === version && ready === refs.readyRef.current
      && endpoint === refs.client.lastReady()?.endpoint?.endpoint_id
      && (!attempt || (!attempt.signal.aborted && attempt.isCurrent()));
    return { context: attempt, selectionEpoch: refs.selectionEpoch.current, isCurrent, check() {
      if (!isCurrent()) throw new ReconnectFailure('transient', 'Tab effect belongs to an expired connection.');
    } };
  };
  const save = async (guard: TabEffectGuard, desired: DesiredTabSnapshot) => {
    guard.check();
    const tabs = desired.ids.map(id => {
      const a = refs.current.current[id]?.attachment;
      return a ? { conversation_id: id, attachment_id: a.attachment_id, attachment_revision: a.attachment_revision }
        : { conversation_id: id };
    });
    await refs.client.conversationWindowStateSet({ tabs, active_conversation_id: desired.activeId });
    guard.check();
  };
  return {
    snapshot, capture, isRecovering: () => recovering,
    async recover(next: RecoveryContext,
      open: (mutation: ConversationMutationReply, title: string, activate: false, guard: TabEffectGuard) => Promise<void>,
      complete: (active: string | null) => void, activeRestored?: (id: string) => void): Promise<void> {
      if (next.signal.aborted || !next.isCurrent()) throw new ReconnectFailure('transient', 'Recovery attempt expired.');
      context = next; generation += 1;
      const guard = capture();
      recovering = true; refs.stateAvailable.current = false;
      const restored = new Set<string>();
      const ready = refs.readyRef.current, started = performance.now();
      markReady(ready);
      attachEvent(refs.client, ready, 'chat.restore.started', { path: 'managed' });
      let activeSeen = false, activeDone = false, restBegan = 0;
      try {
        for (;;) {
          guard.check();
          const desired = snapshot();
          // The saved active tab is resumed and hydrated first so it paints before the rest.
          const sequence = desired.activeId !== null && desired.ids.includes(desired.activeId)
            ? [desired.activeId, ...desired.ids.filter(id => id !== desired.activeId)] : desired.ids;
          for (const id of sequence) {
            if (restored.has(id) || !refs.order.current.includes(id)) continue;
            const isActive = id === desired.activeId && !activeDone;
            const begun = performance.now();
            if (!isActive && restBegan === 0) restBegan = begun;
            const mutation = await refs.client.conversationResume({ conversation_id: id });
            guard.check();
            if (!refs.order.current.includes(id)) continue;
            if (isActive && !activeSeen) { activeSeen = true;
              attachEvent(refs.client, ready, 'chat.restore.active_resumed', { ms: Math.round(performance.now() - started) }, id); }
            if (!mutation.attachment) throw new ReconnectFailure('unknown', 'Resume returned no attachment.');
            // Membership can change during hydration: its guard also fences that tab.
            const memberGuard: TabEffectGuard = { ...guard,
              isCurrent: () => guard.isCurrent() && refs.order.current.includes(id),
              check() { guard.check(); if (!refs.order.current.includes(id))
                throw new ReconnectFailure('transient', 'Tab was closed during recovery.'); } };
            try {
              await open(mutation, refs.current.current[id]?.title ?? 'Conversation', false, memberGuard);
            } catch (error) {
              guard.check();
              if (refs.order.current.includes(id)) throw error;
            }
            guard.check();
            if (refs.order.current.includes(id)) restored.add(id);
            if (isActive && restored.has(id)) {
              activeDone = true;
              attachEvent(refs.client, ready, 'chat.restore.active_hydrated', { ok: true,
                transcript_messages: refs.current.current[id]?.messages.length ?? 0, ms: Math.round(performance.now() - begun) }, id);
              activeRestored?.(id);
            }
          }
          const latest = snapshot();
          if (latest.ids.some(id => !restored.has(id))) continue;
          await save(guard, latest);
          const after = snapshot();
          if (after.selectionEpoch !== latest.selectionEpoch || after.ids.join('\0') !== latest.ids.join('\0')) continue;
          guard.check();
          refs.stateAvailable.current = true;
          complete(after.activeId);
          attachEvent(refs.client, ready, 'chat.restore.rest_done', { tabs: after.ids.length,
            ms: restBegan === 0 ? 0 : Math.round(performance.now() - restBegan) });
          console.info('conversation.tabs.recovered', { epoch: next.epoch, count: after.ids.length });
          return;
        }
      } catch (error) {
        console.warn('conversation.tabs.recovery.failed', { epoch: next.epoch,
          cause: error instanceof ReconnectFailure ? error.kind : 'request-failed' });
        throw error; // Original evidence travels to the coordinator, never logged as arbitrary text.
      } finally { if (context === next) recovering = false; }
    },
  };
}

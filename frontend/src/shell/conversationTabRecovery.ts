import type { MutableRefObject } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { RecoveryContext } from '../bridge/reconnectController';
import { ReconnectFailure } from '../bridge/reconnectController';
import type { ConversationMutationReply } from '../bridge/conversationClient';
import type { ConversationController } from './conversationControllerState';
import { attachEvent, markReady } from './attachTimeline';
import { beginOpenTimings, takeOpenTimings } from './conversationOpenTimings';
import { isFullReadyUpgrade } from './desktopHostReady';
import { decideResume, type ResumeDecision } from './viewerResume';

export type TabEffectGuard = Readonly<{ context?: RecoveryContext; selectionEpoch: number; isCurrent(): boolean; check(): void }>;
type DesiredTabSnapshot = Readonly<{ ids: readonly string[]; activeId: string | null; selectionEpoch: number }>;
/** Must check guard after EVERY await and inside reducer writes; reject failed reads.
 * B09b owns cursor reset, hydration/frame scan/ack and visible-pane refresh. */
export type GuardedTabHydrate = (id: string, guard: TabEffectGuard) => Promise<void>;
type Ref<T> = MutableRefObject<T>;
export type TabOpenState = Pick<ConversationMutationReply, 'conversation' | 'attachment' | 'presentation_updates' | 'presentation_revision' | 'muted'>;
/** Run once the chat has painted: saves the window's tab list and marks the tabs settled. */
export type FinishTabs = () => Promise<void>;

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
    const isCurrent = () => refs.alive.current && generation === version
      && (ready === refs.readyRef.current || (!attempt && isFullReadyUpgrade(ready, refs.readyRef.current)))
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
    capture, isRecovering: () => recovering && !(context?.signal.aborted ?? false),
    /** deferSave: restore the active tab only, and hand back the rest (save, settle) as FinishTabs to run after paint. */
    async recover(next: RecoveryContext,
      open: (mutation: TabOpenState, title: string, activate: false, guard: TabEffectGuard, resume?: ResumeDecision) => Promise<void>,
      complete: (active: string | null) => void, activeRestored?: (id: string) => void, deferSave = false): Promise<FinishTabs | undefined> {
      if (next.signal.aborted || !next.isCurrent()) throw new ReconnectFailure('transient', 'Recovery attempt expired.');
      context = next; generation += 1;
      const guard = capture();
      recovering = true; refs.stateAvailable.current = false;
      const restored = new Set<string>();
      const ready = refs.readyRef.current, started = performance.now();
      markReady(ready);
      attachEvent(refs.client, ready, 'chat.restore.started', { path: 'managed' });
      let listed = false, usedReadyAttachment = false;
      const end = () => { if (context === next) recovering = false; };
      const wanted = (ids: readonly string[], activeId: string | null) => activeId !== null && ids.includes(activeId) && !restored.has(activeId);
      const loop = async (finishing: boolean): Promise<'done' | 'deferred'> => {
        for (;;) {
          guard.check();
          const desired = snapshot();
          // Every reconnect restores the active tab fully (resume + hydrate) and only lists the rest by name: a tab that
          // was open before is dormant again (the window parks it) and opens when clicked. One hydrate per reconnect.
          if (!listed) { listed = true;
            attachEvent(refs.client, ready, 'chat.restore.tabs_listed', { tabs: desired.ids.length, opened: wanted(desired.ids, desired.activeId) ? 1 : 0,
              ms: Math.round(performance.now() - started), path: 'managed' }); }
          const id = wanted(desired.ids, desired.activeId) && refs.order.current.includes(desired.activeId!) ? desired.activeId! : null;
          if (id !== null) {
            const begun = performance.now();
            beginOpenTimings(id);
            const attachment = ready?.attachment;
            const fromReady = !usedReadyAttachment && ready?.standing?.conversation_id === id
              && attachment?.conversation_id === id && !!attachment.attachment_id && !attachment.closed
              && Number.isSafeInteger(attachment.attachment_revision) && attachment.attachment_revision > 0
              && !!ready.endpoint?.endpoint_id && ready.endpoint.endpoint_id === attachment.endpoint_id
              && ready.endpoint.endpoint_id === refs.client.lastReady()?.endpoint?.endpoint_id;
            if (fromReady) usedReadyAttachment = true;
            const mutation: TabOpenState = fromReady ? { conversation: ready.standing, attachment }
              : await refs.client.conversationResume({ conversation_id: id });
            guard.check();
            if (!refs.order.current.includes(id)) continue;
            const decision = decideResume(refs.current.current[id], mutation.conversation, mutation.attachment, next);
            const msResume = Math.round(performance.now() - begun);
            attachEvent(refs.client, ready, 'chat.restore.active_resumed', {
              ms: Math.round(performance.now() - started), source: fromReady ? 'host_ready' : 'resume',
            }, id);
            if (!mutation.attachment) throw new ReconnectFailure('unknown', 'Resume returned no attachment.');
            // Membership can change during hydration: its guard also fences that tab.
            const memberGuard: TabEffectGuard = { ...guard,
              isCurrent: () => guard.isCurrent() && refs.order.current.includes(id),
              check() { guard.check(); if (!refs.order.current.includes(id))
                throw new ReconnectFailure('transient', 'Tab was closed during recovery.'); } };
            try {
              await open(mutation, refs.current.current[id]?.title ?? 'Conversation', false, memberGuard, decision);
            } catch (error) {
              guard.check();
              if (refs.order.current.includes(id)) throw error;
            }
            guard.check();
            if (refs.order.current.includes(id)) restored.add(id);
            if (restored.has(id)) {
              attachEvent(refs.client, ready, 'chat.restore.active_hydrated', { ok: true,
                transcript_messages: refs.current.current[id]?.messages.length ?? 0, ms: Math.round(performance.now() - begun),
                ...takeOpenTimings(id, msResume) }, id);
              attachEvent(refs.client, ready, 'viewer.resume', { decision: decision.resume ? 'resumed' : 'full_attach', cause: decision.cause,
                cursor: decision.cursor, ms: Math.round(performance.now() - begun) }, id);
              activeRestored?.(id);
            }
          }
          const latest = snapshot();
          // A tab the person chose while this ran is the active one now: restore it too, then list the rest.
          if (wanted(latest.ids, latest.activeId)) continue;
          if (deferSave && !finishing) return 'deferred';
          await save(guard, latest);
          const after = snapshot();
          if (after.selectionEpoch !== latest.selectionEpoch || after.ids.join('\0') !== latest.ids.join('\0')) continue;
          guard.check();
          refs.stateAvailable.current = true;
          complete(after.activeId);
          attachEvent(refs.client, ready, 'chat.restore.rest_done', { tabs: after.ids.length, opened: restored.size,
            ms: Math.round(performance.now() - started), path: 'managed' });
          console.info('conversation.tabs.recovered', { epoch: next.epoch, count: after.ids.length });
          return 'done';
        }
      };
      const guarded = async (finishing: boolean) => {
        try { return await loop(finishing); } catch (error) {
          console.warn('conversation.tabs.recovery.failed', { epoch: next.epoch,
            cause: error instanceof ReconnectFailure ? error.kind : 'request-failed' });
          end();
          throw error; // Original evidence travels to the coordinator, never logged as arbitrary text.
        }
      };
      if (await guarded(false) === 'done') { end(); return undefined; }
      return async () => { await guarded(true); end(); };
    },
  };
}

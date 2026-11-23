import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { ConversationMutationReply } from '../bridge/conversationClient';
import type { WindowConversationStateCommand } from '../bridge/generated/conversationContinuity.gen';
import { newController, sameAttachment, type ConversationController } from './conversationControllerState';
import { applyPresentationUpdates } from './conversationPresentation';
import { waitForHostReady } from './waitForHostReady';
import { typedErrorOf } from './transcriptModel';
import { restoreTabs, type MembershipIntent } from './conversationTabRestore';
import { markReady } from './attachTimeline';
import { createConversationTabRecovery, type TabEffectGuard, type GuardedTabHydrate } from './conversationTabRecovery';
import type { RecoveryContext } from '../bridge/reconnectController';
type Items = Record<string, ConversationController>;
type Current = MutableRefObject<Items>;
type Writer = (update: (items: Items) => Items) => void;
export function useConversationWindowTabs(options: {
  /** Browser recovery retains its own tabs after the initial continuation. */
  readonly managedRecovery?: boolean;
  readonly hydrateGuarded?: GuardedTabHydrate;
  readonly client: HostClient;
  readonly readyRef: MutableRefObject<HostReady | null>;
  readonly setReady: Dispatch<SetStateAction<HostReady | null>>;
  readonly current: Current;
  readonly write: Writer;
  readonly mutate: (id: string, update: (item: ConversationController) => ConversationController) => void;
  readonly hydrate: (id: string) => Promise<void>;
  readonly refresh: () => Promise<ConversationCatalogEntry[]>;
  readonly announce: (text: string) => void;
}) {
  const { client, readyRef, setReady, current, write, mutate, hydrate, refresh, announce } = options;
  const [activeId, setActiveID] = useState<string | null>(null);
  const activeID = useRef<string | null>(null);
  const [tabOrder, setTabOrder] = useState<readonly string[]>([]);
  const order = useRef<readonly string[]>([]);
  const [restoreFailures, setRestoreFailures] = useState<Readonly<Record<string, string>>>({});
  const [stateError, setStateError] = useState('');
  // True once the saved tabs have been read and reopened: from then on tabOrder is the window's real membership.
  const [settled, setSettled] = useState(false);
  const selectionEpoch = useRef(0);
  const membershipIntents = useRef<MembershipIntent[]>([]);
  const desiredActive = useRef<string | null>(null);
  const stateAvailable = useRef(false);
  const writeTail = useRef(Promise.resolve());
  const restoring = useRef(false);
  const alive = useRef(true);
  const bootstrappedEndpoint = useRef('');
  const browserInitialized = useRef(false);
  const recovery = useMemo(() => createConversationTabRecovery({ client, readyRef, alive, order,
    desiredActive, selectionEpoch, current, stateAvailable }), [client, readyRef, current]);
  const setOrder = useCallback((ids: readonly string[]) => {
    order.current = [...ids]; setTabOrder([...ids]);
  }, []);
  const save = useCallback((ids: readonly string[], active: string | null) => {
    if (!stateAvailable.current || recovery.isRecovering()) return;
    const guard = recovery.capture();
    const tabs = ids.map((id) => {
      const attachment = current.current[id]?.attachment;
      return attachment === null || attachment === undefined ? { conversation_id: id } : {
        conversation_id: id, attachment_id: attachment.attachment_id,
        attachment_revision: attachment.attachment_revision,
      };
    });
    const run = writeTail.current.catch(() => undefined).then(async () => {
      guard.check();
      const command: WindowConversationStateCommand = { tabs, active_conversation_id: active };
      await client.conversationWindowStateSet(command); guard.check();
    });
    writeTail.current = run.catch((error) => { if (guard.isCurrent()) announce(error instanceof Error ? `Chat tabs could not be saved: ${error.message}` : 'Chat tabs could not be saved.'); });
  }, [announce, client, current, recovery]);
  const select = useCallback((id: string) => {
    if (current.current[id]?.attachment == null && !(options.managedRecovery && order.current.includes(id))) return;
    selectionEpoch.current += 1;
    activeID.current = id; desiredActive.current = id; setActiveID(id);
    mutate(id, (item) => ({ ...item, unread: 0, signal: null }));
    if (!order.current.includes(id)) {
      membershipIntents.current.push({ kind: 'open', id });
      setOrder([...order.current, id]);
    }
    save(order.current, id);
  }, [current, mutate, save, setOrder, options.managedRecovery]);
  const openMutation = useCallback(async (mutation: ConversationMutationReply, title: string,
    activate: boolean | (() => boolean) = true, suppliedGuard?: TabEffectGuard) => {
    if (options.managedRecovery && (!suppliedGuard || !options.hydrateGuarded)) throw new Error('Managed tabs require a pre-request guard and guarded hydration.');
    const guard = suppliedGuard ?? recovery.capture(); guard.check();
    const currentReady = readyRef.current;
    if (mutation.attachment == null || currentReady === null) {
      if (options.managedRecovery) throw new Error('Tab attachment or current HostReady is missing.');
      return;
    }
    const id = mutation.conversation.conversation_id;
    write((items) => {
      if (!guard.isCurrent()) return items;
      const updated = applyPresentationUpdates(items, mutation.presentation_updates);
      const existing = updated[id];
      const revision = mutation.presentation_revision ?? (mutation.muted !== undefined ? 0 : undefined);
      const fresh = revision !== undefined && revision > (existing?.presentationRevision ?? -1);
      const target = fresh ? { muted: mutation.muted ?? existing?.muted ?? false, presentationRevision: revision ?? 0 } : {};
      if (existing !== undefined && sameAttachment(existing.attachment, mutation.attachment)) return {
        ...updated, [id]: { ...existing, ...target },
      };
      return { ...updated, [id]: existing === undefined
        ? { ...newController(mutation.conversation, mutation.attachment, title), muted: mutation.muted === true,
          presentationRevision: revision ?? 0 }
        : { ...existing, attachment: mutation.attachment, hydrated: false, ...target } };
    });
    if (typeof activate === 'function' ? activate() : activate) {
      if (!order.current.includes(id)) {
        membershipIntents.current.push({ kind: 'open', id });
        setOrder([...order.current, id]);
      }
      if (guard.selectionEpoch === selectionEpoch.current) select(id);
      else save(order.current, desiredActive.current);
    }
    if (options.hydrateGuarded) await options.hydrateGuarded(id, guard); else await hydrate(id);
    guard.check();
  }, [hydrate, readyRef, select, setOrder, save, write, recovery, options.managedRecovery, options.hydrateGuarded]);
  const recoverTabs = useCallback(async (context: RecoveryContext) => {
    if (!options.managedRecovery || !options.hydrateGuarded) throw new Error('Managed recovery requires guarded hydration.');
    if (!browserInitialized.current) {
      const initial = readyRef.current?.standing.conversation_id;
      if (initial && order.current.length === 0) {
        setOrder([initial]); desiredActive.current = initial;
      }
      browserInitialized.current = true;
    }
    setSettled(false);
    await recovery.recover(context, openMutation, (active) => {
      activeID.current = active; setActiveID(active); setSettled(true); setStateError(''); setRestoreFailures({});
    }, (id) => {
      // The saved active tab is back and hydrated: show it now, the other tabs follow.
      if (desiredActive.current === id) { activeID.current = id; setActiveID(id); }
    });
  }, [options.managedRecovery, options.hydrateGuarded, recovery, openMutation, readyRef, setOrder]);
  const restore = useCallback(async () => {
    if (options.managedRecovery) throw new Error('Use recoverTabs(context) in managed mode.');
    await restoreTabs({ client, readyRef, current, write, hydrate, refresh, capture: recovery.capture, openMutation, save, setOrder,
      setSettled, setStateError, setRestoreFailures, setActiveID, activeID, order, selectionEpoch, membershipIntents,
      desiredActive, stateAvailable, restoring });
  }, [client, current, hydrate, openMutation, readyRef, recovery, refresh, save, setOrder, write, options.managedRecovery]);
  useEffect(() => {
    let disposed = false;
    alive.current = true;
    if (options.managedRecovery) return () => { alive.current = false; };
    const waiting = new AbortController();
    void waitForHostReady(client, waiting.signal).then(async (value) => {
      if (disposed) return;
      const endpointKey = value.endpoint?.endpoint_id ?? '';
      if (bootstrappedEndpoint.current === endpointKey) return;
      bootstrappedEndpoint.current = endpointKey;
      readyRef.current = value; setReady(value); markReady(value);
      await restore();
    }).catch((error) => {
      if (!disposed && !waiting.signal.aborted) console.warn('conversation.boot.failed', typedErrorOf(error)?.code ?? 'unavailable', 'effect: conversations not restored');
    });
    return () => { disposed = true; alive.current = false; waiting.abort(); };
  }, [client, readyRef, restore, setReady, options.managedRecovery]);
  const retrySavedTab = useCallback(async (id: string) => {
    const guard = recovery.capture();
    try {
      const mutation = await client.conversationResume({ conversation_id: id });
      guard.check();
      const title = current.current[id]?.title || `Conversation ${id.slice(0, 8)}`;
      // Retried by itself in the background: the reopened tab joins the strip without taking the person's view.
      await openMutation(mutation, title, false, guard); guard.check();
      setRestoreFailures((rows) => { const next = { ...rows }; delete next[id]; return next; });
    } catch (error) {
      if (!guard.isCurrent()) return;
      setRestoreFailures((rows) => ({ ...rows, [id]: typedErrorOf(error)?.message ?? 'Conversation could not be reopened.' }));
    }
  }, [client, current, openMutation, recovery]);
  /** Drops a tab whose attachment the host already closed: archive and delete close it themselves. */
  const forgetTab = useCallback((id: string) => {
    if (current.current[id]?.attachment) mutate(id, (item) => ({ ...item, attachment: null, hydrated: false }));
    const nextOrder = order.current.filter((item) => item !== id);
    membershipIntents.current.push({ kind: 'close', id });
    setOrder(nextOrder);
    setRestoreFailures((rows) => { const next = { ...rows }; delete next[id]; return next; });
    let nextActive = desiredActive.current;
    if (nextActive === id) {
      nextActive = nextOrder.find((item) => current.current[item]?.attachment != null) ?? null;
      desiredActive.current = nextActive; activeID.current = nextActive; setActiveID(nextActive);
    }
    selectionEpoch.current += 1;
    save(nextOrder, nextActive);
  }, [current, mutate, save, setOrder]);
  const closeTab = useCallback(async (id: string) => {
    const guard = recovery.capture();
    if (options.managedRecovery && (recovery.isRecovering() || !guard.isCurrent())) { forgetTab(id); return; }
    const attachment = current.current[id]?.attachment;
    if (attachment) await client.conversationDetach({ attachment_id: attachment.attachment_id });
    guard.check(); forgetTab(id);
  }, [client, current, forgetTab, recovery, options.managedRecovery]);
  return { recoverTabs, desiredTabs: recovery.snapshot, captureTabGuard: recovery.capture, activeId, activeID, tabOrder, settled, select, openMutation, closeTab, forgetTab, retrySavedTab,
    unavailableTabs: tabOrder.filter((id) => restoreFailures[id]).map((id) => ({
      id, title: current.current[id]?.title ?? `Conversation ${id.slice(0, 8)}`, reason: restoreFailures[id],
    })), stateError, retryRestore: restore };
}

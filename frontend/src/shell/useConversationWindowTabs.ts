import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { WindowConversationStateCommand } from '../bridge/generated/conversationContinuity.gen';
import { newController, sameAttachment, type ConversationController } from './conversationControllerState';
import { applyPresentationUpdates } from './conversationPresentation';
import { waitForHostReady } from './waitForHostReady';
import { isFullReadyUpgrade } from './desktopHostReady';
import { typedErrorOf } from './transcriptModel';
import { restoreTabs, type MembershipIntent } from './conversationTabRestore';
import { openSavedTab } from './conversationTabOpen';
import { attachEvent, markReady } from './attachTimeline';
import { createConversationTabRecovery, type FinishTabs, type TabEffectGuard, type GuardedTabHydrate, type TabOpenState } from './conversationTabRecovery';
import { swapAttachment, type RecoveryAttach, type ResumeDecision } from './viewerResume';
import type { RecoveryContext } from '../bridge/reconnectController';
type Items = Record<string, ConversationController>;
type Current = MutableRefObject<Items>;
type Writer = (update: (items: Items) => Items) => void;
export function useConversationWindowTabs(options: {
  /** Browser recovery retains its own tabs after the initial continuation. */
  readonly managedRecovery?: boolean;
  readonly hydrateGuarded?: GuardedTabHydrate;
  /** A managed reconnect's attach: full (hydrate) or resumed (frames after the cursor); the rest of the reads wait for first paint. */
  readonly recoveryAttach?: RecoveryAttach;
  /** Takes a tab back to dormant (journal.park): used on a managed reconnect for every tab but the active one. */
  readonly park?: (id: string) => void;
  readonly client: HostClient;
  readonly readyRef: MutableRefObject<HostReady | null>;
  readonly setReady: Dispatch<SetStateAction<HostReady | null>>;
  readonly current: Current;
  /** The chat on the screen, as it is right now. */
  readonly activeID: MutableRefObject<string | null>;
  /** Hands a chat the text typed while none was open. */
  readonly giveTyped: (id: string) => void;
  readonly write: Writer;
  readonly mutate: (id: string, update: (item: ConversationController) => ConversationController) => void;
  readonly hydrate: (id: string) => Promise<void>;
  readonly refresh: () => Promise<ConversationCatalogEntry[]>;
  readonly announce: (text: string) => void;
}) {
  const { client, readyRef, setReady, current, activeID, giveTyped, write, mutate, hydrate, refresh, announce } = options;
  const [activeId, setActiveID] = useState<string | null>(null);
  const show = useCallback((id: string | null) => {
    if (id !== null) giveTyped(id);
    activeID.current = id; setActiveID(id);
  }, [activeID, giveTyped]);
  const [tabOrder, setTabOrder] = useState<readonly string[]>([]);
  const order = useRef<readonly string[]>([]);
  const [restoreFailures, setRestoreFailures] = useState<Readonly<Record<string, string>>>({});
  // Tabs being opened after a click: listed-only (dormant) until then. One open per tab at a time.
  const [openingIds, setOpeningIds] = useState<ReadonlySet<string>>(() => new Set());
  const openInflight = useRef(new Map<string, Promise<void>>());
  const openRef = useRef<(id: string) => Promise<void>>(async () => undefined);
  const forgetRef = useRef<(id: string) => void>(() => undefined);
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
  const finishRef = useRef<FinishTabs | undefined>(undefined);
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
  /** Makes an already-open tab the active one. Opening a listed-only tab is select(); this is what it ends in. */
  const activateTab = useCallback((id: string) => {
    selectionEpoch.current += 1;
    desiredActive.current = id; show(id);
    mutate(id, (item) => ({ ...item, unread: 0, signal: null }));
    if (!order.current.includes(id)) {
      membershipIntents.current.push({ kind: 'open', id });
      setOrder([...order.current, id]);
    }
    save(order.current, id);
  }, [mutate, save, setOrder, show]);
  const select = useCallback((id: string) => {
    const item = current.current[id];
    if (item?.attachment == null && !order.current.includes(id)) return;
    // An open tab activates at once. A listed-only tab is opened first (resume -> open -> hydrate, loading state on
    // the tab) and activates when loaded; while a managed recovery runs, the recovery loop opens the wanted tab.
    if ((item?.attachment != null && item.hydrated) || (options.managedRecovery && recovery.isRecovering())) {
      activateTab(id); attachEvent(client, readyRef.current, 'chat.tab.opened', { cold: false, activated: true, ms: 0 }, id); return;
    }
    void openRef.current(id);
  }, [activateTab, client, current, readyRef, recovery, options.managedRecovery]);
  const openMutation = useCallback(async (mutation: TabOpenState, title: string,
    activate: boolean | (() => boolean) = true, suppliedGuard?: TabEffectGuard, recoveryResume?: ResumeDecision) => {
    if (options.managedRecovery && (!suppliedGuard || !options.hydrateGuarded)) throw new Error('Managed tabs require a pre-request guard and guarded hydration.');
    const guard = suppliedGuard ?? recovery.capture(); guard.check();
    const currentReady = readyRef.current;
    if (mutation.attachment == null || currentReady === null) {
      if (options.managedRecovery) throw new Error('Tab attachment or current HostReady is missing.');
      return;
    }
    const id = mutation.conversation.conversation_id;
    const resume = options.recoveryAttach === undefined ? undefined : recoveryResume;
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
        : { ...(resume?.resume ? swapAttachment(existing, mutation.attachment!) : { ...existing, attachment: mutation.attachment, hydrated: false }), ...target } };
    });
    if (typeof activate === 'function' ? activate() : activate) {
      if (!order.current.includes(id)) {
        membershipIntents.current.push({ kind: 'open', id });
        setOrder([...order.current, id]);
      }
      if (guard.selectionEpoch === selectionEpoch.current) activateTab(id);
      else save(order.current, desiredActive.current);
    }
    if (resume !== undefined) await options.recoveryAttach!(id, guard, resume.resume);
    else if (options.hydrateGuarded) await options.hydrateGuarded(id, guard); else await hydrate(id);
    guard.check();
  }, [hydrate, readyRef, activateTab, setOrder, save, write, recovery, options.managedRecovery, options.hydrateGuarded, options.recoveryAttach]);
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
    // Every reconnect restores the active tab fully and only lists the rest; a tab opened earlier goes back to dormant.
    for (const id of order.current) if (id !== desiredActive.current) options.park?.(id);
    finishRef.current = undefined;
    finishRef.current = await recovery.recover(context, openMutation, (active) => {
      show(active); setSettled(true); setStateError(''); setRestoreFailures({});
    }, (id) => {
      // The saved active tab is back and hydrated: show it now, the other tabs follow.
      if (desiredActive.current === id) show(id);
    }, true);
  }, [options.managedRecovery, options.hydrateGuarded, options.park, recovery, openMutation, readyRef, setOrder, show]);
  /** After the chat has painted: saves the window's tab list and settles the strip. Nothing to do when recoverTabs already finished. */
  const finishTabs = useCallback(async () => {
    const finish = finishRef.current; finishRef.current = undefined;
    await finish?.();
  }, []);
  const restore = useCallback(async () => {
    if (options.managedRecovery) throw new Error('Use recoverTabs(context) in managed mode.');
    await restoreTabs({ client, readyRef, current, write, hydrate, refresh, capture: recovery.capture, openMutation, save, setOrder,
      setSettled, setStateError, setRestoreFailures, show, order, selectionEpoch, membershipIntents,
      desiredActive, stateAvailable, restoring });
  }, [client, current, hydrate, openMutation, readyRef, recovery, refresh, save, setOrder, show, write, options.managedRecovery]);
  useEffect(() => {
    let disposed = false;
    alive.current = true;
    if (options.managedRecovery) return () => { alive.current = false; };
    const waiting = new AbortController();
    const install = (value: HostReady) => { readyRef.current = value; setReady(value); markReady(value); };
    const update = () => {
      const latest = client.lastReady();
      if (!isFullReadyUpgrade(readyRef.current, latest)) return;
      install(latest);
      attachEvent(client, latest, 'chat.startup.full_ready_observed', {
        host_incarnation: latest.host_incarnation ?? null, endpoint_id: latest.endpoint?.endpoint_id ?? null,
      });
    };
    const stopReady = client.subscribeHostReady(update);
    void waitForHostReady(client, waiting.signal).then(async (value) => {
      if (disposed) return;
      const endpointKey = value.endpoint?.endpoint_id ?? '';
      if (bootstrappedEndpoint.current === endpointKey) { update(); return; }
      bootstrappedEndpoint.current = endpointKey;
      // Both events can arrive before the first ready promise resumes.
      const latest = client.lastReady();
      install(isFullReadyUpgrade(value, latest) ? latest : value);
      await restore();
    }).catch((error) => {
      if (!disposed && !waiting.signal.aborted) console.warn('conversation.boot.failed', typedErrorOf(error)?.code ?? 'unavailable', 'effect: conversations not restored');
    });
    return () => { disposed = true; alive.current = false; stopReady(); waiting.abort(); };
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
  const openTab = useCallback((id: string) => openSavedTab({ client, readyRef, current, order, selectionEpoch, inflight: openInflight.current,
    capture: recovery.capture, hydrate, hydrateGuarded: options.hydrateGuarded, openMutation, activate: activateTab,
    setOpening: (tabId, on) => setOpeningIds((ids) => ids.has(tabId) === on ? ids : new Set(on ? [...ids, tabId] : [...ids].filter((item) => item !== tabId))),
    setFailure: (tabId, message) => setRestoreFailures((rows) => {
      if (message === null) { if (rows[tabId] === undefined) return rows; const next = { ...rows }; delete next[tabId]; return next; }
      return { ...rows, [tabId]: message };
    }),
    forget: (tabId) => forgetRef.current(tabId), announce }, id),
  [activateTab, announce, client, current, hydrate, openMutation, options.hydrateGuarded, readyRef, recovery]);
  openRef.current = openTab;
  /** Drops a tab whose attachment the host already closed: archive and delete close it themselves. */
  const forgetTab = useCallback((id: string) => {
    if (current.current[id]?.attachment) mutate(id, (item) => ({ ...item, attachment: null, hydrated: false }));
    const closedAt = order.current.indexOf(id);
    const nextOrder = order.current.filter((item) => item !== id);
    membershipIntents.current.push({ kind: 'close', id });
    setOrder(nextOrder);
    setRestoreFailures((rows) => { const next = { ...rows }; delete next[id]; return next; });
    const wasActive = desiredActive.current === id;
    let nextActive = desiredActive.current;
    if (wasActive) {
      nextActive = nextOrder.find((item) => current.current[item]?.attachment != null && current.current[item]?.hydrated) ?? null;
      desiredActive.current = nextActive; show(nextActive);
    }
    selectionEpoch.current += 1;
    save(nextOrder, nextActive);
    // Closing the open tab with only listed tabs left lands on its neighbour, opened the same way a click opens it.
    if (wasActive && nextActive === null && nextOrder.length > 0) void openRef.current(nextOrder[Math.min(Math.max(closedAt, 0), nextOrder.length - 1)]);
  }, [current, mutate, save, setOrder, show]);
  forgetRef.current = forgetTab;
  const closeTab = useCallback(async (id: string) => {
    const guard = recovery.capture();
    if (options.managedRecovery && (recovery.isRecovering() || !guard.isCurrent())) { forgetTab(id); return; }
    const attachment = current.current[id]?.attachment;
    if (attachment) await client.conversationDetach({ attachment_id: attachment.attachment_id });
    guard.check(); forgetTab(id);
  }, [client, current, forgetTab, recovery, options.managedRecovery]);
  return { recoverTabs, finishTabs, captureTabGuard: recovery.capture, activeId, tabOrder, openingIds, settled, select, openMutation, closeTab, forgetTab, retrySavedTab,
    unavailableTabs: tabOrder.filter((id) => restoreFailures[id]).map((id) => ({
      id, title: current.current[id]?.title ?? `Conversation ${id.slice(0, 8)}`, reason: restoreFailures[id],
    })), stateError, retryRestore: restore };
}

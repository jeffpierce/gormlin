import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationCatalogEntry, ConversationMutationReply } from '../bridge/conversationWire';
import type { WindowConversationState, WindowConversationStateCommand } from '../bridge/conversationContinuityRequests';
import { bootCoordinate, newController, sameAttachment, type ConversationController } from './conversationControllerState';
import { applyPresentationUpdates } from './conversationPresentation';
import { waitForHostReady } from './waitForHostReady';
import { typedErrorOf } from './transcriptModel';

type Items = Record<string, ConversationController>;
type Current = MutableRefObject<Items>;
type Writer = (update: (items: Items) => Items) => void;
type MembershipIntent = { readonly kind: 'open' | 'close'; readonly id: string };
function commandID(): string {
  if (!globalThis.crypto?.randomUUID) throw new Error('This host cannot identify a saved chat-tab update.');
  return globalThis.crypto.randomUUID();
}

export function useConversationWindowTabs(options: {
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
  const selectionEpoch = useRef(0);
  const membershipIntents = useRef<MembershipIntent[]>([]);
  const desiredActive = useRef<string | null>(null);
  const stateRevision = useRef(0);
  const stateAvailable = useRef(false);
  const writeTail = useRef(Promise.resolve());
  const restoring = useRef(false);
  const alive = useRef(true);
  const bootstrappedEndpoint = useRef('');

  const setOrder = useCallback((ids: readonly string[]) => {
    order.current = [...ids]; setTabOrder([...ids]);
  }, []);
  const save = useCallback((ids: readonly string[], active: string | null) => {
    if (!stateAvailable.current) return;
    const tabs = ids.map((id) => {
      const attachment = current.current[id]?.attachment;
      return attachment === null || attachment === undefined ? { conversation_id: id } : {
        conversation_id: id, attachment_id: attachment.attachment_id,
        attachment_revision: attachment.attachment_revision,
      };
    });
    let id: string;
    try { id = commandID(); } catch (error) { announce(error instanceof Error ? error.message : 'Chat tabs could not be saved.'); return; }
    const run = writeTail.current.catch(() => undefined).then(async () => {
      const command: WindowConversationStateCommand = { command_id: id, expected_revision: stateRevision.current,
        tabs, active_conversation_id: active };
      const saved = await client.conversationWindowStateSet(command);
      stateRevision.current = saved.revision;
    });
    writeTail.current = run.catch((error) => announce(error instanceof Error ? `Chat tabs could not be saved: ${error.message}` : 'Chat tabs could not be saved.'));
  }, [announce, client, current]);

  const select = useCallback((id: string) => {
    if (current.current[id]?.attachment == null) return;
    selectionEpoch.current += 1;
    activeID.current = id; desiredActive.current = id; setActiveID(id);
    mutate(id, (item) => ({ ...item, unread: 0, signal: null }));
    if (!order.current.includes(id)) {
      membershipIntents.current.push({ kind: 'open', id });
      setOrder([...order.current, id]);
    }
    save(order.current, id);
  }, [current, mutate, save, setOrder]);

  const openMutation = useCallback(async (mutation: ConversationMutationReply, title: string,
    activate: boolean | (() => boolean) = true) => {
    const currentReady = readyRef.current;
    if (mutation.attachment == null || currentReady === null) return;
    const id = mutation.conversation.conversation_id;
    write((items) => {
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
      select(id);
    }
    await hydrate(id);
  }, [hydrate, readyRef, select, setOrder, write]);

  const installState = useCallback(async (saved: WindowConversationState, rows: readonly ConversationCatalogEntry[],
    epoch: number, intentCursor: number) => {
    stateRevision.current = saved.revision; stateAvailable.current = true; setStateError('');
    if (epoch === selectionEpoch.current) desiredActive.current = saved.active_conversation_id;
    const ids = saved.tabs.map((tab) => tab.conversation_id);
    const pendingIntents = membershipIntents.current.slice(intentCursor);
    for (const intent of pendingIntents) {
      if (intent.kind === 'close') {
        const index = ids.indexOf(intent.id);
        if (index >= 0) ids.splice(index, 1);
      } else if (!ids.includes(intent.id)) ids.push(intent.id);
    }
    membershipIntents.current.splice(0, membershipIntents.current.length);
    setOrder(ids);
    if (pendingIntents.length > 0) save(ids, desiredActive.current);
    const byID = new Map(rows.map((row) => [row.conversation_id, row]));
    write((items) => {
      const next = { ...items };
      for (const id of ids) {
        if (next[id] !== undefined) continue;
        const row = byID.get(id);
        if (row) next[id] = newController(row, null, row.title || `Conversation ${id.slice(0, 8)}`);
      }
      return next;
    });
    setRestoreFailures({});
    const missing: string[] = [];
    for (const id of ids) {
      if (!alive.current || !readyRef.current) return;
      if (!order.current.includes(id) || current.current[id]?.attachment != null) continue;
      try {
        const mutation = await client.conversationResume({ conversation_id: id });
        const title = byID.get(id)?.title || `Conversation ${id.slice(0, 8)}`;
        await openMutation(mutation, title, false);
        setRestoreFailures((currentFailures) => { const next = { ...currentFailures }; delete next[id]; return next; });
      } catch (error) {
        // A saved tab whose conversation is gone names nothing: drop it from
        // the saved window instead of reopening it with an error every boot.
        if (typedErrorOf(error)?.code === 'ERR-CONVERSATION-MISSING') { missing.push(id); continue; }
        setRestoreFailures((currentFailures) => ({ ...currentFailures,
          [id]: typedErrorOf(error)?.message ?? (error instanceof Error ? error.message : 'Conversation could not be reopened.') }));
      }
    }
    if (missing.length > 0) {
      const kept = order.current.filter((id) => !missing.includes(id));
      missing.forEach((id) => membershipIntents.current.push({ kind: 'close', id }));
      write((items) => { const next = { ...items }; missing.forEach((id) => { delete next[id]; }); return next; });
      setOrder(kept);
      if (desiredActive.current !== null && missing.includes(desiredActive.current)) desiredActive.current = null;
      save(kept, desiredActive.current);
    }
    const active = desiredActive.current;
    if (epoch === selectionEpoch.current && active && current.current[active]?.attachment) {
      activeID.current = active; setActiveID(active);
    } else if (epoch === selectionEpoch.current) {
      activeID.current = null; setActiveID(null);
    }
  }, [client, current, openMutation, readyRef, save, setOrder, write]);

  const restore = useCallback(async () => {
    const value = readyRef.current;
    if (!value || restoring.current) return;
    restoring.current = true;
    const epoch = selectionEpoch.current;
    const intentCursor = 0;
    const boot = bootCoordinate(value);
    write((items) => items[boot.conversation_id] === undefined ? { ...items,
      [boot.conversation_id]: newController(boot, value.attachment ?? null, 'Main') } : items);
    activeID.current = null; setActiveID(null);
    try {
      const saved = await client.conversationWindowStateRead();
      const rows = await refresh();
      if (!alive.current) return;
      if (saved.initialized) await installState(saved, rows, epoch, intentCursor);
      else {
        stateRevision.current = saved.revision; stateAvailable.current = true;
        const ids = [boot.conversation_id];
        for (const intent of membershipIntents.current) {
          if (intent.kind === 'close') {
            const index = ids.indexOf(intent.id);
            if (index >= 0) ids.splice(index, 1);
          } else if (!ids.includes(intent.id)) ids.push(intent.id);
        }
        membershipIntents.current.splice(0, membershipIntents.current.length);
        setOrder(ids);
        if (epoch === selectionEpoch.current) desiredActive.current = boot.conversation_id;
        const active = desiredActive.current;
        if (active && current.current[active]?.attachment) {
          activeID.current = active; setActiveID(active);
        }
        if (value.attachment && ids.includes(boot.conversation_id)) {
          save(ids, active);
        }
        if (value.attachment) {
          // Main still needs its transcript even when an explicit early close removed it from tab membership.
          await hydrate(boot.conversation_id);
        }
      }
    } catch (error) {
      if (!alive.current) return;
      stateAvailable.current = false;
      setStateError(error instanceof Error ? error.message : 'Saved chat tabs could not be read; the saved state was kept.');
      void refresh().catch(() => undefined);
    } finally { restoring.current = false; }
  }, [client, hydrate, installState, readyRef, refresh, save, setOrder, write]);

  useEffect(() => {
    let disposed = false;
    alive.current = true;
    const waiting = new AbortController();
    void waitForHostReady(client, waiting.signal).then(async (value) => {
      if (disposed) return;
      const endpointKey = value.endpoint?.endpoint_id ?? '';
      if (bootstrappedEndpoint.current === endpointKey) return;
      bootstrappedEndpoint.current = endpointKey;
      readyRef.current = value; setReady(value);
      await restore();
    }).catch((error) => {
      if (!disposed && !waiting.signal.aborted) console.warn('conversation.boot.failed', typedErrorOf(error)?.code ?? 'unavailable');
    });
    return () => { disposed = true; alive.current = false; waiting.abort(); };
  }, [client, readyRef, restore, setReady]);

  const retrySavedTab = useCallback(async (id: string) => {
    try {
      const mutation = await client.conversationResume({ conversation_id: id });
      const title = current.current[id]?.title || `Conversation ${id.slice(0, 8)}`;
      await openMutation(mutation, title);
      setRestoreFailures((rows) => { const next = { ...rows }; delete next[id]; return next; });
    } catch (error) {
      setRestoreFailures((rows) => ({ ...rows, [id]: typedErrorOf(error)?.message ?? 'Conversation could not be reopened.' }));
    }
  }, [client, current, openMutation]);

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
    const attachment = current.current[id]?.attachment;
    if (attachment) await client.conversationDetach({ attachment_id: attachment.attachment_id });
    forgetTab(id);
  }, [client, current, forgetTab]);

  return { activeId, activeID, tabOrder, select, openMutation, closeTab, forgetTab, retrySavedTab,
    unavailableTabs: tabOrder.filter((id) => restoreFailures[id]).map((id) => ({
      id, title: current.current[id]?.title ?? `Conversation ${id.slice(0, 8)}`, reason: restoreFailures[id],
    })), stateError, retryRestore: restore };
}

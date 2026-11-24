import { useCallback, useEffect, useRef, useState, type MutableRefObject } from 'react';
import { subscribeStateTopic } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import type { InboxItem } from '../bridge/conversationInboxClient';
import type { ContentBlock } from '../bridge/generated/conversationInbox.gen';
import { scopeOf, type ConversationController } from './conversationControllerState';
import { hasComposerBusy } from './composerBusy';
import type { ConversationJournal } from './useConversationJournal';
import type { ComposerImage } from './composerTypes';
import { typedErrorOf } from './transcriptModel';
import type { SendAgainIntent } from './messageActions';
import { BUSY_SEND_HOLD_MS, sendHoldFor } from './sendHoldTiming';
import { reportControlMiss } from './controlMiss';
import { removeInboxItem } from './inboxRemove';

export interface PendingInboxChip {
  readonly item: InboxItem; readonly held: boolean; readonly submitting?: boolean; readonly error?: string;
}
type Held = { chip: PendingInboxChip; images: readonly ComposerImage[]; phase: 'held' | 'submitting' | 'unconfirmed' | 'relocated'; inFlight?: boolean; removed?: boolean; mode: 'accumulate' | 'interrupt'; timer?: ReturnType<typeof setTimeout>; noAckTimer?: ReturnType<typeof setTimeout>; unconfirmedTimer?: ReturnType<typeof setTimeout> };
type Announce = (level: 'polite' | 'assertive', message: string, clearIfCurrent?: string) => void;
const WAITING_FOR_DELIVERY = 'Message saved, waiting for delivery.';
const NOT_CONFIRMED = 'Not confirmed by Gormlin yet';

function clearAcknowledgementTimers(local: Held): void {
  if (local.noAckTimer !== undefined) clearTimeout(local.noAckTimer);
  if (local.unconfirmedTimer !== undefined) clearTimeout(local.unconfirmedTimer);
  local.noAckTimer = undefined;
  local.unconfirmedTimer = undefined;
}

function observeSendAgainItem(intents: Map<string, SendAgainIntent>, item: InboxItem): void {
  const intent = intents.get(item.item_id);
  if (!intent) return;
  if (item.operation_id) {
    intents.delete(item.item_id);
    intent.onOperationId(item.operation_id);
  } else if (item.state === 'failed' || item.state === 'removed') {
    intents.delete(item.item_id);
    intent.onFailure();
  }
}

function failSendAgain(intents: Map<string, SendAgainIntent>, itemID: string): void {
  const intent = intents.get(itemID);
  if (!intent) return;
  intents.delete(itemID);
  intent.onFailure();
}

export function useConversationInbox(client: HostClient, journal: ConversationJournal,
  activeID: MutableRefObject<string | null>, announce?: Announce, holdMS = BUSY_SEND_HOLD_MS, transitioning?: MutableRefObject<Set<string>>) {
  const { current, mutate, poll } = journal;
  const held = useRef(new Map<string, Held>());
  const sendAgainIntents = useRef(new Map<string, SendAgainIntent>());
  const awaiting = useRef(new Set<string>());
  const stopRef = useRef<((intent?: 'stop' | 'interrupt', target?: string) => Promise<void>) | undefined>(undefined);
  const [, rerender] = useState(0);
  const changed = () => rerender((revision) => revision + 1);
  const refreshing = useRef(new Set<string>());
  const again = useRef(new Set<string>());
  const firstRead = useRef(new Set<string>());
  const refresh = useCallback(async (id: string) => {
    const controller = current.current[id]; const scope = controller && scopeOf(controller);
    if (!scope || !controller.hydrated) return;
    // A push that lands while a read is in flight is not dropped: one more read runs when this one settles.
    if (refreshing.current.has(id)) { again.current.add(id); return; }
    refreshing.current.add(id);
    try {
      const items = await client.conversationInboxList(scope);
      for (const item of items) observeSendAgainItem(sendAgainIntents.current, item);
      for (const item of items) if (item.state === 'delivered' && item.operation_id
        && ['pending', 'preparing'].includes((current.current[id]?.inbox ?? []).find((row) => row.item_id === item.item_id)?.state ?? '')) awaiting.current.add(item.operation_id);
      const previous = new Map((current.current[id]?.inbox ?? []).map((item) => [item.item_id, item.state]));
      const settled = items.some((item) => ['delivered', 'failed'].includes(item.state)
        && ['pending', 'preparing'].includes(previous.get(item.item_id) ?? ''));
      const stillWaiting = Object.entries(current.current).some(([conversationID, entry]) =>
        (conversationID === id ? items : entry.inbox).some((item) => ['pending', 'preparing'].includes(item.state)));
      mutate(id, (latest) => ({ ...latest, inbox: items }));
      if (settled && !stillWaiting) announce?.('polite', '', WAITING_FOR_DELIVERY);
      for (const item of items) {
        const local = held.current.get(item.item_id);
        if (local && local.timer === undefined && item.conversation_id === id && local.chip.item.conversation_id === id) { held.current.delete(item.item_id); changed(); }
      }
    } catch (error) {
      const cause = typedErrorOf(error)?.code ?? 'unavailable';
      void client.uiEvent({ level: cause === 'reply-timeout' ? 'info' : 'warn', event: 'conversation.inbox.read_failed', surface: 'chat', conversation_id: id,
        cause }).catch(() => undefined);
    } finally { refreshing.current.delete(id); if (again.current.delete(id)) void refresh(id); }
  }, [announce, client, current, mutate]);
  // Inbox changes arrive as host pushes. The only other read is the first one for a hydrated conversation; a failed
  // read is not retried on a timer (the next push, or the next action that refreshes, reads again).
  useEffect(() => subscribeStateTopic(client, 'conversation.inbox', (scope) => { void refresh(scope); }), [client, refresh]);
  useEffect(() => {
    for (const [id, controller] of Object.entries(journal.controllers)) {
      const a = controller.attachment; if (a == null || !controller.hydrated) continue;
      const key = id + ':' + a.attachment_id + ':' + a.attachment_revision;
      if (firstRead.current.has(key)) continue;
      firstRead.current.add(key); void refresh(id);
    }
  }, [journal.controllers, refresh]);

  const submit = useCallback(async (id: string, itemID: string, mode: 'accumulate' | 'interrupt') => {
    const local = held.current.get(itemID); const controller = current.current[id];
    const scope = controller && scopeOf(controller); const route = controller?.selectedRouteModel;
    if (!local || local.inFlight || local.phase === 'relocated') return;
    if (!scope) {
      if (local.timer !== undefined) clearTimeout(local.timer);
      local.timer = undefined;
      local.chip = { ...local.chip, error: 'Open the conversation to check this message’s submission.' };
      // Send now still interrupts the running turn: Stop needs no attachment. The message stays here, held, with that error.
      if (mode === 'interrupt') void stopRef.current?.('interrupt', id).catch(() => undefined);
      changed(); return;
    }
    if (local.timer !== undefined) clearTimeout(local.timer);
    local.timer = undefined;
    local.inFlight = true; local.phase = 'submitting'; local.chip = { ...local.chip, submitting: true, error: undefined }; changed();
    const submittedAt = Date.now();
    local.noAckTimer = setTimeout(() => {
      if (held.current.get(itemID) !== local || local.phase !== 'submitting') return;
      void client.uiEvent({ level: 'info', event: 'conversation.send.no_ack', surface: 'chat',
        operation_id: itemID, conversation_id: id,
        fields: { identity_kind: 'inbox_item_id', elapsed_ms: Date.now() - submittedAt, decision: 'no_ack' } }).catch(() => undefined);
    }, 5_000);
    local.unconfirmedTimer = setTimeout(() => {
      if (held.current.get(itemID) !== local || local.phase !== 'submitting') return;
      local.phase = 'unconfirmed'; local.chip = { ...local.chip, submitting: true, error: NOT_CONFIRMED }; changed();
    }, 10_000);
    try {
      const item = await client.conversationInboxSubmit(scope, itemID, local.chip.item.content, mode, route ?? undefined,
        (miss) => reportControlMiss(client, id, 'conversation.inbox.submit.v1', miss));
      // The person removed it while the host was taking it: remove what landed.
      if (held.current.get(itemID) !== local) { if (local.removed) void removeInboxItem(client, scope, item).catch(() => undefined).finally(() => refresh(id)); return; }
      if (item.item_id !== itemID || !item.conversation_id) throw new Error('The host returned an incomplete submission identity.');
      clearAcknowledgementTimers(local);
      observeSendAgainItem(sendAgainIntents.current, item);
      if (item.state === 'delivered' && item.operation_id) awaiting.current.add(item.operation_id);
      const destination = item.conversation_id;
      if (current.current[destination]?.hydrated) {
        held.current.delete(itemID);
        mutate(destination, (latest) => ({ ...latest, inbox: [...latest.inbox.filter((row) => row.item_id !== itemID), item] }));
      } else {
        local.phase = 'relocated'; local.chip = { item, held: false }; local.inFlight = false;
      }
      changed();
      announce?.('polite', item.state === 'pending' ? WAITING_FOR_DELIVERY : `Message ${item.state}.`);
      void refresh(destination); void poll(destination);
    } catch (error) {
      if (held.current.get(itemID) !== local) { if (local.removed) void refresh(id); return; }
      clearAcknowledgementTimers(local);
      failSendAgain(sendAgainIntents.current, itemID);
      const typed = typedErrorOf(error);
      const message = typed?.code === 'reply-timeout' || Date.now() - submittedAt >= 9_500 ? NOT_CONFIRMED
        : typed?.message || 'Submission was not confirmed. Retry checks the same saved message identity.';
      local.inFlight = false; local.phase = 'unconfirmed'; local.chip = { ...local.chip, submitting: false, error: message };
      changed(); announce?.('assertive', local.chip.error!); void refresh(id);
    }
  }, [announce, client, current, mutate, poll, refresh]);

  const composerBusy = (controller: ConversationController | null | undefined): boolean => hasComposerBusy(controller,
    controller !== undefined && controller !== null && [...held.current.values()].some((local) =>
      local.chip.item.conversation_id === controller.id && local.phase === 'submitting'), awaiting.current);
  // `target` names a conversation shown outside Chat (a Board pane); without it the active tab is meant.
  const send = useCallback((text: string, interrupt = false, sendAgain?: SendAgainIntent, target?: string): string | null => {
    if (client.lastReady()?.chat_only === true) { announce?.('polite', 'Gormlin is starting. Try sending again in a moment.'); return null; }
    const id = sendAgain?.conversationId ?? target ?? activeID.current; const controller = id === null ? undefined : current.current[id];
    const busy = composerBusy(controller);
    // Send now while a turn runs acts at once: the host resolves the model from the running turn and the saved
    // state is not needed, so only the image gate below can hold it. A plain send keeps its gates.
    const sendingNow = interrupt && busy && id !== null && controller !== undefined;
    if (!sendingNow) {
      if (id && transitioning?.current.has(id)) { announce?.('assertive', 'Wait for the conversation action to finish before sending.'); return null; }
      if (!id || !controller?.hydrated || (!controller.selectedRouteModel && !busy) || !scopeOf(controller)) {
        announce?.('assertive', 'Wait for the saved conversation and choose a model before sending.'); return null;
      }
    }
    if (!id || !controller) return null;
    const images = sendAgain === undefined ? controller.images : [];
    if (images.some((image) => image.state !== 'ready' || !image.canonical)) {
      announce?.('assertive', 'Resolve or remove the attached images before sending.'); return null;
    }
    // Page-built canonical blocks: typed text, the composer's canonical images, or a message being sent again.
    const blocks: ContentBlock[] = sendAgain?.contentBlocks.length ? [...sendAgain.contentBlocks] as unknown as ContentBlock[] : [
      ...(text.trim() ? [{ type: 'text' as const, text }] : []),
      ...images.map((image) => image.canonical as unknown as ContentBlock),
    ];
    if (blocks.length === 0) return null;
    const itemID = crypto.randomUUID();
    const content: InboxItem['content'] = { blocks };
    const item: InboxItem = { item_id: itemID, conversation_id: id, content, origin: 'operator', state: 'pending', revision: 0, arrival_sequence: 0, created_at: new Date().toISOString() };
    if (sendAgain !== undefined) sendAgainIntents.current.set(itemID, sendAgain);
    const hold = sendHoldFor(busy, interrupt, holdMS);
    const local: Held = { chip: { item, held: hold.ms > 0 }, images, phase: 'held', mode: interrupt ? 'interrupt' : 'accumulate' };
    held.current.set(itemID, local);
    if (sendAgain === undefined) mutate(id, (latest) => ({ ...latest, draft: '', images: latest.images.filter((image) => !images.some((sent) => sent.id === image.id)) }));
    // The decision and its cause: held (idle or busy) so Esc can cancel it, or sent now (interrupt, or the hold is configured off).
    void client.uiEvent({ level: 'info', event: 'conversation.send.hold', surface: 'chat', operation_id: itemID, conversation_id: id,
      cause: hold.ms > 0 ? `${hold.kind}_hold` : hold.kind === 'interrupt' ? 'interrupt_send' : 'hold_disabled',
      fields: { decision: hold.ms > 0 ? 'hold' : 'send_now', hold_kind: hold.kind, hold_ms: hold.ms } }).catch(() => undefined);
    if (hold.ms > 0) local.timer = setTimeout(() => { void submit(id, itemID, 'accumulate'); }, hold.ms);
    else void submit(id, itemID, interrupt ? 'interrupt' : 'accumulate');
    changed(); return itemID;
  }, [activeID, announce, client, current, holdMS, mutate, submit, transitioning]);

  const stop = useCallback(async (intent: 'stop' | 'interrupt' = 'stop', target?: string) => {
    // Stop is addressed by conversation alone: no attachment scope, no hydrated controller, nothing to wait for.
    const id = target ?? activeID.current; if (!id) return;
    await client.conversationStop(id, intent, (miss) => reportControlMiss(client, id, 'conversation.stop.v1', miss)); void poll(id); void refresh(id);
  }, [activeID, client, poll, refresh]);
  stopRef.current = stop;
  const interrupt = useCallback(async (target?: string) => {
    const id = target ?? activeID.current; if (!id) return;
    // The interrupt is on the wire first; held messages are submitted beside it, never before it, and a failed
    // submit does not hold the interrupt back.
    const stopped = stop('interrupt', id);
    const submits = [...held.current].filter(([, local]) => local.chip.item.conversation_id === id).map(([key]) => submit(id, key, 'accumulate'));
    const [stopResult] = await Promise.allSettled([stopped, ...submits]);
    if (stopResult.status === 'rejected') throw stopResult.reason;
  }, [activeID, stop, submit]);
  const escape = useCallback((target?: string): boolean => {
    const id = target ?? activeID.current; if (!id) return false;
    const locals = [...held.current.values()].filter((local) => local.chip.item.conversation_id === id && local.phase === 'held');
    const local = locals[locals.length - 1];
    if (local) {
      clearTimeout(local.timer); held.current.delete(local.chip.item.item_id); changed();
      failSendAgain(sendAgainIntents.current, local.chip.item.item_id);
      const text = local.chip.item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n');
      mutate(id, (latest) => ({ ...latest, draft: [text, latest.draft].filter(Boolean).join('\n'), images: [...local.images, ...latest.images] }));
      void client.uiEvent({ level: 'info', event: 'conversation.send.hold_cancelled', surface: 'chat', operation_id: local.chip.item.item_id,
        conversation_id: id, cause: 'escape', fields: { decision: 'restore', images_restored: local.images.length } }).catch(() => undefined);
      announce?.('polite', 'Send cancelled. Message and attachments restored.'); return true;
    }
    const controller = current.current[id];
    if (controller?.draft.trim() || controller?.images.length) return true;
    void stop('stop', id).catch((error) => announce?.('assertive', typedErrorOf(error)?.message ?? 'Stop was not confirmed.'));
    return true;
  }, [activeID, announce, client, current, mutate, stop]);

  const edit = useCallback(async (chip: PendingInboxChip, text: string) => {
    const item = chip.item; const local = held.current.get(item.item_id);
    const content: InboxItem['content'] = { blocks: [...(text.trim() ? [{ type: 'text' as const, text }] : []), ...item.content.blocks.filter((block) => block.type !== 'text')] };
    if (local) {
      if (local.phase !== 'held') throw new Error('This message is being submitted; its content is frozen until the host confirms its state.');
      local.chip = { ...local.chip, item: { ...item, content } }; changed(); await submit(item.conversation_id, item.item_id, 'accumulate'); return;
    }
    const controller = current.current[item.conversation_id]; const scope = controller && scopeOf(controller);
    if (!scope) return;
    try { await client.conversationInboxEdit(scope, item, content); }
    finally { await refresh(item.conversation_id); }
  }, [client, current, refresh, submit]);
  const remove = useCallback(async (chip: PendingInboxChip) => {
    const item = chip.item; const local = held.current.get(item.item_id);
    // The person can always take their own message back: held, being submitted, or unconfirmed.
    if (local) { clearTimeout(local.timer); clearAcknowledgementTimers(local); held.current.delete(item.item_id); failSendAgain(sendAgainIntents.current, item.item_id); changed(); }
    if (local?.phase === 'held') return;
    if (local) local.removed = true;
    const controller = current.current[item.conversation_id]; const scope = controller && scopeOf(controller);
    if (!scope) return;
    try { await removeInboxItem(client, scope, item); }
    finally { await refresh(item.conversation_id); }
  }, [client, current, refresh]);
  const chips = (id: string | null): readonly PendingInboxChip[] => id === null ? [] : [...new Map<string, PendingInboxChip>([
    ...[...held.current.values()].filter((local) => local.chip.item.conversation_id === id).map((local) => ({ ...local.chip, held: local.phase === 'held' })),
    ...(current.current[id]?.inbox ?? []).filter((item) => ['pending', 'preparing', 'failed'].includes(item.state) || (item.state === 'removed' && item.cause)).map((item) => ({ item, held: false })),
  ].map((chip) => [chip.item.item_id, chip] as const)).values()];
  const pauseEdit = (chip: PendingInboxChip) => { const local = held.current.get(chip.item.item_id); if (local?.phase === 'held') { clearTimeout(local.timer); local.timer = undefined; changed(); } };
  const cancelEdit = (chip: PendingInboxChip) => { if (held.current.get(chip.item.item_id)?.phase === 'held') void submit(chip.item.conversation_id, chip.item.item_id, 'accumulate'); };
  const restore = async (chip: PendingInboxChip, editedText?: string) => {
    const id = chip.item.conversation_id; const controller = current.current[id]; if (!controller) return;
    const local = held.current.get(chip.item.item_id);
    if (chip.item.state === 'failed' || (local && local.phase !== 'held')) await remove(chip);
    const text = editedText ?? chip.item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n');
    const restored = restoredInboxImages(chip.item, controller);
    mutate(id, (latest) => ({ ...latest, draft: [latest.draft, text].filter(Boolean).join('\n'), images: [...latest.images, ...restored.filter((image) => !latest.images.some((old) => old.canonical?.uri === image.canonical?.uri))] }));
    announce?.('polite', 'Message restored to the composer. It has not been sent.');
  };
  const hasLocal = (id: string) => [...held.current.values()].some((local) => local.chip.item.conversation_id === id);
  const detached = (active: string | null) => [...held.current.values()].filter((local) => active === null || local.chip.item.conversation_id !== active || !current.current[active]?.attachment).map((local) => ({ chip: local.chip, images: local.images, saved: local.phase === 'relocated' }));
  return { send, busy: composerBusy, stop, interrupt, escape, edit, remove, restore, pauseEdit, cancelEdit, chips, hasLocal, detached,
    retry: (chip: PendingInboxChip) => submit(chip.item.conversation_id, chip.item.item_id, held.current.get(chip.item.item_id)?.mode ?? 'accumulate') };
}

function restoredInboxImages(item: InboxItem, controller: ConversationJournal['current']['current'][string]): ComposerImage[] {
  return item.content.blocks.filter((block) => block.type === 'image' || block.type === 'document').map((block) => {
    const canonical = block as unknown as NonNullable<ComposerImage['canonical']>;
    return { id: crypto.randomUUID(), requestId: crypto.randomUUID(), filename: canonical.filename, mediaType: canonical.media_type,
      size: canonical.size, offset: canonical.size, state: 'ready', canonical,
      // Ready canonical objects are read by URI; this placeholder is never uploaded.
      file: new File([], canonical.filename, { type: canonical.media_type }), fileSource: 'host-placeholder',
      capture: { controllerId: controller.id, conversation_id: controller.id, standing_agent_id: controller.coordinate.standing_agent_id,
        head_id: controller.coordinate.head_id, generation: controller.coordinate.generation, page_token: 'restored-inbox-object',
        surface_target_id: '', surface_generation: 0, attachment_id: controller.attachment?.attachment_id ?? '',
        attachment_revision: controller.attachment?.attachment_revision ?? 0, draft_id: crypto.randomUUID() } };
  });
}

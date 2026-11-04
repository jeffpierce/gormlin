import { useCallback, useEffect, useRef, useState, type MutableRefObject } from 'react';
import { IdleBackoff } from '../bridge/idleBackoff';
import type { HostClient } from '../bridge/client';
import type { InboxItem } from '../bridge/conversationInboxClient';
import type { ContentBlock } from '../bridge/generated/conversationInbox.gen';
import { hasActiveConversationWork, scopeOf, type ConversationController } from './conversationControllerState';
import { hasComposerBusy } from './composerBusy';
import type { ConversationJournal } from './useConversationJournal';
import type { ComposerImage } from './composerTypes';
import { typedErrorOf } from './transcriptModel';
import type { SendAgainIntent } from './messageActions';

export interface PendingInboxChip {
  readonly item: InboxItem; readonly held: boolean; readonly submitting?: boolean; readonly error?: string;
}
type Held = { chip: PendingInboxChip; images: readonly ComposerImage[]; phase: 'held' | 'submitting' | 'unconfirmed'; timer?: ReturnType<typeof setTimeout>; noAckTimer?: ReturnType<typeof setTimeout>; unconfirmedTimer?: ReturnType<typeof setTimeout> };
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
  activeID: MutableRefObject<string | null>, announce?: Announce, holdMS = 1500) {
  const { current, mutate, poll } = journal;
  const held = useRef(new Map<string, Held>());
  const sendAgainIntents = useRef(new Map<string, SendAgainIntent>());
  const awaiting = useRef(new Set<string>());
  const [, rerender] = useState(0);
  const changed = () => rerender((revision) => revision + 1);
  const refreshing = useRef(new Set<string>());
  const backoff = useRef(new Map<string, { failures: number; after: number }>());
  const idle = useRef(new Map<string, { backoff: IdleBackoff; at: number }>());
  const refresh = useCallback(async (id: string) => {
    const controller = current.current[id]; const scope = controller && scopeOf(controller);
    if (!scope || !controller.hydrated || refreshing.current.has(id)) return;
    refreshing.current.add(id);
    try {
      const items = await client.conversationInboxList(scope);
      for (const item of items) observeSendAgainItem(sendAgainIntents.current, item);
      for (const item of items) if (item.state === 'delivered' && item.operation_id
        && ['pending', 'preparing'].includes((current.current[id]?.inbox ?? []).find((row) => row.item_id === item.item_id)?.state ?? '')) awaiting.current.add(item.operation_id);
      backoff.current.delete(id);
      const quiet = idle.current.get(id) ?? { backoff: new IdleBackoff(1000, 5000), at: 0 };
      quiet.backoff.observe(items.map((item) => `${item.item_id}:${item.state}`).join('|')); quiet.at = Date.now(); idle.current.set(id, quiet);
      const previous = new Map((current.current[id]?.inbox ?? []).map((item) => [item.item_id, item.state]));
      const settled = items.some((item) => ['delivered', 'failed'].includes(item.state)
        && ['pending', 'preparing'].includes(previous.get(item.item_id) ?? ''));
      const stillWaiting = Object.entries(current.current).some(([conversationID, entry]) =>
        (conversationID === id ? items : entry.inbox).some((item) => ['pending', 'preparing'].includes(item.state)));
      mutate(id, (latest) => ({ ...latest, inbox: items }));
      if (settled && !stillWaiting) announce?.('polite', '', WAITING_FOR_DELIVERY);
      for (const item of items) {
        const local = held.current.get(item.item_id);
        if (local && local.timer === undefined) { held.current.delete(item.item_id); changed(); }
      }
    } catch (error) {
      const failures = (backoff.current.get(id)?.failures ?? 0) + 1;
      backoff.current.set(id, { failures, after: Date.now() + Math.min(30_000, 1000 * 2 ** Math.min(failures, 5)) });
      // A read that expired in the admission queue is back-pressure the bridge already summarizes, not something to act on.
      const cause = typedErrorOf(error)?.code ?? 'unavailable';
      if (failures === 1) void client.uiEvent({ level: cause === 'reply-timeout' ? 'info' : 'warn', event: 'conversation.inbox.read_failed', surface: 'chat', conversation_id: id,
        cause }).catch(() => undefined);
    } finally { refreshing.current.delete(id); }
  }, [announce, client, current, mutate]);
  useEffect(() => {
    const tick = () => {
      for (const [id, controller] of Object.entries(current.current)) {
        const busy = hasActiveConversationWork(controller)
          || controller.inbox.some((item) => ['pending', 'preparing'].includes(item.state))
          || [...held.current.values()].some((local) => local.chip.item.conversation_id === id);
        // An idle open conversation re-reads at the idle backoff (1 s up to 5 s); work in flight stays at the 1 s tick.
        const quiet = idle.current.get(id);
        const due = busy || quiet === undefined || Date.now() - quiet.at >= quiet.backoff.delayMs();
        if ((busy || id === activeID.current) && due && Date.now() >= (backoff.current.get(id)?.after ?? 0)) void refresh(id);
      }
    };
    tick(); const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, [activeID, current, refresh]);

  const submit = useCallback(async (id: string, itemID: string, mode: 'accumulate' | 'interrupt') => {
    const local = held.current.get(itemID); const controller = current.current[id];
    const scope = controller && scopeOf(controller); const route = controller?.selectedRouteModel;
    if (!local || !scope || local.phase === 'submitting') return;
    if (local.timer !== undefined) clearTimeout(local.timer);
    local.timer = undefined;
    local.phase = 'submitting'; local.chip = { ...local.chip, submitting: true, error: undefined }; changed();
    const submittedAt = Date.now();
    local.noAckTimer = setTimeout(() => {
      if (held.current.get(itemID) !== local || local.phase !== 'submitting') return;
      void client.uiEvent({ level: 'info', event: 'conversation.send.no_ack', surface: 'chat',
        operation_id: itemID, conversation_id: id,
        fields: { identity_kind: 'inbox_item_id', elapsed_ms: Date.now() - submittedAt, decision: 'no_ack' } }).catch(() => undefined);
    }, 5_000);
    local.unconfirmedTimer = setTimeout(() => {
      if (held.current.get(itemID) !== local || local.phase !== 'submitting') return;
      local.phase = 'unconfirmed'; local.chip = { ...local.chip, submitting: false, error: NOT_CONFIRMED }; changed();
    }, 10_000);
    try {
      const item = await client.conversationInboxSubmit(scope, itemID, local.chip.item.content, mode, route ?? undefined);
      clearAcknowledgementTimers(local);
      observeSendAgainItem(sendAgainIntents.current, item);
      if (item.state === 'delivered' && item.operation_id) awaiting.current.add(item.operation_id);
      held.current.delete(itemID); changed();
      mutate(id, (latest) => ({ ...latest, inbox: [...latest.inbox.filter((row) => row.item_id !== itemID), item] }));
      announce?.('polite', item.state === 'pending' ? WAITING_FOR_DELIVERY : `Message ${item.state}.`);
      void refresh(id); void poll(id);
    } catch (error) {
      clearAcknowledgementTimers(local);
      failSendAgain(sendAgainIntents.current, itemID);
      const typed = typedErrorOf(error);
      const message = typed?.code === 'reply-timeout' || Date.now() - submittedAt >= 9_500 ? NOT_CONFIRMED
        : typed?.message || 'Submission was not confirmed. Retry checks the same saved message identity.';
      local.phase = 'unconfirmed'; local.chip = { ...local.chip, submitting: false, error: message };
      changed(); announce?.('assertive', local.chip.error!); void refresh(id);
    }
  }, [announce, client, current, mutate, poll, refresh]);

  const composerBusy = (controller: ConversationController | null | undefined): boolean => hasComposerBusy(controller,
    controller !== undefined && controller !== null && [...held.current.values()].some((local) =>
      local.chip.item.conversation_id === controller.id && local.phase === 'submitting'), awaiting.current);
  const send = useCallback((text: string, interrupt = false, sendAgain?: SendAgainIntent): string | null => {
    const id = sendAgain?.conversationId ?? activeID.current; const controller = id === null ? undefined : current.current[id];
    const busy = composerBusy(controller);
    if (!id || !controller?.hydrated || (!controller.selectedRouteModel && !busy) || !scopeOf(controller)) {
      announce?.('assertive', 'Wait for the saved conversation and choose a model before sending.'); return null;
    }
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
    const local: Held = { chip: { item, held: busy && !interrupt }, images, phase: 'held' };
    held.current.set(itemID, local);
    if (sendAgain === undefined) mutate(id, (latest) => ({ ...latest, draft: '', images: latest.images.filter((image) => !images.some((sent) => sent.id === image.id)) }));
    if (busy && !interrupt && holdMS > 0) local.timer = setTimeout(() => { void submit(id, itemID, 'accumulate'); }, holdMS);
    else void submit(id, itemID, interrupt ? 'interrupt' : 'accumulate');
    changed(); return itemID;
  }, [activeID, announce, current, holdMS, mutate, submit]);

  const stop = useCallback(async (intent: 'stop' | 'interrupt' = 'stop') => {
    const id = activeID.current; const controller = id && current.current[id]; const scope = controller && scopeOf(controller);
    if (!id || !scope) return;
    await client.conversationStop(scope, intent); void poll(id); void refresh(id);
  }, [activeID, client, current, poll, refresh]);
  const interrupt = useCallback(async () => {
    const id = activeID.current; if (!id) return;
    for (const [key, local] of held.current) if (local.chip.item.conversation_id === id) await submit(id, key, 'accumulate');
    await stop('interrupt');
  }, [activeID, stop, submit]);
  const escape = useCallback((): boolean => {
    const id = activeID.current; if (!id) return false;
    const locals = [...held.current.values()].filter((local) => local.chip.item.conversation_id === id && local.phase === 'held');
    const local = locals[locals.length - 1];
    if (local) {
      clearTimeout(local.timer); held.current.delete(local.chip.item.item_id); changed();
      failSendAgain(sendAgainIntents.current, local.chip.item.item_id);
      const text = local.chip.item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n');
      mutate(id, (latest) => ({ ...latest, draft: [text, latest.draft].filter(Boolean).join('\n'), images: [...local.images, ...latest.images] }));
      announce?.('polite', 'Send cancelled. Message and attachments restored.'); return true;
    }
    const controller = current.current[id];
    if (controller?.draft.trim() || controller?.images.length) return true;
    void stop().catch((error) => announce?.('assertive', typedErrorOf(error)?.message ?? 'Stop was not confirmed.'));
    return true;
  }, [activeID, announce, current, mutate, stop]);

  const edit = useCallback(async (chip: PendingInboxChip, text: string) => {
    const item = chip.item; const local = held.current.get(item.item_id);
    const content: InboxItem['content'] = { blocks: [...(text.trim() ? [{ type: 'text' as const, text }] : []), ...item.content.blocks.filter((block) => block.type !== 'text')] };
    if (local) {
      if (local.phase !== 'held') throw new Error('This message is being submitted; its content is frozen until the host confirms its state.');
      local.chip = { ...local.chip, item: { ...item, content } }; changed(); await submit(item.conversation_id, item.item_id, 'accumulate'); return;
    }
    const controller = current.current[item.conversation_id]; const scope = controller && scopeOf(controller);
    if (!scope) return;
    await client.conversationInboxEdit(scope, item, content); await refresh(item.conversation_id);
  }, [client, current, refresh, submit]);
  const remove = useCallback(async (chip: PendingInboxChip) => {
    const item = chip.item; const local = held.current.get(item.item_id);
    if (local) {
      if (local.phase !== 'held') throw new Error('Submission is in progress or unconfirmed. Check its saved identity before removing it.');
      clearTimeout(local.timer); held.current.delete(item.item_id); failSendAgain(sendAgainIntents.current, item.item_id); changed(); return;
    }
    const controller = current.current[item.conversation_id]; const scope = controller && scopeOf(controller);
    if (!scope) return;
    await client.conversationInboxRemove(scope, item); await refresh(item.conversation_id);
  }, [client, current, refresh]);
  const chips = (id: string | null): readonly PendingInboxChip[] => id === null ? [] : [...new Map<string, PendingInboxChip>([
    ...[...held.current.values()].filter((local) => local.chip.item.conversation_id === id).map((local) => ({ ...local.chip, held: local.phase === 'held' })),
    ...(current.current[id]?.inbox ?? []).filter((item) => ['pending', 'preparing', 'failed'].includes(item.state) || (item.state === 'removed' && item.cause)).map((item) => ({ item, held: false })),
  ].map((chip) => [chip.item.item_id, chip] as const)).values()];
  const pauseEdit = (chip: PendingInboxChip) => { const local = held.current.get(chip.item.item_id); if (local?.phase === 'held') { clearTimeout(local.timer); local.timer = undefined; changed(); } };
  const cancelEdit = (chip: PendingInboxChip) => { if (held.current.get(chip.item.item_id)?.phase === 'held') void submit(chip.item.conversation_id, chip.item.item_id, 'accumulate'); };
  const restore = async (chip: PendingInboxChip, editedText?: string) => {
    const id = chip.item.conversation_id; const controller = current.current[id]; if (!controller) return;
    if (chip.item.state === 'failed') await remove(chip);
    const text = editedText ?? chip.item.content.blocks.filter((block) => block.type === 'text').map((block) => block.text).join('\n');
    const restored = restoredInboxImages(chip.item, controller);
    mutate(id, (latest) => ({ ...latest, draft: [latest.draft, text].filter(Boolean).join('\n'), images: [...latest.images, ...restored.filter((image) => !latest.images.some((old) => old.canonical?.uri === image.canonical?.uri))] }));
    announce?.('polite', 'Message restored to the composer. It has not been sent.');
  };
  return { send, busy: composerBusy, stop, interrupt, escape, edit, remove, restore, pauseEdit, cancelEdit, chips, retry: (chip: PendingInboxChip) => submit(chip.item.conversation_id, chip.item.item_id, 'accumulate') };
}

function restoredInboxImages(item: InboxItem, controller: ConversationJournal['current']['current'][string]): ComposerImage[] {
  return item.content.blocks.filter((block) => block.type === 'image' || block.type === 'document').map((block) => {
    const canonical = block as unknown as NonNullable<ComposerImage['canonical']>;
    return { id: crypto.randomUUID(), requestId: crypto.randomUUID(), filename: canonical.filename, mediaType: canonical.media_type,
      size: canonical.size, offset: canonical.size, state: 'ready', canonical,
      // Ready canonical objects are read by URI; this placeholder is never uploaded.
      file: new File([], canonical.filename, { type: canonical.media_type }),
      capture: { controllerId: controller.id, conversation_id: controller.id, standing_agent_id: controller.coordinate.standing_agent_id,
        head_id: controller.coordinate.head_id, generation: controller.coordinate.generation, page_token: 'restored-inbox-object',
        surface_target_id: '', surface_generation: 0, attachment_id: controller.attachment?.attachment_id ?? '',
        attachment_revision: controller.attachment?.attachment_revision ?? 0, draft_id: crypto.randomUUID() } };
  });
}

import { useCallback, useRef, type MutableRefObject } from 'react';
import type { HostClient } from '../bridge/client';
import { markModelChoiceEditing, observedModelChoice, sameAttachment, sameModelChoiceObservation, type ConversationController } from './conversationControllerState';
import { typedErrorOf } from './transcriptModel';
import type { RouteModelChoice } from './routeModelChoice';
import { AUTO_POOL_ID } from '../bridge/routeModelChoiceClient';

type ConversationRef = MutableRefObject<Record<string, ConversationController>>;
type Mutate = (id: string, update: (item: ConversationController) => ConversationController) => void;
type AnnounceRef = MutableRefObject<((level: 'polite' | 'assertive', text: string) => void) | undefined>;
const safeCause = (value: string | undefined): string | undefined => value && /^[a-z0-9_-]{1,80}$/i.test(value) ? value : undefined;

/** Route and effort preferences share the conversation model-choice host readback. */
export function useConversationModelChoiceMutations(client: HostClient, current: ConversationRef, activeID: MutableRefObject<string | null>, mutate: Mutate, announceRef: AnnounceRef,
  startConversation: () => Promise<string | undefined>) {
  const tails = useRef(new Map<string, Promise<void>>());
  const enqueue = useCallback(<T,>(id: string, action: () => Promise<T>): Promise<T> => {
    const previous = tails.current.get(id) ?? Promise.resolve();
    const result = previous.catch(() => undefined).then(action);
    const tail = result.then(() => undefined, () => undefined);
    tails.current.set(id, tail);
    void tail.finally(() => { if (tails.current.get(id) === tail) tails.current.delete(id); });
    return result;
  }, []);

  // A transport or projection error can arrive after the durable write. Read
  // back the exact attachment before describing the saved choice as known.
  const recoverChoice = useCallback(async (id: string, attachment: NonNullable<ConversationController['attachment']>, epoch: number, label: string, code?: string): Promise<never> => {
    const detail = code ? ` (${code})` : '';
    const before = current.current[id];
    if (!before || !sameAttachment(before.attachment, attachment) || before.modelChoiceEpoch !== epoch) {
      throw new Error(`${label} could not be confirmed because the conversation changed. Review the current choice.`);
    }
    let held: Awaited<ReturnType<HostClient['conversationModelChoiceRead']>>;
    try {
      held = await client.conversationModelChoiceRead({ attachment_id: attachment.attachment_id,
        attachment_revision: attachment.attachment_revision, conversation_id: id });
    } catch {
      mutate(id, (latest) => sameAttachment(latest.attachment, attachment) && sameModelChoiceObservation(latest, before)
        ? { ...latest, modelChoiceProjectionInvalid: true, modelChoiceEpoch: latest.modelChoiceEpoch + 1 } : latest);
      throw new Error(`${label} could not be confirmed${detail} and the saved choice could not be read. Refresh saved state and review it.`);
    }
    const latest = current.current[id];
    if (!latest || !sameAttachment(latest.attachment, attachment) || !sameModelChoiceObservation(latest, before)) {
      throw new Error(`${label} could not be confirmed because the conversation changed. Review the current choice.`);
    }
    if (held.revision < latest.modelChoiceRevision) {
      mutate(id, (item) => ({ ...item, modelChoiceProjectionInvalid: true, modelChoiceEpoch: item.modelChoiceEpoch + 1 }));
      throw new Error(`${label} could not be confirmed because the host returned an older choice. Refresh saved state.`);
    }
    mutate(id, (item) => ({ ...observedModelChoice(item, held), modelChoiceEpoch: item.modelChoiceEpoch + 1 }));
    throw new Error(`${label} was not confirmed${detail}. The saved choice is shown; review it before continuing.`);
  }, [client, current, mutate]);

  // Resolves to the refusal text for the picker's notice (null once saved, or once the operator moved to another conversation).
  const selectRouteModel = useCallback(async (choice: RouteModelChoice): Promise<string | null> => {
    // With no conversation open, picking a model starts one and the choice lands on it (project lead,
    // 2026-11-10: it was refused with "open or start a conversation and choose again").
    let id: string | null = activeID.current;
    if (id === null) {
      id = (await startConversation().catch(() => undefined)) ?? activeID.current;
      // The new conversation's controller arrives with the next render: wait for it, at most 3 s.
      for (let tries = 0; id !== null && current.current[id]?.attachment == null && tries < 30; tries++) await new Promise((resolve) => window.setTimeout(resolve, 100));
    }
    const item = id === null ? undefined : current.current[id];
    const refused = (text: string, cause: string, conversationId: string | null, causeType?: string) => {
      if (activeID.current === conversationId) announceRef.current?.('assertive', text);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed',
        surface: 'chat', ...(conversationId ? { conversation_id: conversationId } : {}), cause,
        ...(causeType ? { fields: { cause_type: causeType } } : {}) }).catch(() => undefined);
      return activeID.current === conversationId ? text : null;
    };
    if (id === null) return refused('A new conversation could not be started, so the model was not changed.', 'no_active_conversation', id);
    if (item?.attachment == null) return refused('This conversation is not attached to Chat yet, so the model was not changed. Open it in Chat and choose again.', 'conversation_detached', id);
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    const requested = current.current[id];
    return enqueue(id, async () => {
      if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) return null;
      const applies = () => sameAttachment(current.current[id]?.attachment ?? null, attachment)
        && current.current[id].modelChoiceEpoch === requested.modelChoiceEpoch;
      try {
        const saved = await client.conversationModelChoiceSet({ attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision, conversation_id: id }, choice);
        if (!applies() || saved.revision < current.current[id].modelChoiceRevision) return null;
        mutate(id, (latest) => ({ ...observedModelChoice(latest, saved), modelChoiceEpoch: latest.modelChoiceEpoch + 1 }));
        if (activeID.current === id) announceRef.current?.('polite', choice.pool_id === AUTO_POOL_ID ? 'Model: Auto' : choice.pool_id ? 'Model: route pool' : `Model: ${choice.vendor_model_id}`);
        return null;
      } catch (error: unknown) {
        if (!applies()) return null;
        const typed = typedErrorOf(error);
        const code = safeCause(typed?.code);
        const causeType = safeCause(typed?.causeType);
        try {
          if (activeID.current === id) announceRef.current?.('polite', 'Model change outcome is unconfirmed. Reading the saved choice from the host.');
          return await recoverChoice(id, attachment, requested.modelChoiceEpoch, 'The model change', code);
        } catch (reason) {
          return refused(reason instanceof Error ? reason.message : 'The model change could not be confirmed. Refresh saved state.', code ?? 'model_choice_unconfirmed', id, causeType);
        }
      }
    });
  }, [activeID, announceRef, client, current, enqueue, mutate, recoverChoice, startConversation]);

  const setConversationEffort = useCallback(async (effort: string) => {
    const id = activeID.current;
    const item = id === null ? undefined : current.current[id];
    if (id === null || item?.attachment == null) throw new Error('Conversation is detached; open it in Chat before changing effort.');
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    const epoch = current.current[id].modelChoiceEpoch;
    let saved: Awaited<ReturnType<HostClient['conversationModelEffortSet']>>;
    try {
      saved = await enqueue(id, () => client.conversationModelEffortSet({ attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision,
        conversation_id: id }, effort));
    } catch (error) {
      const typed = typedErrorOf(error); const code = safeCause(typed?.code); const causeType = safeCause(typed?.causeType);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed', surface: 'chat', conversation_id: id,
        cause: code ?? 'model_choice_unconfirmed', fields: { action: 'effort', ...(causeType ? { cause_type: causeType } : {}) } }).catch(() => undefined);
      return recoverChoice(id, attachment, epoch, 'The effort change', code);
    }
    if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) throw new Error('Conversation attachment changed. Refresh the saved state.');
    if (current.current[id].modelChoiceEpoch !== epoch || saved.revision < current.current[id].modelChoiceRevision) {
      throw new Error('The effort change was superseded by a newer choice. Review the current saved state.');
    }
    mutate(id, (latest) => observedModelChoice(latest, saved));
  }, [activeID, client, current, enqueue, mutate, recoverChoice]);

  const setConversationWindow = useCallback(async (windowChoice: '' | 'price_line' | 'full') => {
    const id = activeID.current;
    const item = id === null ? undefined : current.current[id];
    if (id === null || item?.attachment == null) throw new Error('Conversation is detached; open it in Chat before changing its context window.');
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    const epoch = current.current[id].modelChoiceEpoch;
    let saved: Awaited<ReturnType<HostClient['conversationModelWindowSet']>>;
    try {
      saved = await enqueue(id, () => client.conversationModelWindowSet({ attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision,
        conversation_id: id }, windowChoice));
    } catch (error) {
      const typed = typedErrorOf(error); const code = safeCause(typed?.code); const causeType = safeCause(typed?.causeType);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed', surface: 'chat', conversation_id: id,
        cause: code ?? 'model_choice_unconfirmed', fields: { action: 'window', ...(causeType ? { cause_type: causeType } : {}) } }).catch(() => undefined);
      return recoverChoice(id, attachment, epoch, 'The context window change', code);
    }
    if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) throw new Error('Conversation attachment changed. Refresh the saved state.');
    if (current.current[id].modelChoiceEpoch !== epoch || saved.revision < current.current[id].modelChoiceRevision) {
      throw new Error('The context window change was superseded by a newer choice. Review the current saved state.');
    }
    mutate(id, (latest) => observedModelChoice(latest, saved));
  }, [activeID, client, current, enqueue, mutate, recoverChoice]);

  return { selectRouteModel, setConversationEffort, setConversationWindow };
}

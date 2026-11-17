import { useCallback, useRef, type MutableRefObject } from 'react';
import type { HostClient } from '../bridge/client';
import { markModelChoiceEditing, observedModelChoice, sameModelChoiceObservation, type ConversationController } from './conversationControllerState';
import { typedErrorOf } from './transcriptModel';
import type { RouteModelChoice } from './routeModelChoice';
import { AUTO_POOL_ID } from '../bridge/routeModelChoiceClient';

type ConversationRef = MutableRefObject<Record<string, ConversationController>>;
type Mutate = (id: string, update: (item: ConversationController) => ConversationController) => void;
type AnnounceRef = MutableRefObject<((level: 'polite' | 'assertive', text: string) => void) | undefined>;
const safeCause = (value: string | undefined): string | undefined => value && /^[a-z0-9_-]{1,80}$/i.test(value) ? value : undefined;

/**
 * Route and effort preferences share the conversation model-choice host readback. A choice belongs to the
 * conversation: the host applies it whether or not this tab is attached, so the page sends only the
 * conversation id. Replies are ordered by the controller's choice epoch and the host's choice revision.
 */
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
  // back the conversation's choice before describing the saved choice as known.
  const recoverChoice = useCallback(async (id: string, epoch: number, label: string, code?: string): Promise<never> => {
    const detail = code ? ` (${code})` : '';
    const before = current.current[id];
    if (!before || before.modelChoiceEpoch !== epoch) {
      throw new Error(`${label} could not be confirmed because the conversation changed. Review the current choice.`);
    }
    let held: Awaited<ReturnType<HostClient['conversationModelChoiceRead']>>;
    try {
      held = await client.conversationModelChoiceRead({ conversation_id: id });
    } catch {
      mutate(id, (latest) => sameModelChoiceObservation(latest, before)
        ? { ...latest, modelChoiceProjectionInvalid: true, modelChoiceEpoch: latest.modelChoiceEpoch + 1 } : latest);
      throw new Error(`${label} could not be confirmed${detail}. Review the model before sending.`);
    }
    const latest = current.current[id];
    if (!latest || !sameModelChoiceObservation(latest, before)) {
      throw new Error(`${label} could not be confirmed because the conversation changed. Review the current choice.`);
    }
    if (held.revision < latest.modelChoiceRevision) {
      mutate(id, (item) => ({ ...item, modelChoiceProjectionInvalid: true, modelChoiceEpoch: item.modelChoiceEpoch + 1 }));
      throw new Error(`${label} could not be confirmed. Review the model before sending.`);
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
      for (let tries = 0; id !== null && current.current[id] == null && tries < 30; tries++) await new Promise((resolve) => window.setTimeout(resolve, 100));
    }
    const refused = (text: string, cause: string, conversationId: string | null, causeType?: string) => {
      if (activeID.current === conversationId) announceRef.current?.('assertive', text);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed',
        surface: 'chat', ...(conversationId ? { conversation_id: conversationId } : {}), cause,
        ...(causeType ? { fields: { cause_type: causeType } } : {}) }).catch(() => undefined);
      return activeID.current === conversationId ? text : null;
    };
    if (id === null) return refused('A new conversation could not be started, so the model was not changed.', 'no_active_conversation', id);
    const target = id;
    mutate(target, markModelChoiceEditing);
    const epoch = current.current[target]?.modelChoiceEpoch;
    return enqueue(target, async () => {
      const applies = () => current.current[target]?.modelChoiceEpoch === epoch;
      try {
        const saved = await client.conversationModelChoiceSet({ conversation_id: target }, choice);
        if (!applies() || saved.revision < current.current[target].modelChoiceRevision) return null;
        mutate(target, (latest) => ({ ...observedModelChoice(latest, saved), modelChoiceEpoch: latest.modelChoiceEpoch + 1 }));
        if (activeID.current === target) announceRef.current?.('polite', choice.pool_id === AUTO_POOL_ID ? 'Model: Auto' : choice.pool_id ? 'Model: route pool' : `Model: ${choice.vendor_model_id}`);
        return null;
      } catch (error: unknown) {
        if (!applies()) return null;
        const typed = typedErrorOf(error);
        const code = safeCause(typed?.code);
        const causeType = safeCause(typed?.causeType);
        try {
          if (activeID.current === target) announceRef.current?.('polite', 'Model change outcome is unconfirmed. Reading the saved choice from the host.');
          return await recoverChoice(target, epoch ?? -1, 'The model change', code);
        } catch (reason) {
          return refused(reason instanceof Error ? reason.message : 'The model change could not be confirmed. Review the model before sending.', code ?? 'model_choice_unconfirmed', target, causeType);
        }
      }
    });
  }, [activeID, announceRef, client, current, enqueue, mutate, recoverChoice, startConversation]);

  const setConversationEffort = useCallback(async (effort: string) => {
    const id = activeID.current;
    if (id === null) throw new Error('Open or start a conversation before changing effort.');
    mutate(id, markModelChoiceEditing);
    const epoch = current.current[id]?.modelChoiceEpoch;
    let saved: Awaited<ReturnType<HostClient['conversationModelEffortSet']>>;
    try {
      saved = await enqueue(id, () => client.conversationModelEffortSet({ conversation_id: id }, effort));
    } catch (error) {
      const typed = typedErrorOf(error); const code = safeCause(typed?.code); const causeType = safeCause(typed?.causeType);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed', surface: 'chat', conversation_id: id,
        cause: code ?? 'model_choice_unconfirmed', fields: { action: 'effort', ...(causeType ? { cause_type: causeType } : {}) } }).catch(() => undefined);
      return recoverChoice(id, epoch ?? -1, 'The effort change', code);
    }
    const latest = current.current[id];
    if (latest === undefined) return;
    if (latest.modelChoiceEpoch !== epoch || saved.revision < latest.modelChoiceRevision) {
      throw new Error('The effort change was superseded by a newer choice. Review the current saved state.');
    }
    mutate(id, (item) => observedModelChoice(item, saved));
  }, [activeID, client, current, enqueue, mutate, recoverChoice]);

  const setConversationWindow = useCallback(async (windowChoice: '' | 'price_line' | 'full') => {
    const id = activeID.current;
    if (id === null) throw new Error('Open or start a conversation before changing its context window.');
    mutate(id, markModelChoiceEditing);
    const epoch = current.current[id]?.modelChoiceEpoch;
    let saved: Awaited<ReturnType<HostClient['conversationModelWindowSet']>>;
    try {
      saved = await enqueue(id, () => client.conversationModelWindowSet({ conversation_id: id }, windowChoice));
    } catch (error) {
      const typed = typedErrorOf(error); const code = safeCause(typed?.code); const causeType = safeCause(typed?.causeType);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed', surface: 'chat', conversation_id: id,
        cause: code ?? 'model_choice_unconfirmed', fields: { action: 'window', ...(causeType ? { cause_type: causeType } : {}) } }).catch(() => undefined);
      return recoverChoice(id, epoch ?? -1, 'The context window change', code);
    }
    const latest = current.current[id];
    if (latest === undefined) return;
    if (latest.modelChoiceEpoch !== epoch || saved.revision < latest.modelChoiceRevision) {
      throw new Error('The context window change was superseded by a newer choice. Review the current saved state.');
    }
    mutate(id, (item) => observedModelChoice(item, saved));
  }, [activeID, client, current, enqueue, mutate, recoverChoice]);

  return { selectRouteModel, setConversationEffort, setConversationWindow };
}

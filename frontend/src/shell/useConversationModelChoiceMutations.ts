import { useCallback, useRef, type MutableRefObject } from 'react';
import type { HostClient } from '../bridge/client';
import { markModelChoiceEditing, observedModelChoice, sameAttachment, type ConversationController } from './conversationControllerState';
import { typedErrorOf } from './transcriptModel';
import type { RouteModelChoice } from './routeModelChoice';
import { AUTO_POOL_ID } from '../bridge/routeModelChoiceClient';

type ConversationRef = MutableRefObject<Record<string, ConversationController>>;
type Mutate = (id: string, update: (item: ConversationController) => ConversationController) => void;
type AnnounceRef = MutableRefObject<((level: 'polite' | 'assertive', text: string) => void) | undefined>;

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
    const refused = (text: string, cause: string, conversationId: string | null) => {
      announceRef.current?.('assertive', text);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed',
        surface: 'chat', ...(conversationId ? { conversation_id: conversationId } : {}), cause }).catch(() => undefined);
      return activeID.current === conversationId ? text : null;
    };
    if (id === null) return refused('A new conversation could not be started, so the model was not changed.', 'no_active_conversation', id);
    if (item?.attachment == null) return refused('This conversation is not attached to Chat yet, so the model was not changed. Open it in Chat and choose again.', 'conversation_detached', id);
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    return enqueue(id, () => client.conversationModelChoiceSet({ attachment_id: attachment.attachment_id,
      conversation_id: id }, choice)).then((saved) => {
      if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) return null;
      mutate(id, (latest) => ({ ...observedModelChoice(latest, saved),
        modelChoiceEpoch: latest.modelChoiceEpoch + 1 }));
      announceRef.current?.('polite', choice.pool_id === AUTO_POOL_ID ? 'Model: Auto' : choice.pool_id ? 'Model: route pool' : `Model: ${choice.vendor_model_id}`);
      return null;
    }).catch((error: unknown) => {
      const typed = typedErrorOf(error);
      // An unanswered change has an unknown outcome: read the choice back once so the composer shows what the host holds.
      if (!typed) void client.conversationModelChoiceRead({ attachment_id: attachment.attachment_id, conversation_id: id }).then((held) => {
        if (sameAttachment(current.current[id]?.attachment ?? null, attachment)) mutate(id, (latest) => ({ ...observedModelChoice(latest, held), modelChoiceEpoch: latest.modelChoiceEpoch + 1 }));
      }).catch(() => undefined);
      return refused(typed ? `${typed.code}: ${typed.message}` : 'The host did not acknowledge the model change. The choice was read back once from the host and is shown as it stands now.',
        typed?.code ?? 'untyped_host_error', id);
    });
  }, [activeID, announceRef, client, current, enqueue, mutate]);

  const setConversationEffort = useCallback(async (effort: string) => {
    const id = activeID.current;
    const item = id === null ? undefined : current.current[id];
    if (id === null || item?.attachment == null) throw new Error('Conversation is detached; open it in Chat before changing effort.');
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    const saved = await enqueue(id, () => client.conversationModelEffortSet({ attachment_id: attachment.attachment_id,
      conversation_id: id }, effort));
    if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) throw new Error('Conversation attachment changed. Refresh the saved state.');
    mutate(id, (latest) => observedModelChoice(latest, saved));
  }, [activeID, client, current, enqueue, mutate]);

  const setConversationWindow = useCallback(async (windowChoice: '' | 'price_line' | 'full') => {
    const id = activeID.current;
    const item = id === null ? undefined : current.current[id];
    if (id === null || item?.attachment == null) throw new Error('Conversation is detached; open it in Chat before changing its context window.');
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    const saved = await enqueue(id, () => client.conversationModelWindowSet({ attachment_id: attachment.attachment_id,
      conversation_id: id }, windowChoice));
    if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) throw new Error('Conversation attachment changed. Refresh the saved state.');
    mutate(id, (latest) => observedModelChoice(latest, saved));
  }, [activeID, client, current, enqueue, mutate]);

  return { selectRouteModel, setConversationEffort, setConversationWindow };
}

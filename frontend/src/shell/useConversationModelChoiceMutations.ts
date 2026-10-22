import { useCallback, useRef, type MutableRefObject } from 'react';
import type { HostClient } from '../bridge/client';
import { markModelChoiceEditing, observedModelChoice, sameAttachment, type ConversationController } from './conversationControllerState';
import { typedErrorOf } from './transcriptModel';
import type { RouteModelChoice } from './routeModelChoice';

type ConversationRef = MutableRefObject<Record<string, ConversationController>>;
type Mutate = (id: string, update: (item: ConversationController) => ConversationController) => void;
type AnnounceRef = MutableRefObject<((level: 'polite' | 'assertive', text: string) => void) | undefined>;

/** Route and effort preferences share the conversation model-choice host readback. */
export function useConversationModelChoiceMutations(client: HostClient, current: ConversationRef, activeID: MutableRefObject<string | null>, mutate: Mutate, announceRef: AnnounceRef) {
  const tails = useRef(new Map<string, Promise<void>>());
  const enqueue = useCallback(<T,>(id: string, action: () => Promise<T>): Promise<T> => {
    const previous = tails.current.get(id) ?? Promise.resolve();
    const result = previous.catch(() => undefined).then(action);
    const tail = result.then(() => undefined, () => undefined);
    tails.current.set(id, tail);
    void tail.finally(() => { if (tails.current.get(id) === tail) tails.current.delete(id); });
    return result;
  }, []);

  const selectRouteModel = useCallback((choice: RouteModelChoice) => {
    const id = activeID.current;
    const item = id === null ? undefined : current.current[id];
    if (id === null || item?.attachment == null) return;
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    void enqueue(id, () => client.conversationModelChoiceSet({ attachment_id: attachment.attachment_id,
      expected_attachment_revision: attachment.attachment_revision, conversation_id: id }, choice)).then((saved) => {
      if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) return;
      mutate(id, (latest) => ({ ...observedModelChoice(latest, saved),
        selectedBindingId: '', restoredBinding: null, restoredBindingSequence: null,
        modelChoiceEpoch: latest.modelChoiceEpoch + 1 }));
    }).catch((error: unknown) => {
      const typed = typedErrorOf(error);
      const cause = typed?.code ?? 'untyped_host_error';
      const text = typed ? `${typed.code}: ${typed.message}` : 'The host did not acknowledge the model change. The current choice will refresh automatically.';
      announceRef.current?.('assertive', text);
      void client.uiEvent({ level: 'warn', event: 'conversation.model_choice.set_failed',
        surface: 'chat', conversation_id: id, cause }).catch(() => undefined);
    });
  }, [activeID, announceRef, client, current, enqueue, mutate]);

  const setConversationEffort = useCallback(async (effort: string) => {
    const id = activeID.current;
    const item = id === null ? undefined : current.current[id];
    if (id === null || item?.attachment == null) throw new Error('Conversation is detached; open it in Chat before changing effort.');
    const attachment = item.attachment;
    mutate(id, markModelChoiceEditing);
    const saved = await enqueue(id, () => client.conversationModelEffortSet({ attachment_id: attachment.attachment_id,
      expected_attachment_revision: attachment.attachment_revision, conversation_id: id }, effort));
    if (!sameAttachment(current.current[id]?.attachment ?? null, attachment)) throw new Error('Conversation attachment changed. Refresh the saved state.');
    mutate(id, (latest) => observedModelChoice(latest, saved));
  }, [activeID, client, current, enqueue, mutate]);

  return { selectRouteModel, setConversationEffort };
}

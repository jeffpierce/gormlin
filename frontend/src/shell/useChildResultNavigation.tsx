import { CodedMessage } from './CodedMessage';
import { useCallback, useMemo, useRef, useState } from 'react';
import type { ChildResultOpenRequest } from './ChildResultInput';
import type { ChildResultClient } from '../bridge/childResultClient';
import type { ChildResultNavigation } from '../bridge/generated/childResult.gen';
import type { LiveControlClient } from '../bridge/liveControlClient';
import WorkerControlsDisclosure from '../worker-control/WorkerControlsDisclosure';
import { controlPlaneError } from '../control-plane/useControlPlane';

export function useChildResultNavigation(client: ChildResultClient & LiveControlClient, parentConversationId: string,
  onOpenConversation: (conversationId: string) => Promise<void>) {
  const [navigation, setNavigation] = useState<ChildResultNavigation | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  const clientRef = useRef(client); clientRef.current = client;
  const openConversationRef = useRef(onOpenConversation); openConversationRef.current = onOpenConversation;
  const currentParent = useRef(parentConversationId); currentParent.current = parentConversationId;
  const handleOpenChildResult = useCallback(async (request: ChildResultOpenRequest) => {
    if (inFlight.current) return;
    if (request.parentConversationId !== currentParent.current) { setError('The parent conversation changed. Open the result from its original message.'); return; }
    inFlight.current = true; setBusy(true); setError(null);
    try {
      const resolved = await clientRef.current.readChildResultNavigation({ result_id: request.resultId, parent_conversation_id: request.parentConversationId, parent_message_id: request.parentMessageId });
      if (currentParent.current !== request.parentConversationId) throw new Error('The conversation changed while the child was being resolved. Navigation was not applied.');
      await openConversationRef.current(resolved.child.conversation_id);
      setNavigation(resolved);
    } catch (cause) { setError(controlPlaneError(cause)); }
    finally { inFlight.current = false; setBusy(false); }
  }, []);
  const visible = navigation && [navigation.child.conversation_id, navigation.parent.conversation_id].includes(parentConversationId);
  const childResultPanel = useMemo(() => <>
    {busy && <p role="status">Resolving the original child from its published result…</p>}
    {error && <p role="alert"><CodedMessage text={error} /></p>}
    {visible && <aside className="childResultNavigation" aria-label="Original child result history">
      <details><summary>Original child result and control history</summary>
        <p>Child conversation {navigation.child.conversation_id} · accepted head {navigation.child.head_id} · generation {navigation.child.generation}.</p>
        <p>Result {navigation.result_id} · source receipt {navigation.source_receipt_id}.</p>
        {navigation.original_operation_id ? <WorkerControlsDisclosure key={navigation.original_operation_id} client={client} operationId={navigation.original_operation_id} terminal /> : <p>This source has no original provider operation to inspect.</p>}
      </details>
    </aside>}
  </>, [busy, client, error, navigation, parentConversationId, visible]);
  return { handleOpenChildResult, childResultPanel };
}

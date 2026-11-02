import { useCallback, useRef, type MutableRefObject } from 'react';
import type { Accepted, HostClient, HostReady, OperationHandle } from '../bridge/client';
import type { ConversationScope } from '../bridge/conversationInboxClient';
import { frameFromEnvelope, mergeControllerFrames, scopeForOperation, scopeOf } from './conversationControllerState';
import type { ConversationJournal } from './useConversationJournal';
import { typedErrorOf, typedErrorRow } from './transcriptModel';
import { restoredBindingHold } from './conversationBindingSelection';
import { expectedBindingOf } from '../bridge/expectedBindingOf';
import type { BrowserAnswerPrimePreparation, BrowserAnswerPrimeState } from '../bridge/generated/browserAnswerPrime.gen';
import { mergeNoticeHistory, noticeFromRow } from './conversationNotices';

type Announce = (level: 'polite' | 'assertive', text: string) => void;
type TerminalResult = (envelope: Record<string, unknown>) => void;
type AcceptedInput = (envelope: Accepted) => void;
type OperationOwner = { readonly conversationID: string; readonly scope?: ConversationScope };
export function useConversationOperations(client: HostClient, journal: ConversationJournal,
  activeID: MutableRefObject<string | null>, ready: HostReady | null, announce?: Announce,
  onTerminalResult?: TerminalResult, onAcceptedInput?: AcceptedInput) {
  // Keep the admitted scope with the operation. Looking up the current
  // conversation coordinate after another turn has advanced could retarget a
  // delayed Stop to a newer head.
  const owners = useRef(new Map<string, OperationOwner>());
  const browserForwardRequests = useRef(new Map<string, { requestID: string; conversationID: string; standingAgentID: string; operationID?: string }[]>());
  const { current, mutate, ingest, hydrate, poll } = journal;
  const notice = useCallback((id: string, code: string, text: string) => {
    const row = typedErrorRow(code, text);
    mutate(id, (item) => mergeControllerFrames({ ...item,
      notices: mergeNoticeHistory(item, [noticeFromRow(item, { ...row, chronology: { groupId: `local-notice:${row.id}`, createdAt: new Date().toISOString(),
        operationId: item.operations.find((op) => ['pending', 'cancelling'].includes(op.state))?.operationId ?? undefined,
        generation: item.coordinate.generation, sequence: item.throughSequence + 0.5, source: 'retained' } })!]) }, []));
    announce?.('assertive', text);
  }, [announce, mutate]);
  const consume = useCallback(async (id: string, operationID: string, handle: OperationHandle) => {
    let resultSeen = false;
    try {
      for await (const item of handle) {
        if (item.kind === 'sequence-gap') { void poll(id); continue; }
        const frame = frameFromEnvelope(operationID, item.envelope);
        if (frame !== null) ingest(id, [frame]);
        if (item.kind === 'result') {
          resultSeen = true;
          const envelope = item.envelope as Record<string, unknown>;
          announce?.('polite', `Message ${String(envelope.outcome)}.`);
          onTerminalResult?.(envelope);
        }
      }
    } catch { /* Durable replay owns recovery of missed page delivery. */ }
    if (!resultSeen) void poll(id);
  }, [announce, ingest, onTerminalResult, poll]);
  const send = useCallback((text: string, browserContext?: { conversationId?: string }): string | null => {
    const id = browserContext?.conversationId ?? activeID.current; const item = id === null ? undefined : current.current[id];
    const routeChoice = item?.selectedRouteModel ?? null;
    const readyImages = browserContext ? [] : item?.images.filter((image) => image.state === 'ready' && image.canonical !== undefined) ?? [];
    const blockedImages = !browserContext && (item?.images.some((image) => image.state !== 'ready' || image.canonical === undefined) ?? false);
    if (id === null || item === undefined || !item.hydrated || routeChoice === null) {
      announce?.('assertive', 'Wait for the saved conversation and choose a model before sending.');
      return null;
    }
    if (blockedImages) { announce?.('assertive', 'Remove or resolve the attached images before sending.'); return null; }
    if (text.trim() === '' && readyImages.length === 0) { announce?.('assertive', 'Add a message or image before sending.'); return null; }
    const requestID = crypto.randomUUID(); const submittedDraft = item.draft;
    const admittedScope = scopeOf(item);
    const submittedImageIDs = new Set(readyImages.map((image) => image.id));
    const blocks = [
      ...(text.trim() === '' ? [] : [{ type: 'text', text }]),
      ...readyImages.map((image) => image.canonical as unknown as Record<string, unknown>),
    ];
    mutate(id, (latest) => mergeControllerFrames({ ...latest,
      localOperations: [...latest.localOperations, { requestId: requestID, operationId: null,
        label: routeChoice.vendor_model_id, state: 'requested' }] }, []));
    const target = { route_model: routeChoice, execution_mode: routeChoice.execution_mode };
    void client.send({ input: { blocks }, ...target, stream: true, scope: admittedScope }).then(({ accepted, handle }) => {
      const acceptedOK = accepted.state === 'accepted';
      owners.current.set(accepted.operation_id, { conversationID: id, scope: admittedScope });
      // Associate the local request first so an already buffered accepted frame
      // does not appear as a second foreign operation in the controls.
      mutate(id, (latest) => mergeControllerFrames({ ...latest,
        draft: acceptedOK && !browserContext && latest.draft === submittedDraft ? '' : latest.draft,
        images: acceptedOK ? latest.images.filter((image) => !submittedImageIDs.has(image.id)) : latest.images,
        localOperations: latest.localOperations.map((op) => op.requestId !== requestID ? op : {
          ...op, operationId: accepted.operation_id, messageId: accepted.message_id,
          state: acceptedOK ? 'pending' : accepted.state === 'held' ? 'held' : 'failed',
        }) }, []));
      const frame = frameFromEnvelope(accepted.operation_id, accepted);
      if (frame !== null) ingest(id, [frame]);
      if (acceptedOK) {
        onAcceptedInput?.(accepted);
        void consume(id, accepted.operation_id, handle);
      }
      else {
        const error = typedErrorOf(accepted.error);
        notice(id, error?.code ?? 'send-rejected', error?.message ?? 'The host rejected this send. Your draft is retained.');
      }
    }).catch((error) => {
      mutate(id, (latest) => mergeControllerFrames({ ...latest, localOperations: latest.localOperations.map((op) =>
        op.requestId === requestID ? { ...op, state: 'interrupted' } : op) }, []));
      const typed = typedErrorOf(error);
      notice(id, typed?.code ?? 'send-unconfirmed', typed?.message ?? 'Acceptance was not confirmed. Check saved frames before resending.');
      void poll(id);
    });
    return requestID;
  }, [activeID, announce, client, consume, current, ingest, mutate, notice, onAcceptedInput, poll]);
  const sendBrowserAsk = useCallback((text: string, observedURL: string, conversationId?: string): string | null => {
    const url = observedURL.trim();
    if (url === '') {
      announce?.('assertive', 'Ask requires an observed page URL.');
      return null;
    }
    return send(`${text.trim()}\n\nObserved page URL: ${url}`, { conversationId });
  }, [announce, send]);
  // This callback keeps its binding-era union only until BROW-L08 retires it;
  // ordinary Chat sends above are route-only under SEND-L13.
  const sendBrowserAnswer = useCallback(async (preparation: BrowserAnswerPrimePreparation): Promise<Accepted> => {
    const id = preparation.target.target.conversation_id;
    const item = current.current[id];
    const routeChoice = item?.selectedRouteModel;
    const bindingHold = item === undefined || routeChoice ? null : restoredBindingHold(item, ready?.bindings ?? []);
    if (bindingHold) { notice(id, 'binding-selection-unavailable', bindingHold.message); throw new Error(bindingHold.message); }
    const binding = ready?.bindings.find((candidate) => candidate.model_binding_id === item?.selectedBindingId);
    if (item === undefined || !item.hydrated || item.coordinate.standing_agent_id !== preparation.target.target.standing_agent_id || (routeChoice == null && binding === undefined)) {
      const message = 'Wait for the exact prime conversation and selected model before forwarding the answer.';
      announce?.('assertive', message); throw new Error(message);
    }
    const expectedBinding = binding === undefined ? null : expectedBindingOf(binding);
    if (routeChoice == null && expectedBinding === null) {
      const message = 'The selected model is incomplete. Refresh the model list before sending.';
      announce?.('assertive', message); throw new Error(message);
    }
    const requestID = crypto.randomUUID();
    const admittedScope = scopeOf(item);
    const attempts = browserForwardRequests.current.get(preparation.forward.answer_id) ?? [];
    browserForwardRequests.current.set(preparation.forward.answer_id, [...attempts,
      { requestID, conversationID: id, standingAgentID: item.coordinate.standing_agent_id }]);
    mutate(id, (latest) => mergeControllerFrames({ ...latest,
      localOperations: [...latest.localOperations, { requestId: requestID, operationId: null,
        label: routeChoice?.vendor_model_id ?? binding?.label ?? 'Model', state: 'requested' }] }, []));
    try {
      const target = routeChoice ? { route_model: routeChoice, execution_mode: routeChoice.execution_mode }
        : { model_binding_id: binding!.model_binding_id, execution_mode: binding!.execution_mode, expected_binding: expectedBinding! };
      const { accepted, handle } = await client.send({ input: { blocks: preparation.input.blocks },
        ...target, stream: true, scope: admittedScope, browser_answer_forward: preparation.forward });
      const acceptedOK = accepted.state === 'accepted';
      owners.current.set(accepted.operation_id, { conversationID: id, scope: admittedScope });
      const forwardAttempts = browserForwardRequests.current.get(preparation.forward.answer_id);
      if (forwardAttempts !== undefined) browserForwardRequests.current.set(preparation.forward.answer_id,
        forwardAttempts.map((attempt) => attempt.requestID === requestID ? { ...attempt, operationID: accepted.operation_id } : attempt));
      mutate(id, (latest) => mergeControllerFrames({ ...latest,
        localOperations: latest.localOperations.map((op) => op.requestId !== requestID || (op.operationId !== null && op.operationId !== accepted.operation_id) ? op : {
          ...op, operationId: accepted.operation_id, messageId: accepted.message_id,
          state: acceptedOK ? 'pending' : accepted.state === 'held' ? 'held' : 'failed',
        }) }, []));
      const frame = frameFromEnvelope(accepted.operation_id, accepted);
      if (frame !== null) ingest(id, [frame]);
      if (acceptedOK) {
        onAcceptedInput?.(accepted);
        void consume(id, accepted.operation_id, handle);
      }
      else {
        const remaining = (browserForwardRequests.current.get(preparation.forward.answer_id) ?? []).filter((attempt) => attempt.requestID !== requestID);
        if (remaining.length === 0) browserForwardRequests.current.delete(preparation.forward.answer_id);
        else browserForwardRequests.current.set(preparation.forward.answer_id, remaining);
        const error = typedErrorOf(accepted.error);
        notice(id, error?.code ?? 'send-rejected', error?.message ?? 'The answer forward was rejected.');
      }
      return accepted;
    } catch (error) {
      mutate(id, (latest) => mergeControllerFrames({ ...latest, localOperations: latest.localOperations.map((op) =>
        op.requestId === requestID && op.operationId === null ? { ...op, state: 'interrupted' } : op) }, []));
      const typed = typedErrorOf(error);
      notice(id, typed?.code ?? 'send-unconfirmed', typed?.message ?? 'Answer forwarding was not confirmed. Check saved frames before retrying.');
      void poll(id);
      throw error;
    }
  }, [announce, client, consume, current, ingest, mutate, notice, onAcceptedInput, poll, ready]);
  const reconcileBrowserAnswerPrime = useCallback(async (state: BrowserAnswerPrimeState): Promise<void> => {
    if (state.state !== 'sent' || !state.operation_id) return;
    const operationID = state.operation_id;
    const attempts = browserForwardRequests.current.get(state.answer_id);
    if (attempts === undefined || attempts.length === 0) return;
    const matches = attempts.filter((attempt) => attempt.conversationID === state.destination.conversation_id
      && attempt.standingAgentID === state.destination.standing_agent_id);
    const request = matches.find((attempt) => attempt.operationID === state.operation_id)
      ?? matches.find((attempt) => current.current[attempt.conversationID]?.localOperations.some((operation) => operation.requestId === attempt.requestID));
    const settleUnadmitted = (attempt: typeof attempts[number]) => {
      const item = current.current[attempt.conversationID];
      const local = item?.localOperations.find((operation) => operation.requestId === attempt.requestID);
      if (local === undefined) return;
      if (local.operationId !== null) {
        notice(attempt.conversationID, 'answer-forward-separate-operation', 'A conflicting answer send was already admitted separately; it remains on its original conversation and was not retargeted.');
        return;
      }
      mutate(attempt.conversationID, (latest) => ({ ...latest,
        localOperations: latest.localOperations.filter((operation) => operation.requestId !== attempt.requestID) }));
      notice(attempt.conversationID, 'answer-forward-duplicate', 'An unconfirmed duplicate answer send was not admitted; the durable send remains bound to its original prime conversation.');
    };
    for (const attempt of attempts) if (request === undefined || attempt.requestID !== request.requestID) settleUnadmitted(attempt);
    if (request === undefined) return;
    const item = current.current[request.conversationID];
    const local = item?.localOperations.find((operation) => operation.requestId === request.requestID);
    if (item === undefined || local === undefined || (local.operationId !== null && local.operationId !== state.operation_id)) return;
    const terminal = ['completed', 'failed', 'cancelled', 'held', 'interrupted', 'rejected'].includes(state.operation_state ?? '');
    const operationState = state.operation_state === 'rejected' ? 'failed'
      : ['pending', 'requested', 'queued', 'accepted', 'started', 'running'].includes(state.operation_state ?? '') ? 'pending'
        : terminal ? state.operation_state as 'completed' | 'failed' | 'cancelled' | 'held' | 'interrupted' : 'pending';
    owners.current.set(state.operation_id, { conversationID: request.conversationID,
      scope: scopeForOperation(current.current[request.conversationID] ?? item, state.operation_id) });
    mutate(request.conversationID, (latest) => mergeControllerFrames({ ...latest,
      localOperations: latest.localOperations.map((operation) => operation.requestId !== request.requestID ? operation : {
        ...operation, operationId: operationID, state: operationState,
      }) }, []));
    if (terminal) browserForwardRequests.current.delete(state.answer_id);
    else browserForwardRequests.current.set(state.answer_id, [request]);
    void hydrate(request.conversationID);
    void poll(request.conversationID);
  }, [current, hydrate, mutate, notice, poll]);
  const cancel = useCallback((operationID: string) => {
    const remembered = owners.current.get(operationID);
    let owner = remembered;
    let item = remembered === undefined ? undefined : current.current[remembered.conversationID];
    if (owner === undefined || item === undefined) {
      const matches = Object.values(current.current).filter((candidate) =>
        candidate.attachment !== null
          && scopeForOperation(candidate, operationID) !== undefined
          && candidate.operations.some((operation) => operation.operationId === operationID
            && ['pending', 'cancelling'].includes(operation.state)));
      // An operation must identify one attached controller before a foreign
      // wake can be stopped. Ambiguity is safer than sending to the visible
      // conversation or whichever controller was selected last.
      if (matches.length !== 1) return;
      item = matches[0];
      owner = { conversationID: item.id, scope: scopeForOperation(item, operationID) };
      owners.current.set(operationID, owner);
    }
    if (owner.scope === undefined) return;
    const id = owner.conversationID;
    const targetScope = owner.scope;
    mutate(id, (latest) => {
      const existing = latest.localOperations.some((op) => op.operationId === operationID);
      const localOperations = existing
        ? latest.localOperations.map((op) => op.operationId === operationID ? { ...op, state: 'cancelling' as const } : op)
        : [...latest.localOperations, { requestId: operationID, operationId: operationID, label: 'Retained operation', state: 'cancelling' as const }];
      return mergeControllerFrames({ ...latest, localOperations }, []);
    });
    void client.cancel(operationID, targetScope).then(() => poll(id)).catch((error) => {
      notice(id, 'cancel-unconfirmed', typedErrorOf(error)?.message ?? 'Cancellation was not confirmed; inspect the retained operation.');
      void poll(id);
    });
  }, [client, current, mutate, notice, poll]);
  return { send, sendBrowserAsk, sendBrowserAnswer, reconcileBrowserAnswerPrime, cancel };
}

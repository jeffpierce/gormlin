import { useEffect, useRef, useState, type ReactNode } from 'react';
import type { HostClient } from '../bridge/client';
import type { ContextStatusReply } from '../bridge/generated/contextStatus.gen';
import type { ConversationController } from './conversationControllerState';
import { contextStatusCause, useContextStatusRead } from './useContextStatusRead';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import './ContextStatusPanel.css';

interface Props {
  readonly client: HostClient; readonly conversation: ConversationController | null;
  readonly onSendIntent: (text: string) => string | null;
  readonly onOpenConversation: (id: string, activate?: () => boolean) => Promise<void>;
  readonly nativeToolRefresh?: ReactNode;
}

type Navigation = { readonly commandID: string; readonly successorID: string; readonly opening: boolean; readonly offerRetry: boolean; readonly cause: string };
type ContextAction = { readonly actionNote: string; readonly navigation?: Navigation;
  readonly pendingAction: { readonly itemID: string; readonly mode: 'handoff' | 'summarize'; readonly baseline: string | null; readonly baselineReady: boolean } | null };

function statusText(value: ContextStatusReply | null): string {
  const predecessor = value?.predecessor_rollover;
  const rollover = value?.rollover;
  // The host records a cause on a started or handoff_ready rollover that could not go on; it never sets phase
  // 'failed' today. Show the cause, or the tab says 'being prepared' forever.
  if (rollover && rollover.phase !== 'committed' && rollover.cause) return `Handoff could not finish: ${rollover.cause}`;
  if (rollover?.phase === 'started') return 'Handoff requested. The agent is finishing its closeout.';
  if (rollover?.phase === 'handoff_ready') return 'Closeout saved. This chat continues from the handoff in a moment.';
  if (rollover?.phase === 'committed') return 'Handoff complete. The successor conversation is ready.';
  if (rollover?.phase === 'failed') return `Handoff could not finish${rollover.cause ? `: ${rollover.cause}` : '.'}`;
  if (value?.native_checkpoint && (!value.checkpoint || value.native_checkpoint.observed_at > value.checkpoint.created_at)) return 'The provider confirmed native context compaction. Token occupancy refreshes with the next provider usage observation.';
  if (value?.checkpoint) {
    const cp = value.checkpoint;
    if (cp.compatibility === 'unusable') return 'The saved checkpoint format cannot be used. An older eligible summary or retained history is needed.';
    const legacy = cp.compatibility === 'legacy_narrative' ? 'Legacy summary: its narrative can be used when eligible. ' : '';
    return `${legacy}Saved checkpoint covers generation ${cp.covered_generation} and working sequence ${cp.covered_working_sequence}; historical estimated input ${cp.estimated_tokens_before.toLocaleString()} → ${cp.estimated_tokens_after.toLocaleString()} tokens.`;
  }
  if (predecessor?.phase === 'committed') return `Continued from conversation ${predecessor.predecessor.conversation_id}; the saved handoff was loaded.`;
  return 'No saved context checkpoint is recorded for this conversation.';
}

function checkpointIdentity(value: ContextStatusReply | null): string | null {
  return value?.native_checkpoint?.id ?? value?.checkpoint?.id ?? null;
}

export function useContextStatusPanel({ client, conversation, onSendIntent, onOpenConversation, nativeToolRefresh }: Props) {
  const [actions, setActions] = useState<Record<string, ContextAction>>({});
  const [busy, setBusy] = useState(false);
  const followed = useRef(new Set<string>());
  const opening = useRef(new Map<string, string>());
  const alive = useRef(true);
  const conversationID = conversation?.id ?? '';
  const currentAction: ContextAction = actions[conversationID] ?? { actionNote: '', pendingAction: null };
  const { actionNote, pendingAction, navigation } = currentAction;
  const updateAction = (id: string, update: Partial<typeof currentAction>) => setActions((previous) => ({
    ...previous, [id]: { ...(previous[id] ?? { actionNote: '', pendingAction: null }), ...update },
  }));
  const attachment = conversation?.attachment ?? null;
  const target = attachment && conversation ? {
    attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision,
    conversation_id: conversation.id,
  } : null;

  const selectionKey = JSON.stringify(target);
  const selection = useRef({ key: selectionKey, revision: 0 });
  if (selection.current.key !== selectionKey) selection.current = { key: selectionKey, revision: selection.current.revision + 1 };

  const read = useContextStatusRead(client, target);
  const displayStatus = read.status;
  const status = read.error ? null : displayStatus;
  const loaded = read.loaded && !read.error;

  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  useEffect(() => {
    if (read.error) reportActiveUIEvent({ level: 'warn', event: 'usage.context_status.read_failed', surface: 'shell', cause: read.error, fields: { last_status_shown: read.loaded } });
  }, [read.error]);

  const openSuccessor = (origin: string, commandID: string, successorID: string, offerRetry = false) => {
    const key = JSON.stringify([origin, commandID, successorID]);
    if (opening.current.has(origin)) return;
    opening.current.set(origin, key);
    followed.current.add(key);
    updateAction(origin, { navigation: { commandID, successorID, opening: true, offerRetry, cause: '' } });
    const initiatingSelection = selection.current;
    const mayActivate = () => alive.current && initiatingSelection.key !== 'null'
      && selection.current === initiatingSelection;
    void Promise.resolve().then(() => onOpenConversation(successorID, mayActivate)).then(() => {
      if (opening.current.get(origin) === key) opening.current.delete(origin);
      if (alive.current) updateAction(origin, { navigation: undefined });
    }).catch((reason: unknown) => {
      if (opening.current.get(origin) === key) opening.current.delete(origin);
      if (!alive.current) return;
      const cause = contextStatusCause(reason, 'The conversation could not be opened.');
      updateAction(origin, { navigation: { commandID, successorID, opening: false, offerRetry: true, cause } });
      void client.uiEvent({ level: 'warn', event: 'context_status.successor_open_failed', surface: 'chat',
        conversation_id: origin, cause: 'successor_open_failed', fields: { command_id: commandID,
          successor_conversation_id: successorID, effect: 'navigation_not_confirmed' } }).catch(() => undefined);
    });
  };

  const openRelated = (origin: string, destination: string) => {
    void Promise.resolve().then(() => onOpenConversation(destination)).then(() => {
      if (!alive.current) return;
      setActions((previous) => {
        const action = previous[origin];
        return action?.actionNote.startsWith('Could not open the conversation: ')
          ? { ...previous, [origin]: { ...action, actionNote: '' } } : previous;
      });
    }).catch((reason: unknown) => {
      if (!alive.current) return;
      updateAction(origin, { actionNote: `Could not open the conversation: ${contextStatusCause(reason, 'Try again.')}` });
      void client.uiEvent({ level: 'warn', event: 'context_status.related_open_failed', surface: 'chat',
        conversation_id: origin, cause: 'conversation_open_failed', fields: { target_conversation_id: destination,
          effect: 'navigation_not_confirmed' } }).catch(() => undefined);
    });
  };

  useEffect(() => {
    const rollover = status?.rollover;
    if (rollover?.phase !== 'committed' || !rollover.successor || !conversationID) return;
    const successorID = rollover.successor.conversation_id;
    const key = JSON.stringify([conversationID, rollover.command_id, successorID]);
    if (followed.current.has(key)) return;
    openSuccessor(conversationID, rollover.command_id, successorID);
  }, [onOpenConversation, status, conversationID, navigation?.opening]);

  useEffect(() => {
    if (!pendingAction || conversation === null || conversation.id !== target?.conversation_id) return;
    const item = conversation.inbox.find((candidate) => candidate.item_id === pendingAction.itemID);
    if (item?.state === 'failed') {
      updateAction(conversation.id, { actionNote: `The context request failed${item.cause ? `: ${item.cause}` : '.'}`, pendingAction: null }); return;
    }
    const checkpointID = checkpointIdentity(status);
    if (pendingAction.mode === 'summarize' && pendingAction.baselineReady && checkpointID !== null && checkpointID !== pendingAction.baseline) {
      updateAction(conversation.id, { actionNote: 'Context summary saved. The checkpoint metadata above shows the covered conversation and token estimate.', pendingAction: null }); return;
    }
    // A chat's handoff finishes in place: its rollover is gone and its new starting point is a checkpoint.
    if (pendingAction.mode === 'handoff' && !status?.rollover && pendingAction.baselineReady && checkpointID !== null && checkpointID !== pendingAction.baseline) {
      updateAction(conversation.id, { actionNote: 'Handoff saved. This chat continues from it.', pendingAction: null }); return;
    }
    if (pendingAction.mode === 'handoff' && status?.rollover) {
      updateAction(conversation.id, { actionNote: statusText(status),
        ...(['committed', 'failed'].includes(status.rollover.phase) ? { pendingAction: null } : {}) });
      return;
    }
    if (item?.state === 'delivered' && item.operation_id) {
      const operation = conversation.operations.find((candidate) => candidate.operationId === item.operation_id);
      if (operation && ['completed', 'cancelled', 'failed', 'held', 'interrupted'].includes(operation.state)) {
        updateAction(conversation.id, { actionNote: 'The context request finished. Saved context status above refreshes automatically; any failure remains in this conversation.', pendingAction: null });
      }
    }
  }, [conversation, pendingAction, status, target?.conversation_id]);

  const send = (intent: string, label: string) => {
    if (!conversation?.attachment || !conversation.hydrated || busy) return;
    const id = conversation.id;
    setBusy(true); updateAction(id, { actionNote: '' });
    try {
      const itemID = onSendIntent(intent);
      if (itemID) updateAction(id, { pendingAction: { itemID, mode: intent === '/compact' ? 'handoff' : 'summarize',
        baseline: checkpointIdentity(status), baselineReady: loaded } });
      updateAction(id, { actionNote: itemID ? `${label} was added to the conversation inbox. Delivery status appears with its queued message.`
        : 'The conversation did not accept the request. Check the model and connection, then try again.' });
    } catch (reason) {
      updateAction(id, { actionNote: reason instanceof Error ? reason.message : 'The request could not be added to the conversation inbox.' });
    } finally { setBusy(false); }
  };

  const checkpoint = displayStatus?.checkpoint;
  const nativeCheckpoint = displayStatus?.native_checkpoint;
  const rollover = displayStatus?.rollover;
  const predecessorRollover = displayStatus?.predecessor_rollover;
  return (
    <section className="contextStatus" aria-labelledby="usage-context-heading">
      <h3 id="usage-context-heading">Context</h3>
      <div className="contextStatus__body">
        {!conversation?.attachment ? <p role="status" className="contextStatus__notice">Open this conversation in Chat to read its context status.</p>
          : read.loaded ? <p role="status" className="contextStatus__notice">{statusText(displayStatus)}</p>
            : !read.error && <p role="status" className="contextStatus__notice">Loading saved context status…</p>}
        {/* A failed read keeps the last status and goes to the diagnostics log; it is not drawn, and there is no Retry for it. */}
        {checkpoint && <p className="contextStatus__meta">Saved {new Date(checkpoint.created_at).toLocaleString()} · checkpoint {checkpoint.id}</p>}
        {nativeCheckpoint && <p className="contextStatus__meta">Provider confirmation {new Date(nativeCheckpoint.observed_at).toLocaleString()} · checkpoint {nativeCheckpoint.id}</p>}
        {predecessorRollover?.phase === 'committed' && <div className="contextStatus__links">
          <span>Continued from conversation {predecessorRollover.predecessor.conversation_id}; the saved handoff was loaded.</span>
          <button type="button" className="target-size" onClick={() => openRelated(conversationID, predecessorRollover.predecessor.conversation_id)}>Open predecessor</button>
        </div>}
        {rollover && <p className="contextStatus__meta">Handoff {rollover.command_id} · {rollover.phase}</p>}
        {rollover && rollover.phase !== 'committed' && rollover.cause && <p className="contextStatus__cause">Cause: {rollover.cause}</p>}
        {rollover?.phase === 'committed' && rollover.successor && <div className="contextStatus__links">
          <span>Handoff begins in conversation {rollover.predecessor.conversation_id}.</span>
          <button type="button" className="target-size" onClick={() => openRelated(conversationID, rollover.predecessor.conversation_id)}>Open previous conversation</button>
          <button type="button" className="target-size" aria-disabled={opening.current.has(conversationID)}
            onClick={() => openSuccessor(conversationID, rollover.command_id, rollover.successor!.conversation_id, true)}>Open successor</button>
        </div>}
        {navigation && <div className="contextStatus__links">
          <p role="status" className="contextStatus__notice">{navigation.opening ? 'Opening the successor conversation…'
            : `Handoff completed, but successor ${navigation.successorID} could not be opened: ${navigation.cause}`}</p>
          {navigation.offerRetry && <button type="button" className="target-size" aria-disabled={navigation.opening}
            onClick={() => openSuccessor(conversationID, navigation.commandID, navigation.successorID, true)}>Retry opening successor</button>}
        </div>}
        <div className="contextStatus__actions" aria-label="Context compaction choices">
          <button type="button" className="target-size" disabled={!conversation?.attachment || !conversation.hydrated || busy || pendingAction !== null}
            onClick={() => send('/compact', 'Hand off and continue')}>Hand off and continue in this chat <span>(preferred)</span></button>
          <button type="button" className="target-size" disabled={!conversation?.attachment || !conversation.hydrated || busy || pendingAction !== null}
            onClick={() => send('/compact summarize', 'Summarize context')}>Summarize context</button>
        </div>
        {nativeToolRefresh}
        {actionNote && <p role="status" className="contextStatus__notice">{actionNote}</p>}
      </div>
    </section>
  );
}

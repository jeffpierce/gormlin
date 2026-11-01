import { useEffect, useRef, useState, type ReactNode } from 'react';
import type { HostClient } from '../bridge/client';
import type { ContextStatusReply } from '../bridge/contextStatusWire';
import type { ConversationController } from './conversationControllerState';
import './ContextStatusPanel.css';

interface Props {
  readonly client: HostClient; readonly conversation: ConversationController | null;
  readonly onSendIntent: (text: string) => string | null;
  readonly onOpenConversation: (id: string) => Promise<void>;
  readonly nativeToolRefresh?: ReactNode;
}

function statusText(value: ContextStatusReply | null): string {
  const predecessor = value?.predecessor_rollover;
  const rollover = value?.rollover;
  if (rollover?.phase === 'started') return 'Handoff requested. The current conversation is finishing its closeout.';
  if (rollover?.phase === 'handoff_ready') return 'Closeout saved. The successor conversation is being prepared.';
  if (rollover?.phase === 'committed') return 'Handoff complete. The successor conversation is ready.';
  if (rollover?.phase === 'failed') return `Handoff could not finish${rollover.cause ? `: ${rollover.cause}` : '.'}`;
  if (value?.native_checkpoint && (!value.checkpoint || value.native_checkpoint.observed_at > value.checkpoint.created_at)) return 'The provider confirmed native context compaction. Token occupancy refreshes with the next provider usage observation.';
  if (value?.checkpoint) return `Checkpoint covers generation ${value.checkpoint.covered_generation} and working sequence ${value.checkpoint.covered_working_sequence}; estimated input ${value.checkpoint.estimated_tokens_before.toLocaleString()} → ${value.checkpoint.estimated_tokens_after.toLocaleString()} tokens.`;
  if (predecessor?.phase === 'committed') return `Continued from conversation ${predecessor.predecessor.conversation_id}; the saved handoff was loaded.`;
  return 'No saved context checkpoint is recorded for this conversation.';
}

function checkpointIdentity(value: ContextStatusReply | null): string | null {
  return value?.native_checkpoint?.id ?? value?.checkpoint?.id ?? null;
}

export function useContextStatusPanel({ client, conversation, onSendIntent, onOpenConversation, nativeToolRefresh }: Props) {
  const [statusSnapshot, setStatusSnapshot] = useState<{ readonly conversationID: string; readonly status: ContextStatusReply | null; readonly error: string; readonly loaded: boolean }>();
  const [actions, setActions] = useState<Record<string, { readonly actionNote: string; readonly pendingAction: { readonly itemID: string; readonly mode: 'handoff' | 'summarize'; readonly baseline: string | null; readonly baselineReady: boolean } | null }>>({});
  const [busy, setBusy] = useState(false);
  const followed = useRef(new Set<string>());
  const conversationID = conversation?.id ?? '';
  const currentAction = actions[conversationID] ?? { actionNote: '', pendingAction: null };
  const statusMatches = statusSnapshot?.conversationID === conversationID;
  const status = statusMatches ? statusSnapshot.status : null;
  const error = statusMatches ? statusSnapshot.error : '';
  const loaded = statusMatches && statusSnapshot.loaded;
  const { actionNote, pendingAction } = currentAction;
  const updateAction = (id: string, update: Partial<typeof currentAction>) => setActions((previous) => ({
    ...previous, [id]: { ...(previous[id] ?? { actionNote: '', pendingAction: null }), ...update },
  }));
  const attachment = conversation?.attachment ?? null;
  const target = attachment && conversation ? {
    attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision,
    conversation_id: conversation.id,
  } : null;

  useEffect(() => {
    if (target === null) return;
    let disposed = false; let inFlight = false;
    const refresh = () => {
      if (inFlight || disposed) return;
      inFlight = true;
      void client.readContextStatus(target).then((reply) => {
        if (!disposed) setStatusSnapshot({ conversationID: target.conversation_id, status: reply, error: '', loaded: true });
      }).catch((reason: unknown) => {
        if (!disposed) setStatusSnapshot({ conversationID: target.conversation_id, status: null,
          error: reason instanceof Error ? reason.message : 'Context status could not be read.', loaded: true });
      }).finally(() => { inFlight = false; });
    };
    refresh(); const timer = setInterval(refresh, 5000);
    return () => { disposed = true; clearInterval(timer); };
  }, [client, target?.attachment_id, target?.attachment_revision, target?.conversation_id]);

  useEffect(() => {
    const rollover = status?.rollover;
    if (rollover?.phase !== 'committed' || !rollover.successor || followed.current.has(rollover.command_id)) return;
    followed.current.add(rollover.command_id);
    void onOpenConversation(rollover.successor.conversation_id).catch(() => {
      updateAction(rollover.successor!.conversation_id, { actionNote: 'Handoff completed, but the successor did not open automatically. Use Open successor to continue.' });
    });
  }, [onOpenConversation, status]);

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

  const checkpoint = status?.checkpoint;
  const nativeCheckpoint = status?.native_checkpoint;
  const rollover = status?.rollover;
  const predecessorRollover = status?.predecessor_rollover;
  return (
    <section className="contextStatus" aria-labelledby="usage-context-heading">
      <h3 id="usage-context-heading">Context</h3>
      <div className="contextStatus__body">
        {error ? <p role="status" className="contextStatus__notice">Status unavailable: {error}</p>
          : !conversation?.attachment ? <p role="status" className="contextStatus__notice">Open this conversation in Chat to read its context status.</p>
            : <p role="status" className="contextStatus__notice">{loaded ? statusText(status) : 'Loading saved context status…'}</p>}
        {checkpoint && <p className="contextStatus__meta">Saved {new Date(checkpoint.created_at).toLocaleString()} · checkpoint {checkpoint.id}</p>}
        {nativeCheckpoint && <p className="contextStatus__meta">Provider confirmation {new Date(nativeCheckpoint.observed_at).toLocaleString()} · checkpoint {nativeCheckpoint.id}</p>}
        {predecessorRollover?.phase === 'committed' && <div className="contextStatus__links">
          <span>Continued from conversation {predecessorRollover.predecessor.conversation_id}; the saved handoff was loaded.</span>
          <button type="button" className="target-size" onClick={() => void onOpenConversation(predecessorRollover.predecessor.conversation_id)}>Open predecessor</button>
        </div>}
        {rollover && <p className="contextStatus__meta">Handoff {rollover.command_id} · {rollover.phase}</p>}
        {rollover?.phase === 'failed' && rollover.cause && <p className="contextStatus__cause">Cause: {rollover.cause}</p>}
        {rollover?.phase === 'committed' && rollover.successor && <div className="contextStatus__links">
          <span>Handoff begins in conversation {rollover.predecessor.conversation_id}.</span>
          <button type="button" className="target-size" onClick={() => void onOpenConversation(rollover.predecessor.conversation_id)}>Open previous conversation</button>
          <button type="button" className="target-size" onClick={() => void onOpenConversation(rollover.successor!.conversation_id)}>Open successor</button>
        </div>}
        <div className="contextStatus__actions" aria-label="Context compaction choices">
          <button type="button" className="target-size" disabled={!conversation?.attachment || !conversation.hydrated || busy || pendingAction !== null}
            onClick={() => send('/compact', 'Fresh conversation with handoff')}>Fresh conversation with handoff <span>(preferred)</span></button>
          <button type="button" className="target-size" disabled={!conversation?.attachment || !conversation.hydrated || busy || pendingAction !== null}
            onClick={() => send('/compact summarize', 'Summarize context')}>Summarize context</button>
        </div>
        {nativeToolRefresh}
        {actionNote && <p role="status" className="contextStatus__notice">{actionNote}</p>}
      </div>
    </section>
  );
}

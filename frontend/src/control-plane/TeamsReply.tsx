import { CodedMessage } from '../shell/CodedMessage';
import { useState } from 'react';
import type { TeamsDelivery } from '../bridge/teamsClient';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { TeamsAvatar } from './TeamsAvatar';
import { teamsTime } from './teamsTime';

const replyState = (delivery: TeamsDelivery) => delivery.execution_outcome === 'cancelled' ? 'cancelled' : delivery.execution_outcome === 'failed' ? 'failed' : delivery.execution_outcome === 'held' ? 'holding' : delivery.execution_outcome === 'interrupted' ? 'interrupted' : 'completed';

interface ReplyProps { readonly delivery: TeamsDelivery; readonly agentName: string }
// A zero Go time ("0001-...") means the result timestamp was not retained.
const retainedTime = (value: string): string | null => !value || value.startsWith('0001-') ? null : teamsTime(value);

export function TeamsReply({ delivery, agentName }: ReplyProps) {
  const reply = delivery.reply;
  if (!reply?.response) return null;
  const stamp = retainedTime(reply.observed_at);
  const blocks = reply.response.blocks;
  return <section className="teamsStream__reply" aria-label={`Reply from ${agentName}`}
    data-context-menu-message-id={delivery.delivery_id}
    data-context-menu-markdown={blocks.filter((block) => block.type === 'text' && block.text).map((block) => block.text).join('\n\n')}
    data-context-menu-failed="false">
    <header><TeamsAvatar name={agentName} identity={delivery.target_agent_id} size="sm" /><strong>{agentName}</strong>{stamp && <time dateTime={reply.observed_at} title={reply.observed_at}>{stamp}</time>}{replyState(delivery) !== 'completed' && <StatusIndicator state={stateFor(replyState(delivery))} />}</header>
    <div data-context-menu-message-content="">{blocks.filter((b) => b.type === 'text' && b.text).map((b, i) => <p key={i}>{b.text}</p>)}</div>
    {blocks.some((b) => b.type !== 'text' && b.type !== 'reasoning') && <p>This reply also contains non-text output. Open its conversation to inspect it.</p>}
  </section>;
}

export function TeamsReplyDetails({ delivery, agentName, onOpenConversation }: ReplyProps & {
  readonly onOpenConversation: (id: string) => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const reply = delivery.reply;
  if (!reply?.response) return null;
  const blocks = reply.response.blocks;
  const reasoning = blocks.filter((b) => b.type === 'reasoning' && b.text);
  const open = async () => {
    setBusy(true); setError(null);
    try { await onOpenConversation(reply.conversation_id); }
    catch (e) { setError(e instanceof Error ? e.message : 'The source conversation could not be opened.'); }
    finally { setBusy(false); }
  };
  return <div aria-label={`Reply details for ${agentName}`}>
    {!retainedTime(reply.observed_at) && <p>This reply's result timestamp was not retained.</p>}
    {reasoning.length > 0 && <details><summary>Reasoning</summary>{reasoning.map((b, i) => <p key={i}>{b.text}</p>)}</details>}
    <button type="button" className="teamsStream__openReply target-size" disabled={busy} onClick={() => void open()}>Open source conversation</button>
    {error && <p role="alert"><CodedMessage text={error} /></p>}
  </div>;
}

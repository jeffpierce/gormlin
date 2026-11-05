import { useEffect, useState } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { TranscriptRow } from './TranscriptRow';
import { TranscriptMarkdown } from './TranscriptMarkdown';
import { stateFor } from '../state-vocab';
import type { InboxChildResult, Outcome } from '../bridge/generated/conversationInbox.gen';
import { decodeChildResult, reportUndecodableChildResult } from './childResultDeclaration';
import './ChildResultInput.css';

export interface ChildResultOpenRequest { readonly resultId: string; readonly parentConversationId: string; readonly parentMessageId: string }

export interface ChildResultCardProps {
  /** The host's declaration: InboxItem.child_result, or a control link's inbox_child_result. */
  readonly declaration: unknown;
  readonly itemID: string;
  /** The item's own text, shown (collapsed) only when the declaration cannot be drawn. */
  readonly rawText: string;
  readonly onOpen?: (request: ChildResultOpenRequest) => void;
  readonly parentConversationId?: string;
  readonly parentMessageId?: string;
  readonly onOpenLink?: (url: string) => void;
}

function statusFor(outcome: Outcome) {
  if (outcome === 'completed') return stateFor('completed');
  if (outcome === 'failed') return stateFor('failed');
  if (outcome === 'cancelled') return stateFor('cancelled');
  if (outcome === 'held') return stateFor('holding');
  return stateFor('interrupted');
}

const oneLine = (text: string): string => text.replace(/\s+/g, ' ').trim();

/** An inbox item the host declared a child result, drawn from that declaration
 * only. A declaration that does not decode says so visibly and keeps the raw
 * text one click away; it never falls back silently. */
export function ChildResultCard({ declaration, itemID, rawText, ...open }: ChildResultCardProps) {
  const decoded = decodeChildResult(declaration);
  const cause = decoded.ok ? undefined : decoded.cause;
  const resultID = decoded.ok ? decoded.card.result_id : decoded.resultID;
  useEffect(() => { if (cause !== undefined) reportUndecodableChildResult(itemID, { cause, resultID }); }, [itemID, cause, resultID]);
  if (!decoded.ok) return <div className="childResultCard__undecodable" role="note" data-inbox-item={itemID}>
    <p>Child result could not be shown: {decoded.cause}</p>
    <details><summary className="toolCallRow__resultDetailsSummary">Raw text</summary><pre className="childResultCard__raw">{rawText}</pre></details>
  </div>;
  return <WorkerResultRow card={decoded.card} {...open} />;
}

/* Drawn by THE transcript row (TranscriptRow.tsx), like tool calls and
 * thinking: one row, chevron in the same place, details in the same panel.
 * The card starts expanded so the child's reply, or the host's account of
 * why there is none, is never hidden by default. */
function WorkerResultRow({ card, onOpen, parentConversationId, parentMessageId, onOpenLink }: Omit<ChildResultCardProps, 'declaration' | 'itemID' | 'rawText'> & { readonly card: InboxChildResult }) {
  const status = statusFor(card.outcome);
  const word: string = status.word;
  const reply = card.final_text ?? '';
  const hasReply = reply.trim() !== '';
  const note = card.final_text_note ?? (hasReply ? '' : 'The child returned no final text.');
  const [expanded, setExpanded] = useState(true);
  const title = card.title ?? '';
  const summary = expanded ? title : [title, oneLine(hasReply ? reply : note)].filter((part) => part !== '').join(': ');
  const calls = `${card.tool_calls} tool call${card.tool_calls === 1 ? '' : 's'}`;
  return <TranscriptRow kind="worker" stateKind={status.kind} contextMenuMessageId={card.result_id}
    contextMenuMarkdown={hasReply ? reply : note} contextMenuFailed={false} glyph={<StatusIndicator state={status} showWord={false} />}
    name={card.agent} summary={summary} stateWord={word} stateColor={status.textColorToken}
    ariaLabel={`Child result from ${card.agent}${title ? `, ${title}` : ''}, ${word}${expanded ? '' : `: ${oneLine(hasReply ? reply : note)}`}`}
    expanded={expanded} onToggle={() => setExpanded((value) => !value)}>
    <div className="gormlinTranscript__workerReply" data-context-menu-message-content="">
      {hasReply && <TranscriptMarkdown text={reply} onOpenLink={onOpenLink} />}
      {note !== '' && <p className="childResultCard__note">{note}</p>}
      <p className="childResultCard__meta">{calls}</p>
    </div>
    {onOpen && parentConversationId && parentMessageId ? <button type="button" className="toolCallRow__action" onClick={() => onOpen({ resultId: card.result_id, parentConversationId, parentMessageId })}>Open child conversation</button> : null}
    <details className="toolCallRow__resultDetails"><summary className="toolCallRow__resultDetailsSummary">Technical details</summary>
      <dl className="toolCallRow__resultDetailsBody">
        <dt>Outcome</dt><dd>{card.outcome}</dd>
        <dt>Agent</dt><dd>{card.agent}</dd>
        <dt>Result</dt><dd>{card.result_id}</dd>
      </dl>
    </details>
  </TranscriptRow>;
}

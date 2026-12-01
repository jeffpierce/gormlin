import { useEffect } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { TranscriptRow } from './TranscriptRow';
import { TranscriptInboxImages } from './TranscriptInboxImages';
import { TranscriptMarkdown } from './TranscriptMarkdown';
import { stateFor } from '../state-vocab';
import type { Outcome } from '../bridge/generated/childResult.gen';
import { decodeChildResult, reportUndecodableChildResult, type ChildResultFacts } from './childResultDeclaration';
import { useChildResultLabel } from './childResultLabels';
import './ChildResultInput.css';
import { useTranscriptRowValue } from './TranscriptRowState';

export interface ChildResultOpenRequest { readonly resultId: string; readonly parentConversationId: string; readonly parentMessageId: string }

interface OpenProps {
  readonly onOpen?: (request: ChildResultOpenRequest) => void;
  readonly parentConversationId?: string;
  readonly parentMessageId?: string;
}

export interface ChildResultCardProps extends OpenProps {
  /** The host's declaration: InboxItem.child_result, or a control link's inbox_child_result. */
  readonly declaration: unknown;
  readonly itemID: string;
  /** The item's own Content text: decoded as the declared kind, and shown raw only when it cannot be. */
  readonly content: string;
  readonly onOpenLink?: (url: string) => void;
  readonly rowStateKey: string;
}

function statusFor(outcome: Outcome) {
  if (outcome === 'completed') return stateFor('completed');
  if (outcome === 'failed') return stateFor('failed');
  if (outcome === 'cancelled') return stateFor('cancelled');
  if (outcome === 'held') return stateFor('holding');
  return stateFor('interrupted');
}

const oneLine = (text: string): string => text.replace(/\s+/g, ' ').trim();

function OpenChild({ resultID, onOpen, parentConversationId, parentMessageId }: OpenProps & { readonly resultID?: string }) {
  return onOpen && resultID && parentConversationId && parentMessageId
    ? <button type="button" className="childResultCard__open" onClick={() => onOpen({ resultId: resultID, parentConversationId, parentMessageId })}>Open child conversation</button> : null;
}

/** An inbox item the host declared a child result, drawn from its own Content
 * decoded as that kind. Content that does not decode says so visibly and keeps
 * the raw text one click away; it never falls back silently. */
export function ChildResultCard({ declaration, itemID, content, onOpenLink, rowStateKey, ...open }: ChildResultCardProps) {
  const [rawOpen, setRawOpen] = useTranscriptRowValue(rowStateKey, 'child.rawOpen', false);
  const decoded = decodeChildResult(declaration, content);
  const cause = decoded.ok ? undefined : decoded.cause;
  const resultID = decoded.ok ? decoded.facts.resultID : decoded.resultID;
  useEffect(() => { if (cause !== undefined) reportUndecodableChildResult(itemID, { cause, resultID }); }, [itemID, cause, resultID]);
  if (!decoded.ok) return <div className="childResultCard__undecodable" role="note" data-inbox-item={itemID}>
    <p>Child result could not be shown: {decoded.cause}</p>
    <details open={rawOpen}><summary className="toolCallRow__resultDetailsSummary" onClick={(event) => { event.preventDefault(); setRawOpen((value) => !value); }}>Raw text</summary><pre className="childResultCard__raw">{content}</pre></details>
    <OpenChild resultID={resultID} {...open} />
  </div>;
  return <WorkerResultRow facts={decoded.facts} onOpenLink={onOpenLink} rowStateKey={rowStateKey} {...open} />;
}

/* Drawn by THE transcript row (TranscriptRow.tsx), like tool calls and
 * thinking: one row, chevron in the same place, details in the same panel.
 * A worker's result delivered to the agent is the agent's input, not the
 * person's conversation: it starts as ONE line (task title: first line of the
 * reply, or the host's note when there is none) and opens on request. */
function WorkerResultRow({ facts, onOpenLink, rowStateKey, parentConversationId, ...open }: OpenProps & { readonly facts: ChildResultFacts; readonly onOpenLink?: (url: string) => void; readonly rowStateKey: string }) {
  const { label } = useChildResultLabel(facts.resultID);
  const status = statusFor(facts.outcome);
  const word: string = facts.admissionDecision?.label ?? status.word;
  const hasReply = facts.finalText.trim() !== '';
  const note = facts.admissionDecision?.reason ?? (facts.note || (hasReply ? '' : 'The child returned no final text.'));
  const [expanded, setExpanded] = useTranscriptRowValue(rowStateKey, 'worker.expanded', false);
  const [technicalOpen, setTechnicalOpen] = useTranscriptRowValue(rowStateKey, 'worker.technicalOpen', false);
  const agent = label?.agent || facts.agentID || 'child';
  const title = label?.title ?? '';
  const summary = expanded ? title : [title, oneLine(hasReply ? facts.finalText : note)].filter((part) => part !== '').join(': ');
  const calls = `${facts.toolCalls} tool call${facts.toolCalls === 1 ? '' : 's'}`;
  const quiet = facts.quietTurns;
  return <><TranscriptRow kind="worker" stateKind={status.kind} contextMenuMessageId={facts.resultID}
    contextMenuMarkdown={hasReply ? facts.finalText : note} contextMenuFailed={false} glyph={<StatusIndicator state={status} showWord={false} />}
    name={agent} summary={summary} stateWord={word} stateColor={status.textColorToken}
    ariaLabel={`Child result from ${agent}${title ? `, ${title}` : ''}, ${word}${facts.admissionDecision || !expanded ? `: ${oneLine(hasReply ? facts.finalText : note)}` : ''}`}
    expanded={expanded} onToggle={() => setExpanded((value) => !value)}>
    <div className="gormlinTranscript__workerReply" data-context-menu-message-content="">
      {hasReply && <TranscriptMarkdown text={facts.finalText} onOpenLink={onOpenLink} />}
      {note !== '' && <p className="childResultCard__note">{note}</p>}
      {facts.admissionDecision
        ? <p className="childResultCard__meta">This records one dispatch decision; the child's later state may differ.</p>
        : <p className="childResultCard__meta">{calls}</p>}
      {quiet > 0 ? <p className="childResultCard__meta">{quiet === 1 ? '1 earlier turn' : `${quiet} earlier turns`} ended with no text while this child's own work ran; recorded without waking this conversation.</p> : null}
    </div>
    <OpenChild resultID={facts.resultID} parentConversationId={parentConversationId} {...open} />
    <details className="toolCallRow__resultDetails" open={technicalOpen}><summary className="toolCallRow__resultDetailsSummary" onClick={(event) => { event.preventDefault(); setTechnicalOpen((value) => !value); }}>Technical details</summary>
      <dl className="toolCallRow__resultDetailsBody">
        <dt>{facts.admissionDecision ? 'Dispatch outcome' : 'Outcome'}</dt><dd>{facts.outcome}</dd>
        <dt>Agent</dt><dd>{facts.agentID}</dd>
        <dt>Result</dt><dd>{facts.resultID}</dd>
        {quiet > 0 ? <><dt>Quiet turns folded</dt><dd>{quiet}</dd></> : null}
      </dl>
    </details>
  </TranscriptRow>
  <TranscriptInboxImages images={facts.images} rowStateKey={rowStateKey} conversationId={parentConversationId} source="child_result" />
  </>;
}

import { CodedMessage } from '../shell/CodedMessage';
import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationCoordinate, DAGResultRef } from '../bridge/generated/dag.gen';
import { controlPlaneError } from './useControlPlane';
import { useChildResultText } from './useChildResultText';
import { GeneratedImageView } from '../shell/GeneratedImageView';
import { VerifiedImageView } from '../shell/VerifiedImageView';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { indicator } from './DAGJobsShared';

function initials(name: string): string {
  const words = name.trim().split(/\s+/);
  return (words.length > 1 ? `${words[0][0] ?? ''}${words[words.length - 1][0] ?? ''}` : name.slice(0, 2)).toLocaleUpperCase();
}

/** Prose is loaded explicitly from its source authority, never from event text. */
export function ChildResultProse({ client, result, child, agentName, title, onOpenConversation }: {
  client: HostClient; result: DAGResultRef; child: ConversationCoordinate; agentName: string; title: string;
  onOpenConversation: (id: string) => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const read = useChildResultText(client, { result, child, includeRun: true }, open);
  const content = read.phase === 'ready' ? read.texts : undefined;
  const loading = read.phase === 'queued' || read.phase === 'reading';
  const outcome = indicator(result.outcome);
  return <article className="childResultProse" data-context-menu-message-id={result.result_id}
    data-context-menu-markdown={content?.join('\n\n') ?? ''} data-context-menu-failed="false">
    <header><span className="childResultProse__avatar" aria-hidden="true">{initials(agentName)}</span><strong>{agentName}</strong><span>{title}</span>{result.open ? <span>Turn {result.turn} ended; the task went on</span> : <StatusIndicator state={outcome} />}</header>
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>Read saved response</summary>
      {loading && <p role="status">Reading this result…</p>}
      {read.error && <p role="alert"><CodedMessage text={read.error} /> <button disabled={loading} onClick={read.retry}>Retry result read</button></p>}
      {error && <p role="alert"><CodedMessage text={error} /></p>}
      <div data-context-menu-message-content="">
        {content?.length === 0 && <p>This result contains no text response. Its outcome is {outcome.word}.</p>}
        {content?.map((text, index) => <p className="childResultProse__text" key={index}>{text}</p>)}
        {read.phase === 'ready' && read.images?.map((block, index) => block.generated
        ? <GeneratedImageView key={`${block.uri}-${index}`} block={block} info={block.generated} />
        : <VerifiedImageView key={`${block.uri}-${index}`} image={{ uri: block.uri, mediaType: block.mediaType, size: block.size }} alt={block.filename || 'Subagent result image'} />)}
      </div>
      <button onClick={() => { void onOpenConversation(child.conversation_id).catch((failure) => setError(controlPlaneError(failure))); }}>Open original child conversation</button>
    </details>
  </article>;
}

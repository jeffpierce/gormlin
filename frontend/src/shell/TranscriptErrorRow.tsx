import { useState } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { toolCallStatus } from './layoutTranscriptPresentation';
import type { ShellToolCall } from './transcriptModel';
import { waitDuration } from './providerWaitText';
import type { TranscriptToolCallContext } from './Transcript';
import type { SendAgainAction } from './messageActions';
import './TranscriptErrorRow.css';
import { asRefusalCause, refusalPresentation } from '../bridge/refusalCause';
import { useTranscriptRowValue } from './TranscriptRowState';

type Failure = Extract<ShellToolCall, { kind: 'typed-error' | 'outcome' }>;

export function TranscriptErrorRow({ error, context, onSendAgain, rowStateKey }: {
  readonly error: Failure;
  readonly context?: TranscriptToolCallContext;
  readonly onSendAgain?: SendAgainAction;
  readonly rowStateKey?: string;
}) {
  const key = rowStateKey ?? `error:${error.kind}:${error.kind === 'typed-error' ? error.code : error.outcome}`;
  const [sendState, setSendState] = useTranscriptRowValue<'idle' | 'queued' | 'started' | 'failed'>(key, 'error.sendState', 'idle');
  const [detailsOpen, setDetailsOpen] = useTranscriptRowValue(key, 'error.detailsOpen', false);
  const status = toolCallStatus(error);
  const failure = error.kind === 'typed-error' ? error : error.error;
  const notice = error.kind === 'typed-error' && error.code.startsWith('NOTICE-');
  const causeType = error.kind === 'typed-error' ? error.cause?.type ?? error.causeType
    : error.error?.cause?.type ?? error.error?.causeType;
  const safetyFilterStop = ['refusal', 'content_filter', 'safety_stop'].includes(causeType ?? '');
  const classification = refusalPresentation(asRefusalCause(causeType));
  const [copyStatus, setCopyStatus] = useState('');
  const gone = notice && error.code === 'NOTICE-INBOX-GONE';
  const copyText = gone ? error.message.slice(error.message.indexOf('\n') + 1) : '';
  const message = gone ? error.message.split('\n', 1)[0] : error.kind === 'typed-error'
    ? error.code === 'ERR-ROUTE-UNAVAILABLE' && error.causeType === 'tool_iterations_exceeded'
      ? 'This turn reached its tool-round limit. Completed tool calls remain in the transcript; send a new message to continue.'
      : error.message
    : failure?.message || error.detail;
  // The provider's own wait request, so the user sees when the route reopens.
  const retryAfter = failure?.cause?.retryAfterMs;
  const retryText = retryAfter === undefined ? '' : ` The provider asked Gormlin to wait ${waitDuration(retryAfter)} before the next request on this route.`;
  const sourceMessageReady = Boolean(context?.sourceMessageId && (context.sourceContentBlocks?.length ?? 0) > 0);
  const sendDisabled = !sourceMessageReady || !onSendAgain || sendState === 'queued' || sendState === 'started';
  const sendStatus = sendState === 'queued' ? 'Send again queued; waiting for the new operation.'
    : sendState === 'started' ? 'New operation started.'
      : sendState === 'failed' ? 'Send again was not accepted. You can try again.'
        : !sourceMessageReady ? 'The original message content is unavailable in this transcript.' : '';
  const sendAgain = () => {
    if (!context?.sourceMessageId || !context.sourceContentBlocks?.length || !onSendAgain) return;
    setSendState('queued');
    const requestId = onSendAgain({ text: context.sourceText ?? '', sourceMessageId: context.sourceMessageId,
      conversationId: context.conversationId, contentBlocks: context.sourceContentBlocks,
      onOperationId: () => setSendState('started'), onFailure: () => setSendState('failed') });
    if (!requestId) setSendState('failed');
  };
  return (
    <div className={`transcriptErrorRow${error.historical ? ' transcriptErrorRow--historical' : ''}`}>
      <details className="transcriptErrorRow__disclosure" open={detailsOpen}>
        <summary className="transcriptErrorRow__summary" onClick={(event) => { event.preventDefault(); setDetailsOpen((value) => !value); }}>
          {!error.historical && <StatusIndicator state={status} />}
          <span className="transcriptErrorRow__message">{error.historical ? (notice ? 'Earlier notice' : 'Earlier error') : `${classification ? `${classification.word}: ` : ''}${message}${retryText}`}{error.kind === 'typed-error' && (error.occurrences?.length ?? 0) > 1 ? ` (${error.occurrences!.length} occurrences)` : ''}</span>
        </summary>
        <div className="transcriptErrorRow__details">
          {copyText && <pre>{copyText}</pre>}
          {error.historical && <span>{message}</span>}
          {failure && <><span>{notice ? 'Notice code' : 'Error code'}</span><code>{failure.code}</code></>}
          {failure?.cause?.source && <><span>Cause source</span><code>{failure.cause.source}</code></>}
          {failure?.cause?.type && <><span>Cause type</span><code>{failure.cause.type}</code></>}
          {failure?.cause?.message && <><span>Cause detail</span><span>{failure.cause.message}</span></>}
          {failure?.cause?.providerStatus && <><span>Provider status</span><code>{failure.cause.providerStatus}</code></>}
          {retryAfter !== undefined && <><span>Provider Retry-After</span><span>{waitDuration(retryAfter)}</span></>}
          {failure?.references?.operationId && <><span>Operation</span><code>{failure.references.operationId}</code></>}
          {failure?.references?.receiptId && <><span>Receipt</span><code>{failure.references.receiptId}</code></>}
          {failure?.references?.attemptIds?.map((id, index) => <span className="transcriptErrorRow__reference" key={`${id}-${index}`}><span>Attempt</span><code>{id}</code></span>)}
          {error.kind === 'typed-error' && error.occurrences && <ol>{error.occurrences.map((event) => <li key={event.event_id}>{event.observed_at ? new Date(event.observed_at).toLocaleString() : 'Earlier local occurrence; original time unavailable'}</li>)}</ol>}
        </div>
      </details>
      {copyText && <div className="transcriptErrorRow__action">
        <button type="button" className="target-size" onClick={async () => {
          try { await navigator.clipboard.writeText(copyText); setCopyStatus('Copied.'); }
          catch { setCopyStatus('Could not copy. Select the text in details.'); }
        }}>Copy text</button>
        <span aria-live="polite">{copyStatus}</span>
      </div>}
      {safetyFilterStop && !error.historical && <div className="transcriptErrorRow__action">
        <button type="button" className="target-size" disabled={sendDisabled} onClick={sendAgain}>Send again</button>
        {sendStatus && <span className="transcriptErrorRow__sendStatus" aria-live="polite">{sendStatus}</span>}
      </div>}
    </div>
  );
}

export default TranscriptErrorRow;

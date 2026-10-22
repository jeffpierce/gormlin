import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { toolCallStatus } from './layoutTranscriptPresentation';
import type { ShellToolCall } from './transcriptModel';
import { waitDuration } from './providerWaitText';
import './TranscriptErrorRow.css';

type Failure = Extract<ShellToolCall, { kind: 'typed-error' | 'outcome' }>;

export function TranscriptErrorRow({ error }: { readonly error: Failure }) {
  const status = toolCallStatus(error);
  const failure = error.kind === 'typed-error' ? error : error.error;
  const notice = error.kind === 'typed-error' && error.code.startsWith('NOTICE-');
  const message = error.kind === 'typed-error'
    ? error.code === 'ERR-ROUTE-UNAVAILABLE' && error.causeType === 'tool_iterations_exceeded'
      ? 'This turn reached its tool-round limit. Completed tool calls remain in the transcript; send a new message to continue.'
      : error.message
    : failure?.message || error.detail;
  // The provider's own wait request, so the user sees when the route reopens.
  const retryAfter = failure?.cause?.retryAfterMs;
  const retryText = retryAfter === undefined ? '' : ` The provider asked Gormlin to wait ${waitDuration(retryAfter)} before the next request on this route.`;
  return (
    <details className={`transcriptErrorRow${error.historical ? ' transcriptErrorRow--historical' : ''}`}>
      <summary className="transcriptErrorRow__summary">
        {!error.historical && <StatusIndicator state={status} />}
        <span className="transcriptErrorRow__message">{error.historical ? (notice ? 'Earlier notice' : 'Earlier error') : `${message}${retryText}`}{error.kind === 'typed-error' && (error.occurrences?.length ?? 0) > 1 ? ` (${error.occurrences!.length} occurrences)` : ''}</span>
      </summary>
      <div className="transcriptErrorRow__details">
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
  );
}

export default TranscriptErrorRow;

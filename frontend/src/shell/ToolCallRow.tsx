import { useMemo, type ReactNode } from 'react';
import type { PresentationState } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import '../primitives/target-size/target-size.css';
import '../primitives/system-modes/system-modes.css';
import { stateFor } from '../state-vocab';
import type { ToolResultArtifactRef, ToolResultBlock } from './transcriptModel';
import { ToolResultAudit, ToolResultContent } from './ToolResultContent';
import { isHistoryTruncated, loadFullToolResult, type FullToolResult, type HistoryResultRef } from './historyResultExpand';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { TranscriptRow } from './TranscriptRow';
import { LiveElapsed } from './TranscriptTimes';
import { elapsedBetween, formatClock, formatDuration, formatFullDate, spokenDuration } from './transcriptTiming';
import './ToolCallRow.css';
import './ToolCallRowCompact.css';
import './ToolCallFullOutput.css';
import { useTranscriptRowValue } from './TranscriptRowState';
import { ToolResultThumbnails } from './ToolResultThumbnails';
import { useArtifactSurface } from '../artifacts/artifactSurface';
import { artifactResultOf } from './transcriptToolResultParsing';

export interface ToolCallRowProps {
  readonly status: PresentationState;
  readonly name: string;
  readonly summary: string;
  readonly detail: string;
  readonly stateWord?: string;
  readonly durationMs?: number;
  /** When the host saw this call start (its tool.started frame), and finish (tool.completed). */
  readonly startedAt?: string;
  readonly completedAt?: string;
  /** The call is still running: show a live counter instead of a duration. */
  readonly running?: boolean;
  /** Initial state for deterministic transcript projections. */
  readonly defaultExpanded?: boolean;
  readonly toolCallId?: string;
  readonly arguments?: unknown;
  readonly contextMenuInput?: string;
  readonly contextMenuOutput?: string;
  readonly blocks?: readonly ToolResultBlock[];
  readonly resultMetadata?: unknown;
  readonly originalResult?: ToolResultArtifactRef;
  readonly structuredContent?: unknown;
  /** Set when a saved-history page shortened this result: where to read the whole item back. */
  readonly historyRef?: HistoryResultRef;
  /** A small control at the row's end (TranscriptRow action). */
  readonly action?: ReactNode;
  /** The status in words for assistive technology, when the vocabulary word would not be true (a command moved to the background). */
  readonly spokenState?: string;
  readonly rowStateKey: string;
  readonly conversationId?: string;
}

function hostMetadataPreview(value: unknown): Record<string, string | number | boolean> | undefined {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return undefined;
  const source = value as Record<string, unknown>;
  const preview: Record<string, string | number | boolean> = {};
  for (const key of ['source', 'server', 'tool', 'content_block_count', 'is_error', 'untrusted_data',
    'call_id', 'tool_call_id', 'delivery', 'effect_uncertain', 'settlement_observed', 'completion_error', 'outcome', 'code', 'cause']) {
    if (!Object.prototype.hasOwnProperty.call(source, key)) continue;
    const field = source[key];
    if (typeof field === 'string' || typeof field === 'boolean' || (key === 'content_block_count' && typeof field === 'number')) preview[key] = field;
  }
  return Object.keys(preview).length === 0 ? undefined : preview;
}

function inputText(value: unknown): string {
  if (value === undefined) return 'Input arguments were not retained.';
  try { return JSON.stringify(value, null, 2) ?? String(value); }
  catch { return String(value); }
}

export function ToolCallRow({
  status, name, summary, detail, stateWord, durationMs, startedAt, completedAt, running, defaultExpanded = false, toolCallId, arguments: input, rowStateKey,
  contextMenuInput, contextMenuOutput, conversationId,
  blocks, resultMetadata, originalResult, structuredContent, historyRef, action, spokenState,
}: ToolCallRowProps) {
  const [auditOpen, setAuditOpen] = useTranscriptRowValue(rowStateKey, 'tool.auditOpen', false);
  const [expanded, setExpanded] = useTranscriptRowValue(rowStateKey, 'tool.expanded', defaultExpanded);
  // The loaded full output and its load/failure status are CACHES of one saved result: keyed by (history item, tool call,
  // result digest). A different result in this slot reads as not loaded and the old entry is released. expanded and
  // auditOpen are the user's choices and stay keyed by the row.
  const fullIdentity = historyRef === undefined ? '' : JSON.stringify([historyRef.conversationId, historyRef.entryId, toolCallId ?? '', originalResult?.sha256 ?? '']);
  const [full, setFull] = useTranscriptRowValue<FullToolResult | null>(rowStateKey, 'tool.fullResult', null, fullIdentity);
  const [loadingFull, setLoadingFull] = useTranscriptRowValue(rowStateKey, 'tool.fullLoading', false, fullIdentity);
  const [fullFailed, setFullFailed] = useTranscriptRowValue(rowStateKey, 'tool.fullFailed', false, fullIdentity);
  const shortened = full === null && historyRef !== undefined && toolCallId !== undefined && isHistoryTruncated(resultMetadata);
  const showFull = () => {
    if (historyRef === undefined || toolCallId === undefined) return;
    setLoadingFull(true); setFullFailed(false);
    loadFullToolResult(historyRef, toolCallId).then(setFull).catch((error: unknown) => {
      setFullFailed(true);
      reportActiveUIEvent({ level: 'warn', event: 'chat.history.full_output_failed', surface: 'chat', conversation_id: historyRef.conversationId,
        cause: error instanceof Error ? error.message : 'full_output_read_failed', fields: { entry_id: historyRef.entryId, tool_call_id: toolCallId } });
    }).finally(() => setLoadingFull(false));
  };
  const shownBlocks = full?.blocks ?? blocks;
  // The artifact tool's result is a card, shown here without opening the row (like image thumbnails) and again in its body.
  const artifactSurface = useArtifactSurface();
  const artifactResult = useMemo(() => artifactResultOf(name, shownBlocks), [name, shownBlocks]);
  const shownDetail = full === null ? detail : full.errorMessage ?? full.result ?? '';
  const tookMs = durationMs ?? elapsedBetween(startedAt, completedAt);
  const live = running === true && formatClock(startedAt) !== '';
  const clock = formatClock(startedAt, true);
  const time = clock === '' ? undefined : <time className="toolCallRow__time" dateTime={startedAt} title={formatFullDate(startedAt)}>{clock}</time>;
  const duration = live ? <LiveElapsed startedAt={startedAt!} /> : formatDuration(tookMs);
  // The row's accessible name carries the times (the visible ones sit inside the named button).
  const spokenTimes = `${clock === '' ? '' : `, started ${formatFullDate(startedAt)}`}${live ? ', still running' : tookMs === undefined ? '' : `, took ${spokenDuration(tookMs)}`}`;
  const hasOutputBlocks = (shownBlocks?.length ?? 0) > 0;
  const outputFallback = shownDetail || (status.word.toLowerCase() === 'running'
    ? 'The tool is still running; no output yet.'
    : status.word.toLowerCase() === 'no data' ? 'No output was observed.' : 'The tool returned no output.');
  const metadataPreview = hostMetadataPreview(resultMetadata);
  const visibleStateWord = stateWord !== undefined && !summary.toLowerCase().includes(stateWord.toLowerCase()) ? stateWord : undefined;
  // The status icon is aria-hidden, so the accessible name carries the status word unless the
  // summary already says it, plus any visible state word that adds something new.
  const statusWord = spokenState ?? status.word;
  const spokenStatus = summary.toLowerCase().includes(statusWord.toLowerCase()) ? '' : ` · ${statusWord}`;
  const labelledStateWord = visibleStateWord !== undefined && visibleStateWord.toLowerCase() !== statusWord.toLowerCase() ? visibleStateWord : undefined;
  const ariaLabel = `${name ? `${name}: ` : ''}${summary}${spokenStatus}${labelledStateWord === undefined ? '' : `, ${labelledStateWord}`}${spokenTimes}`;
  return <TranscriptRow kind="tool" stateKind={status.kind} toolCallId={toolCallId} contextMenuInput={contextMenuInput} contextMenuOutput={contextMenuOutput}
    glyph={<StatusIndicator state={status} showWord={false} />}
    name={name} summary={summary} ariaLabel={ariaLabel} stateWord={visibleStateWord} stateColor={status.textColorToken}
    time={time} duration={duration} expanded={expanded} onToggle={() => setExpanded((value) => !value)} action={action}
    collapsedContent={<><ToolResultThumbnails blocks={shownBlocks ?? []} toolName={name} rowStateKey={rowStateKey} conversationId={conversationId} />
      {artifactResult !== null && artifactSurface !== null && <div className="toolCallRow__artifact">{artifactSurface.renderCard(artifactResult)}</div>}</>}>
    <div className="toolCallRow__auditLabel">Input</div><pre className="toolCallRow__sourceText">{inputText(input)}</pre>
    <div className="toolCallRow__auditLabel">Output</div>{hasOutputBlocks
      ? <ToolResultContent blocks={shownBlocks ?? []} toolName={name} rowStateKey={rowStateKey} conversationId={conversationId} />
      : <pre className="toolCallRow__sourceText">{outputFallback}</pre>}
    {shortened && <div className="toolCallRow__fullOutput">
      <button type="button" className="target-size toolCallRow__copyButton" disabled={loadingFull} onClick={showFull}>{loadingFull ? 'Loading…' : 'Show full output'}</button>
      {fullFailed && <span className="toolCallRow__fullOutputError" role="alert">The full output could not be loaded. Try again.</span>}
    </div>}
    <details className="toolCallRow__resultDetails" open={auditOpen}><summary className="toolCallRow__resultDetailsSummary" onClick={(event) => { event.preventDefault(); setAuditOpen((value) => !value); }}>Technical details</summary>
      <div className="toolCallRow__resultDetailsBody">
        {toolCallId !== undefined && <div className="toolCallRow__identity">Tool item <code>{toolCallId}</code></div>}
        {toolCallId === undefined && <pre className="toolCallRow__sourceText">{detail}</pre>}
        {metadataPreview !== undefined && <><div className="toolCallRow__auditLabel">Host result facts</div><pre className="toolCallRow__metadata">{JSON.stringify(metadataPreview, null, 2)}</pre></>}
        <ToolResultAudit blocks={blocks ?? []} originalResult={originalResult} structuredContent={structuredContent} auditOpen={auditOpen} rowStateKey={rowStateKey} />
      </div>
    </details>
  </TranscriptRow>;
}

export default ToolCallRow;

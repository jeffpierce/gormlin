import { useState, type ReactNode } from 'react';
import type { PresentationState } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import '../primitives/target-size/target-size.css';
import '../primitives/system-modes/system-modes.css';
import { stateFor } from '../state-vocab';
import type { ToolResultArtifactRef, ToolResultBlock } from './transcriptModel';
import { ToolResultAudit, ToolResultContent } from './ToolResultContent';
import { TranscriptRow } from './TranscriptRow';
import './ToolCallRow.css';
import './ToolCallRowCompact.css';

export interface ToolCallRowProps {
  readonly status: PresentationState;
  readonly name: string;
  readonly summary: string;
  readonly detail: string;
  readonly stateWord?: string;
  readonly durationMs?: number;
  readonly expanded: boolean;
  readonly onToggle: () => void;
  readonly toolCallId?: string;
  readonly arguments?: unknown;
  readonly contextMenuInput?: string;
  readonly contextMenuOutput?: string;
  readonly blocks?: readonly ToolResultBlock[];
  readonly resultMetadata?: unknown;
  readonly originalResult?: ToolResultArtifactRef;
  readonly structuredContent?: unknown;
  /** A small control at the row's end (TranscriptRow action). */
  readonly action?: ReactNode;
  /** The status in words for assistive technology, when the vocabulary word would not be true (a command moved to the background). */
  readonly spokenState?: string;
}

function formatDuration(durationMs: number | undefined): string {
  if (durationMs === undefined) return '';
  return durationMs < 1000 ? `${durationMs}ms` : `${(durationMs / 1000).toFixed(1)}s`;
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
  status, name, summary, detail, stateWord, durationMs, expanded, onToggle, toolCallId, arguments: input,
  contextMenuInput, contextMenuOutput,
  blocks, resultMetadata, originalResult, structuredContent, action, spokenState,
}: ToolCallRowProps) {
  const [auditOpen, setAuditOpen] = useState(false);
  const duration = formatDuration(durationMs);
  const hasOutputBlocks = (blocks?.length ?? 0) > 0;
  const outputFallback = detail || (status.word.toLowerCase() === 'running'
    ? 'The tool is still running; no output yet.'
    : status.word.toLowerCase() === 'no data' ? 'No output was observed.' : 'The tool returned no output.');
  const metadataPreview = hostMetadataPreview(resultMetadata);
  const visibleStateWord = stateWord !== undefined && !summary.toLowerCase().includes(stateWord.toLowerCase()) ? stateWord : undefined;
  // The status icon is aria-hidden, so the accessible name carries the status word unless the
  // summary already says it, plus any visible state word that adds something new.
  const statusWord = spokenState ?? status.word;
  const spokenStatus = summary.toLowerCase().includes(statusWord.toLowerCase()) ? '' : ` · ${statusWord}`;
  const labelledStateWord = visibleStateWord !== undefined && visibleStateWord.toLowerCase() !== statusWord.toLowerCase() ? visibleStateWord : undefined;
  const ariaLabel = `${name}: ${summary}${spokenStatus}${labelledStateWord === undefined ? '' : `, ${labelledStateWord}`}`;
  return <TranscriptRow kind="tool" stateKind={status.kind} toolCallId={toolCallId} contextMenuInput={contextMenuInput} contextMenuOutput={contextMenuOutput}
    glyph={<StatusIndicator state={status} showWord={false} />}
    name={name} summary={summary} ariaLabel={ariaLabel} stateWord={visibleStateWord} stateColor={status.textColorToken}
    duration={duration} expanded={expanded} onToggle={onToggle} action={action}>
    <div className="toolCallRow__auditLabel">Input</div><pre className="toolCallRow__sourceText">{inputText(input)}</pre>
    <div className="toolCallRow__auditLabel">Output</div>{hasOutputBlocks
      ? <ToolResultContent blocks={blocks ?? []} />
      : <pre className="toolCallRow__sourceText">{outputFallback}</pre>}
    <details className="toolCallRow__resultDetails" onToggle={(event) => setAuditOpen(event.currentTarget.open)}><summary className="toolCallRow__resultDetailsSummary">Technical details</summary>
      <div className="toolCallRow__resultDetailsBody">
        {toolCallId !== undefined && <div className="toolCallRow__identity">Tool item <code>{toolCallId}</code></div>}
        {toolCallId === undefined && <pre className="toolCallRow__sourceText">{detail}</pre>}
        {metadataPreview !== undefined && <><div className="toolCallRow__auditLabel">Host result facts</div><pre className="toolCallRow__metadata">{JSON.stringify(metadataPreview, null, 2)}</pre></>}
        <ToolResultAudit blocks={blocks ?? []} originalResult={originalResult} structuredContent={structuredContent} auditOpen={auditOpen} />
      </div>
    </details>
  </TranscriptRow>;
}

export default ToolCallRow;

import { useId, useState } from 'react';
import type { PresentationState } from '../state-vocab';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import '../primitives/target-size/target-size.css';
import '../primitives/system-modes/system-modes.css';
import { useFocusRing } from '../primitives/focus';
import { stateFor } from '../state-vocab';
import type { ToolResultArtifactRef, ToolResultBlock } from './transcriptModel';
import { ToolResultAudit, ToolResultContent } from './ToolResultContent';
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
  readonly blocks?: readonly ToolResultBlock[];
  readonly resultMetadata?: unknown;
  readonly originalResult?: ToolResultArtifactRef;
  readonly structuredContent?: unknown;
}

function formatDuration(durationMs: number | undefined): string {
  if (durationMs === undefined) return '';
  return durationMs < 1000 ? `${durationMs}ms` : `${(durationMs / 1000).toFixed(1)}s`;
}

function hostMetadataPreview(value: unknown): Record<string, string | number | boolean> | undefined {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return undefined;
  const source = value as Record<string, unknown>;
  const preview: Record<string, string | number | boolean> = {};
  for (const key of ['source', 'server', 'tool', 'content_block_count', 'is_error', 'untrusted_data']) {
    const field = source[key];
    if (typeof field === 'string' || typeof field === 'boolean' || (key === 'content_block_count' && typeof field === 'number')) preview[key] = field;
  }
  return Object.keys(preview).length === 0 ? undefined : preview;
}

export function ToolCallRow({
  status, name, summary, detail, stateWord, durationMs, expanded, onToggle, toolCallId,
  blocks, resultMetadata, originalResult, structuredContent,
}: ToolCallRowProps) {
  const focusRing = useFocusRing({ className: 'toolCallRow__toggle target-size' });
  const detailId = `tool-call-detail-${useId().replace(/:/g, '')}`;
  const [auditOpen, setAuditOpen] = useState(false);
  const duration = formatDuration(durationMs);
  const metadataPreview = hostMetadataPreview(resultMetadata);
  const visibleStateWord = stateWord !== undefined && !summary.toLowerCase().includes(stateWord.toLowerCase()) ? stateWord : undefined;
  // The status icon is aria-hidden, so the accessible name carries the status word unless the
  // summary already says it, plus any visible state word that adds something new.
  const spokenStatus = summary.toLowerCase().includes(status.word.toLowerCase()) ? '' : ` · ${status.word}`;
  const labelledStateWord = visibleStateWord !== undefined && visibleStateWord.toLowerCase() !== status.word.toLowerCase() ? visibleStateWord : undefined;
  return <div className="toolCallRowGroup" data-state={status.kind}>
    <button {...focusRing} type="button" aria-expanded={expanded} aria-controls={detailId}
      aria-label={`${name}: ${summary}${spokenStatus}${labelledStateWord === undefined ? '' : `, ${labelledStateWord}`}`} onClick={onToggle}>
      <span className="toolCallRow__status" aria-hidden="true"><StatusIndicator state={status} showWord={false} /></span>
      <span className="toolCallRow__name">{name}</span><span className="toolCallRow__summary">{summary}</span>
      {visibleStateWord !== undefined && <span className="toolCallRow__stateWord" style={{ color: status.textColorToken }}>{visibleStateWord}</span>}
      {duration !== '' && <span className="toolCallRow__duration">{duration}</span>}
      <svg className="toolCallRow__chevron" data-gormlin-icon="chevron" viewBox="0 0 12 12" aria-hidden="true" focusable="false"><path d="m3 4.5 3 3 3-3" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.5" /></svg>
    </button>
    {expanded && <div className="toolCallRow__detail" id={detailId}>
      <ToolResultContent blocks={blocks ?? []} />
      <details className="toolCallRow__resultDetails" onToggle={(event) => setAuditOpen(event.currentTarget.open)}><summary className="toolCallRow__resultDetailsSummary">Technical details</summary>
        <div className="toolCallRow__resultDetailsBody">
          {toolCallId !== undefined && <div className="toolCallRow__identity">Tool item <code>{toolCallId}</code></div>}
          <pre className="toolCallRow__sourceText">{detail}</pre>
          {metadataPreview !== undefined && <><div className="toolCallRow__auditLabel">Host result facts</div><pre className="toolCallRow__metadata">{JSON.stringify(metadataPreview, null, 2)}</pre></>}
          <ToolResultAudit blocks={blocks ?? []} originalResult={originalResult} structuredContent={structuredContent} auditOpen={auditOpen} />
        </div>
      </details>
    </div>}
  </div>;
}

export default ToolCallRow;

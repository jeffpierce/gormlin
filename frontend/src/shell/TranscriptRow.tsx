import { useId, type ReactNode } from 'react';
import { useFocusRing } from '../primitives/focus';
import '../primitives/target-size/target-size.css';
import './ToolCallRow.css';
import './ToolCallRowCompact.css';
import './TranscriptRowAction.css';

/*
 * THE transcript row. The project lead's rule: "One pipe to the edge with flags is our
 * rule". Tool calls, thinking
 * and worker results all render through this one component: same glyph
 * column, name, one-line summary, optional state word and duration, the
 * expand chevron in the same place at the row's end, and the same detail
 * panel below. Kinds differ only by flags, never by a bespoke component.
 */
export type TranscriptRowKind = 'tool' | 'thinking' | 'worker';

export interface TranscriptRowProps {
  readonly kind: TranscriptRowKind;
  readonly glyph: ReactNode;
  readonly name: string;
  readonly summary: string;
  readonly ariaLabel: string;
  readonly stateWord?: string;
  readonly stateColor?: string;
  /** When the row began (a <time>), shown before the duration. */
  readonly time?: ReactNode;
  /** How long it took, or a live counter while it runs. */
  readonly duration?: ReactNode;
  readonly expanded: boolean;
  readonly onToggle: () => void;
  readonly stateKind?: string;
  readonly toolCallId?: string;
  readonly contextMenuInput?: string;
  readonly contextMenuOutput?: string;
  readonly contextMenuMessageId?: string;
  readonly contextMenuMarkdown?: string;
  readonly contextMenuFailed?: boolean;
  /** One small control beside the row (its own tab stop), such as Run in background. */
  readonly action?: ReactNode;
  /** Detail content, rendered under the row only while expanded. */
  readonly children?: ReactNode;
  /** Compact independent controls shown with a collapsed row. */
  readonly collapsedContent?: ReactNode;
}

export function TranscriptRow({ kind, glyph, name, summary, ariaLabel, stateWord, stateColor, time, duration, expanded, onToggle, stateKind,
  toolCallId, contextMenuInput, contextMenuOutput, contextMenuMessageId, contextMenuMarkdown,
  contextMenuFailed, action, children, collapsedContent }: TranscriptRowProps) {
  const focusRing = useFocusRing({ className: 'toolCallRow__toggle target-size' });
  const detailId = `transcript-row-detail-${useId().replace(/:/g, '')}`;
  const toggle = <button {...focusRing} type="button" aria-expanded={expanded} aria-controls={detailId} aria-label={ariaLabel} onClick={onToggle}>
    <span className="toolCallRow__status" aria-hidden="true">{glyph}</span>
    <span className="toolCallRow__name">{name}</span><span className="toolCallRow__summary">{summary}</span>
    {stateWord !== undefined && <span className="toolCallRow__stateWord" style={stateColor ? { color: stateColor } : undefined}>{stateWord}</span>}
    {time}
    {duration !== undefined && duration !== '' && <span className="toolCallRow__duration">{duration}</span>}
    <svg className="toolCallRow__chevron" data-gormlin-icon="chevron" viewBox="0 0 12 12" aria-hidden="true" focusable="false"><path d="m3 4.5 3 3 3-3" fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.5" /></svg>
  </button>;
  return <div className="toolCallRowGroup" data-row-kind={kind} data-state={stateKind}
    data-context-menu-tool-call-id={toolCallId}
    data-context-menu-input={toolCallId === undefined ? undefined : contextMenuInput ?? ''}
    data-context-menu-output={toolCallId === undefined ? undefined : contextMenuOutput ?? ''}
    data-context-menu-message-id={contextMenuMessageId}
    data-context-menu-markdown={contextMenuMarkdown}
    data-context-menu-failed={contextMenuFailed === undefined ? undefined : contextMenuFailed ? 'true' : 'false'}>
    {action === undefined || action === null ? toggle : <div className="toolCallRow__line">{toggle}{action}</div>}
    {!expanded && collapsedContent}
    {expanded && <div className="toolCallRow__detail" id={detailId}>{children}</div>}
  </div>;
}

export default TranscriptRow;

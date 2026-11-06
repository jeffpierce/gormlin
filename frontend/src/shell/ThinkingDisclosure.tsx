import { useState, type ReactNode } from 'react';
import { TranscriptRow } from './TranscriptRow';
import { stateFor } from '../state-vocab';

/*
 * README.md:150 calls for an "idle glyph" on thinking rows. The state
 * vocabulary (state-vocab/types.ts) has no distinct `idle` StateKind — the
 * seven TaskStatus kinds plus the section-9.6 kinds do not include one.
 * `pending` supplies the existing hollow-circle token pair used by the idle
 * rows in the prototypes. It is only a visual source here: thinking is not a
 * pending lifecycle state. Keep the marker decorative so assistive technology
 * receives the visible "Thinking" label instead of an unrelated "pending"
 * announcement.
 */
const THINKING_GLYPH_COLOR = stateFor('pending').colorToken;

export function ThinkingGlyph({ pulse = false }: { readonly pulse?: boolean }) {
  return (
    <span className={pulse ? 'gormlinTranscript__waitingGlyph' : undefined} aria-hidden="true">
      <svg width="15" height="15" viewBox="0 0 12 12" aria-hidden="true" focusable="false" style={{ color: THINKING_GLYPH_COLOR }}>
        {/* A thought bubble: the cloud and its two trailing dots, so the row reads as thinking and not as an empty status ring. */}
        <ellipse cx="7" cy="4.6" rx="4.4" ry="3.2" fill="none" stroke="currentColor" strokeWidth="1.3" />
        <circle cx="3.4" cy="8.6" r="1.1" fill="currentColor" />
        <circle cx="1.6" cy="10.6" r="0.7" fill="currentColor" />
      </svg>
    </span>
  );
}

export interface ThinkingDisclosureProps {
  readonly text: string;
  /** Initial open state. A change resets every row to the new default. */
  readonly defaultOpen: boolean;
}

/*
 * One thinking segment, drawn by THE transcript row (TranscriptRow.tsx) like
 * every tool call: same glyph column, chevron in the same place, same detail
 * panel. defaultOpen comes from Admin > General "Show thinking by default";
 * a change of that default resets every row to it.
 */
export function ThinkingDisclosure({ text, defaultOpen }: ThinkingDisclosureProps) {
  return <ThinkingRow key={defaultOpen ? 'open' : 'closed'} text={text} defaultOpen={defaultOpen} />;
}

function ThinkingRow({ text, defaultOpen }: ThinkingDisclosureProps) {
  const [expanded, setExpanded] = useState(defaultOpen);
  // Model thinking often ends in blank lines (dead space under every block)
  // and its **headings** arrived as raw asterisks.
  const body = text.trim();
  const preview = body.replace(/\*\*/g, '').replace(/\s+/g, ' ');
  return <TranscriptRow kind="thinking" glyph={<ThinkingGlyph />} name="thinking" summary={expanded ? '' : preview}
    ariaLabel={`Thinking${expanded ? '' : `: ${preview}`}`} expanded={expanded} onToggle={() => setExpanded((open) => !open)}>
    <div className="gormlinTranscript__thinkingText">{withBold(body)}</div>
  </TranscriptRow>;
}

/* Only **bold** is interpreted (React text nodes, never HTML); everything else
 * stays literal so thinking text is shown exactly as the model wrote it. */
function withBold(text: string): ReactNode[] {
  return text.split(/(\*\*[^*\r\n]+\*\*)/g).map((part, index) =>
    /^\*\*[^*\r\n]+\*\*$/.test(part) ? <strong key={index}>{part.slice(2, -2)}</strong> : part);
}

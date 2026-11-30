import type { ReactNode } from 'react';
import { TranscriptRow } from './TranscriptRow';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import { useTranscriptRowValue } from './TranscriptRowState';

/*
 * Thinking rows use the idle glyph: the hollow pending circle from the shared
 * StatusIndicator, not a thought bubble. The glyph is decorative; assistive
 * technology gets the visible "Thinking" label instead of a "pending" announcement.
 */
export function ThinkingGlyph({ pulse = false }: { readonly pulse?: boolean }) {
  return (
    <span className={pulse ? 'gormlinTranscript__waitingGlyph' : undefined} aria-hidden="true">
      <StatusIndicator state={stateFor('pending')} showWord={false} />
    </span>
  );
}

export interface ThinkingDisclosureProps {
  readonly text: string;
  /** Initial open state. A change resets every row to the new default. */
  readonly defaultOpen: boolean;
  readonly rowStateKey: string;
}

/*
 * One thinking segment, drawn by THE transcript row (TranscriptRow.tsx) like
 * every tool call: same glyph column, chevron in the same place, same detail
 * panel. defaultOpen comes from Admin > General "Show thinking by default";
 * a change of that default resets every row to it.
 */
export function ThinkingDisclosure({ text, defaultOpen, rowStateKey }: ThinkingDisclosureProps) {
  return <ThinkingRow key={defaultOpen ? 'open' : 'closed'} text={text} defaultOpen={defaultOpen} rowStateKey={rowStateKey} />;
}

function ThinkingRow({ text, defaultOpen, rowStateKey }: ThinkingDisclosureProps) {
  const [expanded, setExpanded] = useTranscriptRowValue(rowStateKey, 'thinking.expanded', defaultOpen);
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

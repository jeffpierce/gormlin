import { memo } from 'react';
import { TranscriptMarkdown } from './TranscriptMarkdown';

const BACKSLASH = String.fromCharCode(92);
const BACKTICK = '`';

/**
 * The operator's own words, drawn as Markdown like every other message (project lead, 2026-11-10: a typed
 * `count` showed its backticks). Backslashes outside code are doubled first, so a Windows path keeps
 * every backslash; inside code they are already literal.
 */
export const TranscriptOperatorText = memo(function TranscriptOperatorText({ text, onOpenLink }: { readonly text: string; readonly onOpenLink?: (url: string) => void }) {
  return <TranscriptMarkdown text={keepBackslashes(text)} onOpenLink={onOpenLink} />;
});

/** Doubles each backslash that is outside a fenced block and outside an inline code span. */
export function keepBackslashes(text: string): string {
  let inFence = false;
  return text.split('\n').map((line) => {
    if (/^\s{0,3}(```|~~~)/.test(line)) { inFence = !inFence; return line; }
    return inFence ? line : escapeOutsideCode(line);
  }).join('\n');
}

function escapeOutsideCode(line: string): string {
  let out = '';
  for (let i = 0; i < line.length;) {
    if (line[i] === BACKTICK) {
      let run = 1;
      while (line[i + run] === BACKTICK) run++;
      const close = line.indexOf(BACKTICK.repeat(run), i + run);
      const end = close >= 0 ? close + run : i + run;
      out += line.slice(i, end); i = end;
      continue;
    }
    out += line[i] === BACKSLASH ? BACKSLASH + BACKSLASH : line[i];
    i++;
  }
  return out;
}

/** A user-lane message the operator typed: human provenance, not an accumulated or automated input. */
export function isOperatorTyped(message: { readonly role: string; readonly accumulatedInput?: boolean; readonly chronology?: { readonly provenance?: { readonly kind: string } } }): boolean {
  return message.role === 'user' && !message.accumulatedInput && (message.chronology?.provenance?.kind ?? 'human') === 'human';
}

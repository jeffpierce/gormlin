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

export function ThinkingGlyph() {
  return (
    <span aria-hidden="true">
      <svg width="15" height="15" viewBox="0 0 12 12" aria-hidden="true" focusable="false" style={{ color: THINKING_GLYPH_COLOR }}>
        <circle cx="6" cy="6" r="4" fill="none" stroke="currentColor" strokeWidth="1.5" />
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
 * One thinking segment as a native <details>. The full text always stays in
 * the DOM; collapsing only hides it visually. While collapsed, the summary
 * shows a CSS-ellipsised copy of the same text (hidden from assistive tech so
 * the collapsed summary reads as "Thinking"; CSS hides it while open).
 *
 * Keying the root on the default remounts every row when the default changes,
 * so each row's open state is re-derived from the new value.
 */
export function ThinkingDisclosure({ text, defaultOpen }: ThinkingDisclosureProps) {
  return (
    <details key={defaultOpen ? 'open' : 'closed'} className="gormlinTranscript__thinking" open={defaultOpen}>
      <summary className="gormlinTranscript__thinkingSummary">
        <ThinkingGlyph />
        <span className="gormlinTranscript__thinkingLabel">thinking</span>
        <span className="gormlinTranscript__thinkingPreview" aria-hidden="true">{text}</span>
      </summary>
      <span className="gormlinTranscript__thinkingText">{text}</span>
    </details>
  );
}

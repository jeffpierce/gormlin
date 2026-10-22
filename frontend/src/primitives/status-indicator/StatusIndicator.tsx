import type { PresentationState } from '../../state-vocab';
import { StatusIcon } from '../status-icon/StatusIcon';
import './status-indicator.css';

/*
 * Design anchors:
 * - README.md Rule 2 ("state is shape, colour and word; never colour
 *   alone") and the low-resolution note "Status cluster drops words, keeps
 *   glyphs" (README.md, screen 10, "Low resolution").
 * - StatusIcon.tsx already implements the seven task-status glyph shapes and
 *   unconditionally sets `aria-label={state.word}` / `role="status"` on its
 *   own outer element — that accessible name does not depend on whether the
 *   visible word span is shown. StatusIndicator is reused, not restated: it
 *   wraps StatusIcon and never renders a glyph or colour of its own.
 *
 * There is no prop that bypasses StatusIcon, so a call site cannot express a
 * bare coloured dot: the only rendered shape is the StatusIcon glyph, the
 * only colour is StatusIcon's colorToken/textColorToken pair, and the
 * accessible name is always present (StatusIcon's aria-label) even when the
 * visible word is hidden by the "compact" variant below.
 */

export interface StatusIndicatorProps {
  readonly state: PresentationState;
  /**
   * False hides the visible word (compact/low-resolution layouts, README
   * screen 10) while StatusIcon's own aria-label keeps the accessible name.
   * Defaults to true — the word is shown unless a caller opts into compact.
   */
  readonly showWord?: boolean;
  readonly className?: string;
  readonly inheritColor?: boolean;
}

export function StatusIndicator({ state, showWord = true, className, inheritColor = false }: StatusIndicatorProps) {
  const classes = [
    'statusIndicator',
    showWord ? 'statusIndicator--full' : 'statusIndicator--compact',
    className,
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <span className={classes}>
      <StatusIcon state={state} inheritColor={inheritColor} />
    </span>
  );
}

export default StatusIndicator;

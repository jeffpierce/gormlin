import type { ReactNode } from 'react';
import type { PresentationState, ShapeGlyphId } from '../../state-vocab';
import './StatusIcon.css';

export interface StatusIconProps {
  state: PresentationState;
  /** Filled/paired containers supply one foreground for both glyph and word. */
  inheritColor?: boolean;
}

/*
 * Design: shape + colour + word, with seven TaskStatus shapes (forced-colours
 * safe). Glyphs are currentColor SVG, with a pending fallback shape.
 */
const GLYPHS = {
  bullseye: (
    <>
      <circle cx="6" cy="6" r="5" fill="none" stroke="currentColor" strokeWidth="1.5" />
      <circle cx="6" cy="6" r="2.5" fill="currentColor" />
    </>
  ),
  'pause-square': (
    <>
      <rect x="1" y="1" width="10" height="10" rx="2" fill="none" stroke="currentColor" strokeWidth="1.5" />
      <path d="M4.5 3.5v5M7.5 3.5v5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    </>
  ),
  'check-disc': (
    <>
      <circle cx="6" cy="6" r="5.5" fill="currentColor" opacity="0.2" />
      <path d="M3 6.5 L5 8.5 L9 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </>
  ),
  'x-disc': (
    <>
      <circle cx="6" cy="6" r="5.5" fill="currentColor" opacity="0.2" />
      <path d="M3.5 3.5 L8.5 8.5 M8.5 3.5 L3.5 8.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    </>
  ),
  'dashed-lock': (
    <>
      <circle cx="6" cy="6" r="4" fill="none" stroke="currentColor" strokeWidth="1.5" strokeDasharray="2 2" />
      <rect x="4.5" y="5.5" width="3" height="2.5" rx="0.5" fill="currentColor" />
    </>
  ),
  'cancelled-disc': (
    <>
      <circle cx="6" cy="6" r="5" fill="currentColor" opacity="0.3" />
      <line x1="3" y1="6" x2="9" y2="6" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    </>
  ),
  'hollow-circle': <circle cx="6" cy="6" r="4" fill="none" stroke="currentColor" strokeWidth="1.5" />,
  // Warnings get their own shape (project lead, 2026-10-22: the warnings chip used the holds glyph
  // and read as a duplicate holds button). Geometry from the alert row's triangle.
  'warning-triangle': (
    <>
      <path d="M6 1.5 L11 10.5 H1 Z" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinejoin="round" />
      <path d="M6 5 V7.4 M6 9 V9.2" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" />
    </>
  ),
} satisfies Record<ShapeGlyphId, ReactNode>;

export function StatusIcon({ state, inheritColor = false }: StatusIconProps) {
  const shape = GLYPHS[state.shapeGlyphId] ?? GLYPHS['hollow-circle'];

  return (
    <span
      className="gormlinStatusIcon"
      role="status"
      aria-label={state.word}
      aria-live="polite"
      aria-atomic="true"
    >
      <svg
        className="gormlinStatusIcon__glyph"
        width="15"
        height="15"
        viewBox="0 0 12 12"
        aria-hidden="true"
        focusable="false"
        style={{ color: inheritColor ? 'currentColor' : state.colorToken }}
      >
        {shape}
      </svg>
      <span
        className="gormlinStatusIcon__word"
        style={{ color: inheritColor ? 'currentColor' : state.textColorToken }}
      >
        {state.word}
      </span>
    </span>
  );
}

export default StatusIcon;

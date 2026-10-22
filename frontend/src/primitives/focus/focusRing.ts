import { useMemo } from 'react';

/** Class applied by the explicit focus-ring props helper. */
export const FOCUS_RING_CLASS = 'gormlin-focus-ring';

export interface FocusRingOptions {
  /** Additional classes to preserve on the focused element. */
  className?: string;
}

export interface FocusRingProps {
  className: string;
}

/**
 * Return props for a custom focusable control.
 *
 * The imported focus stylesheet also has a global :focus-visible rule. The
 * class makes the contract explicit when a consumer is styling a non-native
 * control or wants to identify the ring-bearing hit area.
 */
export function getFocusRingProps(className?: string): FocusRingProps {
  return {
    className: className === undefined || className.trim() === ''
      ? FOCUS_RING_CLASS
      : `${FOCUS_RING_CLASS} ${className}`,
  };
}

/** A hook form suitable for spreading directly onto a focusable element. */
export function useFocusRing(options: FocusRingOptions = {}): FocusRingProps {
  return useMemo(
    () => getFocusRingProps(options.className),
    [options.className],
  );
}

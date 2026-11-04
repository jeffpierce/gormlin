// Measured responsive shell mode — §10 "collapse, not shrink" (README.md:342-352).
//
// The compact sample requires a single surface at 1366px. The design's 1600px
// large-content boundary is the floor; measured content may collapse earlier.
// Counting only the tab bar used to leave a cramped split at 1366px.
// The split must also hold both panes' real minimums —
// the 380px chat floor (README.md:137), the 8px divider, and the stage's
// measured minimum, which in this build is the stage tab bar's natural
// (max-content) width floored at the SplitView primitive's 320px reading
// floor. StageTabBar reports that natural width through reportTabBarWidth,
// so the threshold moves with real content: OS text scaling, app zoom, a
// wider tab set (Admin open, Chat joining the strip in compact) all shift it
// without any code change. This file split out of Layout.tsx to keep that
// file under the 300-line house limit.
//
// Hysteresis is intentional and free: in compact mode the tab bar includes
// the Chat peer tab (§10), so its natural width — and therefore the
// re-expansion threshold — is wider than the collapse threshold measured
// from the split-mode bar. Inside that band both modes are stable, so
// resizing across the boundary cannot flap.

import { useCallback, useEffect, useRef, useState } from 'react';
import {
  SPLIT_VIEW_CHAT_MIN_WIDTH,
  SPLIT_VIEW_DIVIDER_WIDTH,
  SPLIT_VIEW_STAGE_MIN_WIDTH,
} from '../primitives/splitview';

// 'compact' describes collapsed peer surfaces, independently of the user's
// AAA/Compact density choice. AAA remains the default at every width.
export type ShellMode = 'split' | 'compact';

export interface UseShellModeOptions {
  /** Polite live-region writer; mode changes are announced through it. */
  readonly announce?: (message: string) => void;
}

export interface UseShellModeResult {
  readonly mode: ShellMode;
  /** Callback ref for the shell body element whose width decides the mode. */
  readonly bodyRef: (node: HTMLElement | null) => void;
  /** The measured stage floor handed to SplitView so its clamp agrees. */
  readonly stageMinWidth: number;
  /** The derived collapse threshold, exposed for receipts and DOM inspection. */
  readonly viabilityWidth: number;
  /** StageTabBar reports its natural width (content + bar padding) here. */
  readonly reportTabBarWidth: (px: number) => void;
}

export function useShellMode(options: UseShellModeOptions = {}): UseShellModeResult {
  const [bodyWidth, setBodyWidth] = useState<number | null>(null);
  const [tabBarWidth, setTabBarWidth] = useState<number | null>(null);
  const observerRef = useRef<ResizeObserver | null>(null);
  const announceRef = useRef(options.announce);
  announceRef.current = options.announce;

  const reportTabBarWidth = useCallback((px: number): void => {
    if (!Number.isFinite(px) || px <= 0) return;
    const next = Math.ceil(px);
    // Sub-pixel churn from ResizeObserver must not re-render the shell.
    setTabBarWidth((current) => (current === next ? current : next));
  }, []);

  const bodyRef = useCallback((node: HTMLElement | null): void => {
    observerRef.current?.disconnect();
    observerRef.current = null;
    if (node === null) return;

    const measure = (): void => {
      const width = Math.round(node.getBoundingClientRect().width);
      setBodyWidth((current) => (current === width ? current : width));
    };
    measure();
    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(measure);
      observer.observe(node);
      observerRef.current = observer;
    }
  }, []);

  useEffect(() => () => observerRef.current?.disconnect(), []);

  const stageMinWidth = Math.max(SPLIT_VIEW_STAGE_MIN_WIDTH, tabBarWidth ?? 0);
  const viabilityWidth = Math.max(1600,
    SPLIT_VIEW_CHAT_MIN_WIDTH + SPLIT_VIEW_DIVIDER_WIDTH + stageMinWidth);
  // Before the first measurement the shell renders split; SplitView's own
  // pre-measurement stacked default prevents a zero-width pane flash.
  const mode: ShellMode =
    bodyWidth !== null && bodyWidth < viabilityWidth ? 'compact' : 'split';

  // Receipt + announcement on every mode CHANGE (not on mount): the decision
  // and the exact numbers that produced it, so a wrong collapse is diagnosable
  // from the console without reading source.
  const previousMode = useRef<ShellMode | null>(null);
  useEffect(() => {
    const previous = previousMode.current;
    previousMode.current = mode;
    if (previous !== mode) console.info('shell.responsive.mode', {
      mode,
      body_width: bodyWidth,
      viability_width: viabilityWidth,
      stage_min_width: stageMinWidth,
      tab_bar_width: tabBarWidth,
    });
    if (previous === null || previous === mode) return;
    announceRef.current?.(
      mode === 'compact'
        ? 'Layout collapsed — surfaces are now peer tabs.'
        : 'Split layout restored.',
    );
  }, [mode, bodyWidth, viabilityWidth, stageMinWidth, tabBarWidth]);

  return { mode, bodyRef, stageMinWidth, viabilityWidth, reportTabBarWidth };
}

export default useShellMode;

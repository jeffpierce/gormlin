import {
  type CSSProperties,
  type HTMLAttributes,
  type ReactNode,
  useCallback,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import '../focus/focus.css';
import './SplitView.css';
import { useSplitViewControls } from './useSplitViewControls';
import {
  SPLIT_VIEW_CHAT_MIN_WIDTH,
  SPLIT_VIEW_DIVIDER_WIDTH,
  SPLIT_VIEW_STAGE_MIN_WIDTH,
  type SplitViewLayout,
} from './constants';

export {
  SPLIT_VIEW_CHAT_MIN_WIDTH,
  SPLIT_VIEW_DIVIDER_WIDTH,
  SPLIT_VIEW_STAGE_MIN_WIDTH,
  SPLIT_VIEW_VIABILITY_WIDTH,
} from './constants';
export type { SplitViewLayout } from './constants';

const DEFAULT_SPLIT_PERCENT = 40;
const DEFAULT_MIN_PERCENT = 28;
const DEFAULT_MAX_PERCENT = 60;

export interface SplitViewViability {
  readonly availableWidth: number;
  readonly viabilityWidth: number;
  readonly isViable: boolean;
  readonly layout: SplitViewLayout;
  readonly source: 'derived';
}

export interface SplitViewProps
  extends Omit<HTMLAttributes<HTMLDivElement>, 'children'> {
  /** The conversation/chat pane. It remains the first DOM child for stable reading order. */
  readonly chat: ReactNode;
  /** The stage pane. It receives the remaining space in side-by-side mode. */
  readonly stage: ReactNode;
  /** Controlled chat-pane width as a percentage of the split content. */
  readonly splitPercent?: number;
  /** Hides the retained chat pane while leaving the divider as the edge. */
  readonly chatCollapsed?: boolean;
  /** Initial chat-pane width for the uncontrolled form. */
  readonly defaultSplitPercent?: number;
  /** Keyboard and pointer lower bound, normally 28% from the shell contract. */
  readonly min?: number;
  /** Keyboard and pointer upper bound, normally 60% from the shell contract. */
  readonly max?: number;
  /** Receives a clamped percentage whenever the seam is moved. */
  readonly onSplitChange?: (percent: number) => void;
  /** Places chat on the right while retaining chat-first DOM order. */
  readonly chatOnRight?: boolean;
  readonly chatLabel?: string;
  readonly stageLabel?: string;
  /**
   * Reports measured container width and the derived viability decision so a
   * shell can surface or persist its responsive mode without guessing.
   */
  readonly onViabilityChange?: (state: SplitViewViability) => void;
  /** Override the derived stage reading floor when a shell has a measured one. */
  readonly stageMinWidth?: number;
}

type SplitViewStyle = CSSProperties & {
  '--split-chat-basis': string;
  '--split-chat-min-width': string;
  '--split-stage-min-width': string;
  '--split-divider-width': string;
};

function finiteOr(value: number | undefined, fallback: number): number {
  return value !== undefined && Number.isFinite(value) ? value : fallback;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function normalisePercent(value: number | undefined, fallback: number): number {
  return clamp(finiteOr(value, fallback), 0, 100);
}

function joinClassNames(...names: Array<string | undefined>): string | undefined {
  const result = names.filter((name): name is string => name !== undefined && name !== '');
  return result.length === 0 ? undefined : result.join(' ');
}

export function SplitView({
  chat,
  stage,
  splitPercent,
  chatCollapsed = false,
  defaultSplitPercent = DEFAULT_SPLIT_PERCENT,
  min = DEFAULT_MIN_PERCENT,
  max = DEFAULT_MAX_PERCENT,
  onSplitChange,
  chatOnRight = false,
  chatLabel = 'Chat',
  stageLabel = 'Stage',
  onViabilityChange,
  stageMinWidth = SPLIT_VIEW_STAGE_MIN_WIDTH,
  className,
  style,
  ...rootProps
}: SplitViewProps) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const [uncontrolledSplit, setUncontrolledSplit] = useState(() =>
    normalisePercent(defaultSplitPercent, DEFAULT_SPLIT_PERCENT),
  );
  const [viability, setViability] = useState<SplitViewViability | null>(null);
  const [announcement, setAnnouncement] = useState('');
  const generatedId = useId().replace(/:/g, '');
  const dividerId = `gormlin-split-view-divider-${generatedId}`;

  const range = useMemo(() => {
    const requestedMin = normalisePercent(min, DEFAULT_MIN_PERCENT);
    const requestedMax = normalisePercent(max, DEFAULT_MAX_PERCENT);
    return {
      min: Math.min(requestedMin, requestedMax),
      max: Math.max(requestedMin, requestedMax),
    };
  }, [max, min]);

  const resolvedStageMinWidth = Math.max(
    1,
    finiteOr(stageMinWidth, SPLIT_VIEW_STAGE_MIN_WIDTH),
  );
  const viabilityWidth =
    SPLIT_VIEW_CHAT_MIN_WIDTH +
    SPLIT_VIEW_DIVIDER_WIDTH +
    resolvedStageMinWidth;
  const layout: SplitViewLayout = viability?.layout ?? 'stacked';
  const measuredBounds = useMemo(() => {
    if (viability === null || !viability.isViable) return range;

    const availableWidth = viability.availableWidth - SPLIT_VIEW_DIVIDER_WIDTH;
    if (availableWidth <= 0) return range;

    const widthMin = (SPLIT_VIEW_CHAT_MIN_WIDTH / availableWidth) * 100;
    const widthMax =
      ((availableWidth - resolvedStageMinWidth) / availableWidth) * 100;
    return {
      min: Math.max(range.min, widthMin),
      max: Math.min(range.max, widthMax),
    };
  }, [range, resolvedStageMinWidth, viability]);
  const safeBounds =
    measuredBounds.min <= measuredBounds.max
      ? measuredBounds
      : { min: range.min, max: range.max };
  const rawSplit = normalisePercent(
    splitPercent ?? uncontrolledSplit,
    DEFAULT_SPLIT_PERCENT,
  );
  const effectiveSplit = clamp(rawSplit, safeBounds.min, safeBounds.max);

  const measureViability = useCallback(() => {
    const root = rootRef.current;
    if (root === null) return;

    const availableWidth = Math.max(0, root.getBoundingClientRect().width);
    const isViable = availableWidth >= viabilityWidth;
    const next: SplitViewViability = {
      availableWidth: Math.round(availableWidth * 100) / 100,
      viabilityWidth,
      isViable,
      layout: isViable ? 'side-by-side' : 'stacked',
      source: 'derived',
    };
    setViability((current) => {
      if (
        current !== null &&
        current.availableWidth === next.availableWidth &&
        current.viabilityWidth === next.viabilityWidth &&
        current.layout === next.layout
      ) {
        return current;
      }
      return next;
    });
  }, [viabilityWidth]);

  useLayoutEffect(() => {
    measureViability();
    const root = rootRef.current;
    if (root === null) return undefined;

    if (typeof ResizeObserver !== 'undefined') {
      const observer = new ResizeObserver(measureViability);
      observer.observe(root);
      return () => observer.disconnect();
    }

    if (typeof window === 'undefined') return undefined;
    window.addEventListener('resize', measureViability);
    return () => window.removeEventListener('resize', measureViability);
  }, [measureViability]);

  useLayoutEffect(() => {
    if (viability !== null) onViabilityChange?.(viability);
  }, [onViabilityChange, viability]);

  const applySplit = useCallback(
    (requested: number, announceChange: boolean) => {
      const next = clamp(requested, safeBounds.min, safeBounds.max);
      if (splitPercent === undefined) setUncontrolledSplit(next);
      onSplitChange?.(next);
      if (announceChange) {
        setAnnouncement(`Chat pane ${Math.round(next)} percent.`);
      }
    },
    [onSplitChange, safeBounds.max, safeBounds.min, splitPercent],
  );
  const controls = useSplitViewControls({
    rootRef,
    layout,
    chatOnRight,
    effectiveSplit,
    min: safeBounds.min,
    max: safeBounds.max,
    applySplit,
    announce: setAnnouncement,
  });

  const rootStyle: SplitViewStyle = {
    ...style,
    '--split-chat-basis': `${effectiveSplit}%`,
    '--split-chat-min-width': `${SPLIT_VIEW_CHAT_MIN_WIDTH}px`,
    '--split-stage-min-width': `${resolvedStageMinWidth}px`,
    '--split-divider-width': `${SPLIT_VIEW_DIVIDER_WIDTH}px`,
  };

  return (
    <div
      {...rootProps}
      ref={rootRef}
      className={joinClassNames('split-view', className)}
      style={rootStyle}
      data-split-layout={layout}
      data-split-order={chatOnRight ? 'chat-right' : 'chat-left'}
      data-chat-collapsed={chatCollapsed ? 'true' : 'false'}
      data-split-viable={viability === null ? 'unmeasured' : String(viability.isViable)}
      data-split-viability-width={viabilityWidth}
    >
      <section className="split-view__pane split-view__pane--chat" aria-label={chatLabel}>
        {chat}
      </section>
      <div
        id={dividerId}
        className={joinClassNames(
          'split-view__divider',
          controls.dragging ? 'split-view__divider--dragging' : undefined,
        )}
        role="separator"
        aria-orientation={layout === 'stacked' ? 'horizontal' : 'vertical'}
        aria-valuenow={Math.round(effectiveSplit)}
        aria-valuemin={Math.round(safeBounds.min)}
        aria-valuemax={Math.round(safeBounds.max)}
        aria-valuetext={`${Math.round(effectiveSplit)} percent chat pane`}
        aria-label="Resize chat and stage panes"
        aria-hidden={chatCollapsed || undefined}
        aria-disabled={chatCollapsed || undefined}
        tabIndex={chatCollapsed ? -1 : 0}
        onKeyDown={chatCollapsed ? undefined : controls.handleKeyDown}
        onMouseDown={chatCollapsed ? undefined : (event) => { event.preventDefault(); event.currentTarget.focus(); window.getSelection()?.removeAllRanges(); }}
        onPointerDown={chatCollapsed ? undefined : controls.handlePointerDown}
        onPointerMove={chatCollapsed ? undefined : controls.handlePointerMove}
        onPointerUp={chatCollapsed ? undefined : controls.handlePointerUp}
        onPointerCancel={chatCollapsed ? undefined : controls.handlePointerCancel}
      >
        <div className="split-view__grip" aria-hidden="true">
          <span className="split-view__grip-dot" />
          <span className="split-view__grip-dot" />
          <span className="split-view__grip-dot" />
          <span className="split-view__grip-dot" />
          <span className="split-view__grip-dot" />
        </div>
      </div>
      <section className="split-view__pane split-view__pane--stage" aria-label={stageLabel}>
        {stage}
      </section>
      <span className="split-view__sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </span>
    </div>
  );
}

export default SplitView;
